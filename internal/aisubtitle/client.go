package aisubtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxAPIResponse = 16 << 20

var errTranslationFormat = errors.New("翻译结构无效")

type apiClient struct {
	http *http.Client
	cfg  Config
}
type apiFailure struct {
	status int
	detail string
}

func (e *apiFailure) Error() string { return fmt.Sprintf("AI HTTP %d: %s", e.status, e.detail) }

func redact(text string, endpoints ...Endpoint) string {
	for _, e := range endpoints {
		if e.APIKey != "" {
			text = strings.ReplaceAll(text, e.APIKey, "***")
		}
		if e.BaseURL != "" {
			text = strings.ReplaceAll(text, e.BaseURL, "[AI endpoint]")
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 800 {
		text = text[:800]
	}
	return text
}

func (c apiClient) request(ctx context.Context, e Endpoint, route, contentType string, body []byte) ([]byte, error) {
	if err := e.validate(); err != nil {
		return nil, err
	}
	return c.requestMethod(ctx, e, http.MethodPost, route, contentType, body)
}

func (c apiClient) requestMethod(ctx context.Context, e Endpoint, method, route, contentType string, body []byte) ([]byte, error) {
	if e.BaseURL == "" {
		return nil, fmt.Errorf("请配置API base_url")
	}
	var last error
	for attempt := 0; attempt <= c.cfg.MaxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		requestCtx, cancel := context.WithTimeout(ctx, c.cfg.requestTimeout())
		req, err := http.NewRequestWithContext(requestCtx, method, e.BaseURL+route, bytes.NewReader(body))
		if err != nil {
			cancel()
			return nil, fmt.Errorf("创建AI请求失败")
		}
		req.Header.Set("Content-Type", contentType)
		if e.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+e.APIKey)
		}
		response, err := c.http.Do(req)
		retry := true
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(response.Body, maxAPIResponse+1))
			closeErr := response.Body.Close()
			switch {
			case readErr != nil:
				last = fmt.Errorf("读取AI响应: %s", redact(readErr.Error(), e))
			case closeErr != nil:
				last = fmt.Errorf("关闭AI响应: %s", redact(closeErr.Error(), e))
			case len(data) > maxAPIResponse:
				last = fmt.Errorf("AI响应超过16MiB限制")
				retry = false
			case response.StatusCode >= 200 && response.StatusCode < 300:
				cancel()
				return data, nil
			default:
				last = &apiFailure{status: response.StatusCode, detail: redact(string(data), e)}
				retry = response.StatusCode == 408 || response.StatusCode == 429 || response.StatusCode >= 500
			}
		} else {
			last = fmt.Errorf("AI请求失败: %s", redact(err.Error(), e))
		}
		cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !retry || attempt == c.cfg.MaxRetries {
			break
		}
		delay := time.Duration(c.cfg.RetryDelayMS) * time.Millisecond * time.Duration(1<<attempt)
		if err := waitContext(ctx, delay); err != nil {
			return nil, err
		}
	}
	return nil, last
}

func waitContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c apiClient) transcribe(ctx context.Context, p Profile, audio string, language string, duration float64) ([]Segment, string, error) {
	e := p.Transcription
	f, err := os.Open(audio)
	if err != nil {
		return nil, "", fmt.Errorf("打开分段音频: %w", err)
	}
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	fields := map[string]string{"model": e.Model, "response_format": "verbose_json", "timestamp_granularities[]": "segment"}
	if language != "" && language != "auto" {
		fields["language"] = language
	}
	for key, value := range fields {
		if err = writer.WriteField(key, value); err != nil {
			f.Close()
			return nil, "", err
		}
	}
	part, err := writer.CreateFormFile("file", filepath.Base(audio))
	if err != nil {
		f.Close()
		return nil, "", err
	}
	_, copyErr := io.Copy(part, io.LimitReader(f, 25<<20+1))
	closeErr := f.Close()
	if copyErr != nil {
		return nil, "", copyErr
	}
	if closeErr != nil {
		return nil, "", closeErr
	}
	if b.Len() > 25<<20 {
		return nil, "", fmt.Errorf("分段音频超过25MiB，请缩短segment_seconds")
	}
	if err = writer.Close(); err != nil {
		return nil, "", err
	}
	data, err := c.request(ctx, e, "/audio/transcriptions", writer.FormDataContentType(), b.Bytes())
	if err != nil {
		return nil, "", err
	}
	var response struct {
		Text     string    `json:"text"`
		Language string    `json:"language"`
		Segments []Segment `json:"segments"`
	}
	if err = json.Unmarshal(data, &response); err != nil {
		return nil, "", fmt.Errorf("转写响应不是有效JSON")
	}
	if len(response.Segments) == 0 {
		if strings.TrimSpace(response.Text) == "" {
			return nil, response.Language, nil
		}
		return nil, response.Language, fmt.Errorf("转写服务仅返回纯文本，无法建立可靠字幕时间轴；请使用支持verbose_json分段时间戳的模型")
	}
	var segments []Segment
	for _, s := range response.Segments {
		s.Text = cleanLine(s.Text)
		if s.Text == "" {
			continue
		}
		if s.Start < 0 || s.End <= s.Start || s.Start >= duration || s.End > duration+1 {
			return nil, "", fmt.Errorf("转写返回越界或无效时间戳")
		}
		if s.End > duration {
			s.End = duration
		}
		segments = append(segments, s)
	}
	return segments, response.Language, nil
}

