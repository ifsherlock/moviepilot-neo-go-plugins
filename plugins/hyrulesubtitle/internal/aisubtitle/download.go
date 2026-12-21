package aisubtitle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

const downloadModelKind = "download_model"

var modelNames = []string{"tiny", "tiny.en", "base", "base.en", "small", "small.en", "medium", "medium.en", "large-v3", "large-v3-turbo"}

func knownModel(name string) bool {
	for _, candidate := range modelNames {
		if name == candidate {
			return true
		}
	}
	return false
}

type ModelDownloadRequest struct {
	ProfileID string `json:"profile_id"`
	Model     string `json:"model,omitempty"`
	URL       string `json:"url,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
}
type ModelDownloadResult struct {
	Model  string `json:"model"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

func (s *Service) runJob(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	if err := s.waitReady(ctx); err != nil {
		return nil, err
	}
	if job.Kind == downloadModelKind {
		return s.downloadModel(ctx, job, report)
	}
	return s.generate(ctx, job, report)
}
func (s *Service) submitModel(ctx context.Context, req ModelDownloadRequest) (jobqueue.Job, error) {
	if err := ctx.Err(); err != nil {
		return jobqueue.Job{}, err
	}
	if req.ProfileID != "" || req.Model == "" {
		p, err := s.config().profile(req.ProfileID)
		if err != nil {
			return jobqueue.Job{}, err
		}
		if p.Transcription.Engine != "whisper_cpp" {
			return jobqueue.Job{}, fmt.Errorf("当前profile不是whisper_cpp引擎")
		}
		req.ProfileID = p.ID
		if req.Model == "" {
			req.Model = p.Transcription.Model
		}
	}
	if !knownModel(req.Model) {
		return jobqueue.Job{}, fmt.Errorf("不支持下载该模型ID，请为自定义模型设置model_path")
	}
	if req.URL != "" {
		u, err := url.Parse(req.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return jobqueue.Job{}, fmt.Errorf("模型URL必须是不含凭据及查询参数的HTTP地址")
		}
	}
	if req.SHA256 != "" {
		decoded, err := hex.DecodeString(req.SHA256)
		if err != nil || len(decoded) != 32 {
			return jobqueue.Job{}, fmt.Errorf("sha256必须为64位十六进制")
		}
		req.SHA256 = strings.ToLower(req.SHA256)
	}
	// The request payload stores a model name; the managed destination is never caller-selected.
	fingerprint := sha256.Sum256([]byte(req.Model + "\x00" + req.URL + "\x00" + req.SHA256))
	key := "model:" + hex.EncodeToString(fingerprint[:])
	// Queue keys survive completion. Concurrent reinstalls must share the same next key.
	for _, prev := range slices.Backward(s.jobs.List()) {
		if prev.Kind != downloadModelKind || (prev.Key != key && !strings.HasPrefix(prev.Key, key+":")) {
			continue
		}
		switch prev.State {
		case jobqueue.Queued, jobqueue.Running:
			return prev, nil
		case jobqueue.Completed:
			_, err := checkModelFile(s.managedModelPath(req.Model))
			if err == nil {
				return prev, nil
			}
			if errors.Is(err, os.ErrPermission) {
				return jobqueue.Job{}, err
			}
		}
		key += ":" + prev.ID
		break
	}
	return s.jobs.Submit(downloadModelKind, key, req)
}
func (s *Service) downloadModelHTTP(w http.ResponseWriter, r *http.Request) {
	var req ModelDownloadRequest
	if err := httpapi.Decode(w, r, &req, 8192); err != nil {
		s.httpError(w, err)
		return
	}
	job, err := s.submitModel(r.Context(), req)
	if err != nil {
		s.httpError(w, err)
		return
	}
	httpapi.OK(w, viewJob(job, false))
}

func (s *Service) downloadModel(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (result json.RawMessage, err error) {
	var req ModelDownloadRequest
	if err = json.Unmarshal(job.Payload, &req); err != nil {
		return nil, err
	}
	if !knownModel(req.Model) {
		return nil, fmt.Errorf("持久任务中的模型ID无效")
	}
	cfg := s.config()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.ModelTimeoutSeconds)*time.Second)
	defer cancel()
	address := req.URL
	if address == "" {
		address = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-" + req.Model + ".bin"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 8 {
			return fmt.Errorf("模型下载重定向过多")
		}
		if next.URL.Scheme != "http" && next.URL.Scheme != "https" || via[0].URL.Scheme == "https" && next.URL.Scheme != "https" {
			return fmt.Errorf("模型下载拒绝不安全重定向")
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("创建模型下载请求失败")
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("模型下载请求失败: %s", toolURLRE.ReplaceAllString(err.Error(), "[model URL]"))
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("模型下载HTTP %d", response.StatusCode)
	}
	if response.ContentLength > cfg.ModelMaxBytes {
		return nil, fmt.Errorf("模型超过model_max_bytes限制")
	}
	file, err := os.CreateTemp(s.modelDir, ".download-*.part")
	if err != nil {
		return nil, err
	}
	temporary := file.Name()
	closed := false
	defer func() {
		if !closed {
			err = errors.Join(err, file.Close())
		}
		if removeErr := os.Remove(temporary); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	hash := sha256.New()
	writer := io.MultiWriter(file, hash)
	buffer := make([]byte, 256<<10)
	var total int64
	var header []byte
	lastReport := time.Time{}
	for {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			if total+int64(n) > cfg.ModelMaxBytes {
				return nil, fmt.Errorf("模型超过model_max_bytes限制")
			}
			if len(header) < len(ggmlMagic) {
				header = append(header, buffer[:min(n, len(ggmlMagic)-len(header))]...)
			}
			if _, err = writer.Write(buffer[:n]); err != nil {
				return nil, err
			}
			total += int64(n)
		}
		if time.Since(lastReport) >= time.Second {
			percent := 1
			if response.ContentLength > 0 {
				percent = int(total * 95 / response.ContentLength)
			}
			if err = report(jobqueue.Progress{Percent: min(95, percent), Stage: "model_download", Message: fmt.Sprintf("已下载 %d MiB", total>>20)}); err != nil {
				return nil, err
			}
			lastReport = time.Now()
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("模型下载中断: %s", toolURLRE.ReplaceAllString(readErr.Error(), "[model URL]"))
		}
	}
	if string(header) != ggmlMagic {
		return nil, fmt.Errorf("下载内容不是whisper.cpp GGML模型")
	}
	if response.ContentLength >= 0 && total != response.ContentLength {
		return nil, fmt.Errorf("模型下载长度不完整")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if req.SHA256 != "" && digest != req.SHA256 {
		return nil, fmt.Errorf("模型SHA256校验不匹配")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = file.Sync(); err != nil {
		return nil, err
	}
	closeErr := file.Close()
	closed = true
	if closeErr != nil {
		return nil, closeErr
	}
	if err = report(jobqueue.Progress{Percent: 99, Stage: "model_publish", Message: "模型下载完整，发布到私有模型目录"}); err != nil {
		return nil, err
	}
	destination := s.managedModelPath(req.Model)
	if err = os.Rename(temporary, destination); err != nil {
		return nil, err
	}
	return json.Marshal(ModelDownloadResult{Model: req.Model, Path: destination, Bytes: total, SHA256: digest})
}
