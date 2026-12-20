package aisubtitle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func (s *Service) acquireCPU(ctx context.Context, n int) (func(), error) {
	limit := s.config().MaxCPUThreads
	for {
		s.cpuMu.Lock()
		if s.cpuUsed+n <= limit {
			s.cpuUsed += n
			s.cpuMu.Unlock()
			return func() {
				s.cpuMu.Lock()
				s.cpuUsed -= n
				close(s.cpuChanged)
				s.cpuChanged = make(chan struct{})
				s.cpuMu.Unlock()
			}, nil
		}
		changed := s.cpuChanged
		s.cpuMu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
func (s *Service) managedModelPath(name string) string {
	return filepath.Join(s.modelDir, "ggml-"+name+".bin")
}

func (s *Service) localModel(e Endpoint) (string, error) {
	file := e.ModelPath
	if file == "" {
		if !knownModel(e.Model) {
			return "", fmt.Errorf("未识别模型ID，请设置model_path")
		}
		file = s.managedModelPath(e.Model)
	}
	_, err := checkModelFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("本地模型不存在，请先下载或配置model_path")
	}
	if err != nil {
		return "", err
	}
	return file, nil
}

const ggmlMagic = "lmgg"

func checkModelFile(file string) (int64, error) {
	info, err := os.Stat(file)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("本地模型不是有效文件")
	}
	size := info.Size()
	if size < int64(len(ggmlMagic)) {
		return size, fmt.Errorf("本地模型不是有效文件")
	}
	model, err := os.Open(file)
	if err != nil {
		return size, err
	}
	header := make([]byte, len(ggmlMagic))
	_, readErr := io.ReadFull(model, header)
	if err = errors.Join(readErr, model.Close()); err != nil {
		return size, err
	}
	if string(header) != ggmlMagic {
		return size, fmt.Errorf("模型必须为whisper.cpp GGML格式，不能直接复用faster-whisper/CTranslate2权重")
	}
	return size, nil
}
func whisperLanguage(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	switch language {
	case "", "auto", "und":
		return "auto"
	case "eng", "english":
		return "en"
	case "jpn", "jp", "japanese":
		return "ja"
	case "kor", "kr", "korean":
		return "ko"
	case "chi", "zho", "chs", "cht", "chinese":
		return "zh"
	}
	return strings.Split(language, "-")[0]
}
func (s *Service) transcribeCLI(ctx context.Context, cfg Config, e Endpoint, audio, language string, duration float64) (cues []Segment, detected string, err error) {
	model, err := s.localModel(e)
	if err != nil {
		return nil, "", err
	}
	release, err := s.acquireCPU(ctx, e.Threads)
	if err != nil {
		return nil, "", err
	}
	defer release()
	dir, err := os.MkdirTemp(s.tempDir, "whisper-")
	if err != nil {
		return nil, "", err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	output := filepath.Join(dir, "transcript")
	args := []string{"-m", model, "-f", audio, "-t", fmt.Sprint(e.Threads), "-p", "1", "-l", whisperLanguage(language), "-bs", "5", "-tp", "0", "-ojf", "-of", output, "-np"}
	if e.WordTimestamps {
		args = append(args, "-sow", "-ml", "1")
	}
	commandCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.CommandTimeoutSeconds)*time.Second)
	defer cancel()
	if _, err = s.run(commandCtx, e.Binary, args...); err != nil {
		return nil, "", fmt.Errorf("whisper.cpp识别失败: %w", err)
	}
	file, err := os.Open(output + ".json")
	if err != nil {
		return nil, "", fmt.Errorf("whisper-cli未生成JSON结果: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxAPIResponse+1))
	closeErr := file.Close()
	if err = errors.Join(readErr, closeErr); err != nil {
		return nil, "", err
	}
	if len(data) > maxAPIResponse {
		return nil, "", fmt.Errorf("whisper-cli结果超过16MiB")
	}
	return parseWhisperJSON(data, duration, e.WordTimestamps)
}

type whisperOffset struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

func parseWhisperJSON(data []byte, duration float64, useWords bool) ([]Segment, string, error) {
	var response struct {
		Result struct {
			Language string `json:"language"`
		} `json:"result"`
		Transcription []struct {
			Offsets whisperOffset `json:"offsets"`
			Text    string        `json:"text"`
			Tokens  []struct {
				Text    string        `json:"text"`
				ID      int           `json:"id"`
				Offsets whisperOffset `json:"offsets"`
			} `json:"tokens"`
		} `json:"transcription"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, "", fmt.Errorf("whisper-cli返回无效JSON")
	}
	var segments []Segment
	for _, item := range response.Transcription {
		if cleanLine(item.Text) == "" {
			continue
		}
		if useWords {
			var words []Segment
			for _, token := range item.Tokens {
				if token.ID >= 50256 || token.Offsets.To <= token.Offsets.From || strings.TrimSpace(token.Text) == "" {
					continue
				}
				word := Segment{Start: token.Offsets.From / 1000, End: token.Offsets.To / 1000, Text: token.Text}
				if word.Start < 0 || word.End > duration+1 {
					continue
				}
				if len(words) > 0 && !strings.HasPrefix(token.Text, " ") && !strings.HasPrefix(token.Text, "\n") {
					words[len(words)-1].Text += word.Text
					words[len(words)-1].End = word.End
				} else {
					word.Text = strings.TrimSpace(word.Text)
					words = append(words, word)
				}
			}
			if len(words) > 0 {
				segments = append(segments, words...)
				continue
			}
		}
		segments = append(segments, Segment{Start: item.Offsets.From / 1000, End: item.Offsets.To / 1000, Text: cleanLine(item.Text)})
	}
	if useWords {
		segments = groupWords(segments)
	}
	var last float64
	for i := range segments {
		cue := &segments[i]
		if cue.Start < 0 || cue.End <= cue.Start || cue.Start >= duration || cue.End > duration+1 || cue.Start < last {
			return nil, "", fmt.Errorf("whisper-cli返回无效或逆序时间戳")
		}
		if cue.End > duration {
			cue.End = duration
		}
		cue.Text = cleanLine(cue.Text)
		last = cue.Start
	}
	return segments, response.Result.Language, nil
}
func groupWords(words []Segment) []Segment {
	var out []Segment
	var current Segment
	flush := func() {
		if current.Text != "" {
			out = append(out, current)
			current = Segment{}
		}
	}
	for _, word := range words {
		if current.Text != "" && (word.End-current.Start > 6 || utf8.RuneCountInString(current.Text)+utf8.RuneCountInString(word.Text) > 42 || word.Start-current.End > 1.5) {
			flush()
		}
		if current.Text == "" {
			current = word
		} else {
			current.End = word.End
			last, _ := utf8.DecodeLastRuneInString(current.Text)
			first, _ := utf8.DecodeRuneInString(word.Text)
			if unicode.IsLetter(last) && unicode.IsLetter(first) && last < 128 && first < 128 {
				current.Text += " "
			}
			current.Text += word.Text
		}
		last, _ := utf8.DecodeLastRuneInString(current.Text)
		if strings.ContainsRune(".!?。！？", last) {
			flush()
		}
	}
	flush()
	return out
}
