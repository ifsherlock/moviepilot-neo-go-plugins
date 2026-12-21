package timeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// SpeechDetector receives one 10 ms mono 16 kHz PCM frame. A native WebRTC VAD
// adapter can be supplied without coupling this package to a C library. Frames
// are reused; the detector must consume them before returning.
type SpeechDetector func(frame []int16) (bool, error)

// MediaOptions configures native media tools, speech classification and alignment.
// With no Detector, the original RMS detector is used and labeled audio:rms.
// Timeout defaults to clamp(Duration*0.15+180s, 180s, 3600s).
type MediaOptions struct {
	Alignment   Options
	FFmpegPath  string
	FFprobePath string
	Duration    time.Duration
	Timeout     time.Duration
	Detector    SpeechDetector
}

func (m MediaOptions) defaults() MediaOptions {
	if m.FFmpegPath == "" {
		m.FFmpegPath = "ffmpeg"
	}
	if m.FFprobePath == "" {
		m.FFprobePath = "ffprobe"
	}
	if m.Timeout <= 0 {
		m.Timeout = max(180*time.Second, min(time.Hour, m.Duration*15/100+180*time.Second))
	}
	return m
}

// AlignMedia starts from a caller-authorized media URL, prefers non-forced text
// subtitle tracks and selects the most populated usable track among the first
// eight eligible streams. Audio is used only when no usable text track exists.
// Probe, extraction, parsing and detector errors are returned without fallback.
func AlignMedia(ctx context.Context, authorizedURL string, candidate subtitle.Document, opts MediaOptions) (Result, error) {
	if err := validateURL(authorizedURL); err != nil {
		return Result{}, err
	}
	normalized, err := normalizeOptions(opts.Alignment)
	if err != nil {
		return Result{}, err
	}
	if _, err = dialogue(candidate); err != nil {
		return Result{}, err
	}
	opts = opts.defaults()
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	reference, found, err := embeddedVAD(ctx, authorizedURL, opts)
	if err != nil {
		return Result{}, err
	}
	if !found {
		reference, err = ExtractAudioVAD(ctx, authorizedURL, opts)
		if err != nil {
			return Result{}, err
		}
	}
	return AlignVAD(reference, candidate, normalized)
}

type mediaStream struct {
	Index       int
	CodecName   string `json:"codec_name"`
	Disposition struct{ Forced int }
}

func embeddedVAD(ctx context.Context, source string, m MediaOptions) (VAD, bool, error) {
	args := []string{"-v", "error", "-select_streams", "s", "-show_entries", "stream=index,codec_name:stream_disposition=forced", "-of", "json"}
	args = append(args, inputArgs(source)...)
	probeCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	data, err := captureMedia(probeCtx, m.FFprobePath, args, source, 1<<20)
	if err != nil {
		return VAD{}, false, fmt.Errorf("probe subtitle streams: %w", err)
	}
	var payload struct{ Streams []mediaStream }
	if err = json.Unmarshal(data, &payload); err != nil {
		return VAD{}, false, fmt.Errorf("decode subtitle streams: %w", err)
	}
	best, count, eligible := VAD{}, 0, 0
	for _, stream := range payload.Streams {
		if !textCodec(stream.CodecName) || stream.Disposition.Forced != 0 {
			continue
		}
		eligible++
		if eligible > 8 {
			break
		}
		args = []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
		args = append(args, inputArgs(source)...)
		args = append(args, "-map", "0:"+strconv.Itoa(stream.Index), "-c:s", "srt", "-f", "srt", "pipe:1")
		data, err = captureMedia(ctx, m.FFmpegPath, args, source, 16<<20)
		if err != nil {
			return VAD{}, false, fmt.Errorf("extract subtitle stream %d: %w", stream.Index, err)
		}
		if len(data) == 0 {
			continue
		}
		doc, err := subtitle.Parse("embedded.srt", data)
		if err != nil {
			return VAD{}, false, fmt.Errorf("parse subtitle stream %d: %w", stream.Index, err)
		}
		events, err := dialogue(doc)
		if errors.Is(err, ErrInsufficientDialogue) {
			continue
		}
		if err != nil {
			return VAD{}, false, err
		}
		if len(events) <= count {
			continue
		}
		values, err := subtitleActivity(events, 1)
		if err != nil {
			return VAD{}, false, err
		}
		best, count = VAD{Values: values, Base: "embedded:" + stream.CodecName}, len(events)
	}
	return best, count > 0, nil
}

func textCodec(codec string) bool {
	switch codec {
	case "ass", "mov_text", "ssa", "subrip", "text", "webvtt":
		return true
	}
	return false
}

// ExtractAudioVAD streams native ffmpeg PCM into the original RMS detector or
// a supplied speech detector. It buffers activity/energy frames, never the PCM.
func ExtractAudioVAD(ctx context.Context, authorizedURL string, media MediaOptions) (VAD, error) {
	if err := validateURL(authorizedURL); err != nil {
		return VAD{}, err
	}
	media = media.defaults()
	ctx, cancel := context.WithTimeout(ctx, media.Timeout)
	defer cancel()
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	args = append(args, inputArgs(authorizedURL)...)
	args = append(args, "-map", "0:a:0", "-vn", "-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1")
	var values []float64
	err := runMedia(ctx, media.FFmpegPath, args, authorizedURL, func(r io.Reader) error {
		var err error
		values, err = readPCM(r, media.Detector)
		return err
	})
	if err != nil {
		return VAD{}, fmt.Errorf("extract audio activity: %w", err)
	}
	base := "audio:rms"
	if media.Detector != nil {
		base = "audio:vad"
	}
	return VAD{Values: values, Base: base}, nil
}