func (c apiClient) chat(ctx context.Context, e Endpoint, messages []map[string]string) (string, error) {
	body, err := json.Marshal(map[string]any{"model": e.Model, "messages": messages, "temperature": 0})
	if err != nil {
		return "", err
	}
	data, err := c.request(ctx, e, "/chat/completions", "application/json", body)
	if err != nil {
		return "", err
	}
	var response struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err = json.Unmarshal(data, &response); err != nil || len(response.Choices) == 0 {
		return "", fmt.Errorf("翻译响应缺少choices/message/content")
	}
	text := strings.TrimSpace(response.Choices[0].Message.Content)
	if text == "" {
		return "", fmt.Errorf("翻译响应为空")
	}
	return text, nil
}

func (c apiClient) translateBatch(ctx context.Context, e Endpoint, cues []Segment, target string) ([]string, error) {
	input := make([]map[string]any, len(cues))
	for i, s := range cues {
		input[i] = map[string]any{"id": i + 1, "text": cleanLine(s.Text)}
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	text, err := c.chat(ctx, e, []map[string]string{{"role": "system", "content": "Translate subtitles into " + target + ". Return only a JSON array of objects with id and text. Keep every id in order, preserve count, do not merge lines or add explanation."}, {"role": "user", "content": string(raw)}})
	if err != nil {
		return nil, err
	}
	start, end := strings.Index(text, "["), strings.LastIndex(text, "]")
	if start < 0 || end < start {
		return nil, fmt.Errorf("%w: 翻译没有返回JSON数组", errTranslationFormat)
	}
	var output []struct {
		ID   int    `json:"id"`
		Text string `json:"text"`
		ZH   string `json:"zh"`
	}
	if err = json.Unmarshal([]byte(text[start:end+1]), &output); err != nil || len(output) != len(cues) {
		return nil, fmt.Errorf("%w: 翻译JSON条目数量或格式不匹配", errTranslationFormat)
	}
	result := make([]string, len(cues))
	for i, item := range output {
		if item.Text == "" {
			item.Text = item.ZH
		}
		if item.ID != i+1 || cleanLine(item.Text) == "" {
			return nil, fmt.Errorf("%w: 翻译ID顺序或内容无效", errTranslationFormat)
		}
		result[i] = cleanLine(item.Text)
	}
	return result, nil
}

func (c apiClient) translate(ctx context.Context, p Profile, cues []Segment, target string, bilingual bool, progress func(int) error) ([]Segment, error) {
	if target == "" {
		target = "zh"
	}
	out := append([]Segment(nil), cues...)
	failed := 0
	var last error
	for start := 0; start < len(cues); start += c.cfg.BatchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+c.cfg.BatchSize, len(cues))
		batch := cues[start:end]
		translated, err := c.translateBatch(ctx, p.Translation, batch, target)
		if err != nil {
			if !errors.Is(err, errTranslationFormat) {
				return nil, err
			}
			translated = make([]string, len(batch))
			single := c
			single.cfg.MaxRetries = min(c.cfg.MaxRetries, 1)
			for i, cue := range batch {
				text, singleErr := single.chat(ctx, p.Translation, []map[string]string{{"role": "system", "content": "Translate this subtitle into " + target + ". Return only the translation."}, {"role": "user", "content": cleanLine(cue.Text)}})
				if singleErr != nil {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					failed++
					last = singleErr
					text = "[翻译失败]"
				}
				translated[i] = cleanLine(text)
			}
		}
		for i, text := range translated {
			out[start+i].Text = text
			if bilingual {
				out[start+i].Text += "\n" + cleanLine(cues[start+i].Text)
			}
		}
		if err := progress(end * 100 / len(cues)); err != nil {
			return nil, err
		}
	}
	if failed*100 > len(cues)*30 {
		return nil, fmt.Errorf("翻译失败率超过30%% (%s/%d): %w", strconv.Itoa(failed), len(cues), last)
	}
	return out, nil
}
