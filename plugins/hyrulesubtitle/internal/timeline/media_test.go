package timeline

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func requireMediaTools(t *testing.T) {
	t.Helper()
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s unavailable: %v", name, err)
		}
	}
}

func serveMedia(t *testing.T, data []byte) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "fixture", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(server.Close)
	return server.URL + "/authorized"
}

func subtitleMedia(t *testing.T, duration float64, docs []subtitle.Document, forced []bool) []byte {
	t.Helper()
	dir := t.TempDir()
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono"}
	for i, doc := range docs {
		data, err := doc.Encode(subtitle.SRT)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dir, string(rune('a'+i))+".srt")
		if err = os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-i", name)
	}
	args = append(args, "-map", "0:a")
	for i := range docs {
		args = append(args, "-map", strconv.Itoa(i+1)+":s")
	}
	for i, isForced := range forced {
		disposition := "0"
		if isForced {
			disposition = "forced"
		}
		args = append(args, "-disposition:s:"+strconv.Itoa(i), disposition)
	}
	args = append(args, "-t", strconv.FormatFloat(duration, 'f', 6, 64), "-c:a", "pcm_s16le", "-c:s", "srt", "-f", "matroska", "pipe:1")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	var out, diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	if err := cmd.Run(); err != nil {
		t.Fatalf("fixture creation: %v: %s", err, diagnostics.String())
	}
	return out.Bytes()
}

func TestAlignMediaPrefersFullNonForcedTrack(t *testing.T) {
	requireMediaTools(t)
	reference := fixtureDoc(12)
	short := clone(reference)
	short.Cues = short.Cues[:4]
	forced := candidateFor(reference, -8, 1)
	forced.Cues = append(forced.Cues, clone(forced).Cues...)
	duration := reference.Cues[len(reference.Cues)-1].End.Seconds() + 12
	media := subtitleMedia(t, duration, []subtitle.Document{forced, short, reference}, []bool{true, false, false})
	var detectorCalls atomic.Int64
	result, err := AlignMedia(context.Background(), serveMedia(t, media), candidateFor(reference, -3.5, 1), MediaOptions{
		Detector: func([]int16) (bool, error) {
			detectorCalls.Add(1)
			return false, errors.New("audio must not be selected")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || result.Base != "embedded:subrip" || math.Abs(result.OffsetSeconds+3.5) > 0.02 || detectorCalls.Load() != 0 {
		t.Fatalf("wrong reference: %+v audio calls=%d", summary(result), detectorCalls.Load())
	}
	encoded, err := result.Document.Encode(subtitle.SRT)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subtitle.Parse("ai-input.srt", encoded)
	if err != nil || len(parsed.Cues) != len(reference.Cues) {
		t.Fatalf("AI input encode: %v", err)
	}
}

func TestAlignMediaFallsBackOnlyWithoutUsableText(t *testing.T) {
	requireMediaTools(t)
	reference := fixtureDoc(12)
	duration := reference.Cues[len(reference.Cues)-1].End.Seconds() + 3
	url := serveMedia(t, fixtureWAV(reference, duration))
	for _, tc := range []struct {
		name     string
		detector SpeechDetector
		applied  bool
	}{
		{"rms", nil, false}, {"native_detector", energyDetector, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := AlignMedia(context.Background(), url, candidateFor(reference, -3.5, 1), MediaOptions{Detector: tc.detector})
			if err != nil {
				t.Fatal(err)
			}
			if result.Applied != tc.applied || !strings.HasPrefix(result.Base, "audio:") || math.Abs(result.OffsetSeconds+3.5) > 0.03 {
				t.Fatalf("%+v", summary(result))
			}
		})
	}
}

func TestAlignMediaForcedOrSparseTrackUsesAudio(t *testing.T) {
	requireMediaTools(t)
	reference := fixtureDoc(5)
	sparse := clone(reference)
	sparse.Cues = sparse.Cues[:3]
	duration := reference.Cues[len(reference.Cues)-1].End.Seconds() + 2
	for _, tc := range []struct {
		name   string
		doc    subtitle.Document
		forced bool
	}{
		{"forced_only", reference, true}, {"sparse_text", sparse, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			media := subtitleMedia(t, duration, []subtitle.Document{tc.doc}, []bool{tc.forced})
			_, err := AlignMedia(context.Background(), serveMedia(t, media), reference, MediaOptions{})
			// The fixture's audio is silent. This error proves that unusable text was
			// intentionally bypassed and the actual audio path ran.
			if !errors.Is(err, ErrUnstableAudio) {
				t.Fatalf("want audio silence error, got %v", err)
			}
		})
	}
}

func TestAlignMediaReferenceFailureDoesNotFallback(t *testing.T) {
	requireMediaTools(t)
	reference := fixtureDoc(6)
	duration := reference.Cues[len(reference.Cues)-1].End.Seconds() + 2
	data := subtitleMedia(t, duration, []subtitle.Document{reference}, []bool{false})
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) > 1 {
			http.Error(w, "fixture extraction denied", http.StatusForbidden)
			return
		}
		http.ServeContent(w, r, "fixture.mkv", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	_, err := AlignMedia(context.Background(), server.URL, reference, MediaOptions{})
	if err == nil || !strings.Contains(err.Error(), "extract subtitle stream") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("extraction failure hidden: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("unexpected fallback or retries: %d requests", requests.Load())
	}
}

func TestMediaErrorsAndCancellation(t *testing.T) {
	requireMediaTools(t)
	reference := fixtureDoc(5)
	for _, source := range []string{"/host/movie.mkv", "file:///host/movie.mkv", "concat:http://example/a|file:/etc/passwd", ""} {
		if _, err := AlignMedia(context.Background(), source, reference, MediaOptions{}); err == nil {
			t.Fatalf("accepted %q", source)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "denied", http.StatusForbidden) }))
	defer server.Close()
	_, err := AlignMedia(context.Background(), server.URL, reference, MediaOptions{})
	if err == nil || !strings.Contains(err.Error(), "probe subtitle streams") {
		t.Fatalf("probe failure hidden: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = AlignMedia(ctx, server.URL, reference, MediaOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	url := serveMedia(t, fixtureWAV(reference, reference.Cues[len(reference.Cues)-1].End.Seconds()+1))
	detectorErr := errors.New("native classifier unavailable")
	_, err = ExtractAudioVAD(context.Background(), url, MediaOptions{Detector: func([]int16) (bool, error) { return false, detectorErr }})
	if !errors.Is(err, detectorErr) {
		t.Fatalf("detector failure lost: %v", err)
	}
}
