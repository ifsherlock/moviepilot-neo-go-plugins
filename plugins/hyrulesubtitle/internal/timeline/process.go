package timeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

func validateURL(source string) error {
	parsed, err := url.Parse(source)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("timeline media requires an authorized HTTP/HTTPS URL")
	}
	return nil
}

type diagnosticBuffer struct{ buffer bytes.Buffer }

func (b *diagnosticBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.buffer.Len() < 32768 {
		b.buffer.Write(p[:min(n, 32768-b.buffer.Len())])
	}
	return n, nil
}

func runMedia(parent context.Context, executable string, args []string, source string, consume func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.WaitDelay = 2 * time.Second
	var diagnostics diagnosticBuffer
	cmd.Stderr = &diagnostics
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("media stdout: %w", err)
	}
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("start media tool: %w", err)
	}
	readErr := consume(stdout)
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if parent.Err() != nil {
		return parent.Err()
	}
	if waitErr != nil {
		detail := strings.ReplaceAll(strings.TrimSpace(diagnostics.buffer.String()), source, "[authorized media]")
		return errors.Join(readErr, fmt.Errorf("media tool failed: %w: %s", waitErr, detail))
	}
	return readErr
}

func captureMedia(ctx context.Context, executable string, args []string, source string, limit int64) ([]byte, error) {
	var output []byte
	err := runMedia(ctx, executable, args, source, func(r io.Reader) error {
		var err error
		output, err = io.ReadAll(io.LimitReader(r, limit+1))
		if err != nil {
			return err
		}
		if int64(len(output)) > limit {
			return fmt.Errorf("media tool output exceeds %d bytes", limit)
		}
		return nil
	})
	return output, err
}

func inputArgs(source string) []string {
	// Disallow nested file/concat/pipe protocols even inside a remote playlist.
	return []string{"-protocol_whitelist", "http,https,tcp,tls", "-i", source}
}
