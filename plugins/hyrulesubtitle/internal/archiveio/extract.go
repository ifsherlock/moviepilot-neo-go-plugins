// Package archiveio extracts bounded subtitle archives entirely in memory.
package archiveio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// Fixed budgets include ignored entries and decompressed source bytes.
const (
	MaxInputBytes  = 100 << 20
	MaxBitmapBytes = 50 << 20
	MaxTextBytes   = 20 << 20
	MaxTotalBytes  = 80 << 20
	MaxMembers     = 512
	MaxAssets      = 100
	MaxPathDepth   = 16
)

// Policy errors support errors.Is alongside subtitle's domain errors.
var (
	ErrEncrypted     = errors.New("encrypted archive is not supported")
	ErrMultiVolume   = errors.New("multi-volume archive is not supported")
	ErrNestedArchive = errors.New("nested archive is not supported")
)

var volumeName = regexp.MustCompile("(?i)(\\.part[0-9]+\\.rar|\\.r[0-9]{2}|\\.7z\\.[0-9]{3}|\\.z[0-9]{2})$")

// Extract accepts ZIP, RAR4/RAR5 and 7z, preserving archive order and member
// indices. It returns no partial assets on failure. Nested archives are rejected.
// name identifies the format; the matching signature must also be present.
func Extract(ctx context.Context, name string, data []byte, opts subtitle.Options) ([]subtitle.Asset, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) > MaxInputBytes {
		return nil, subtitle.ErrResourceLimit
	}
	if volumeName.MatchString(name) {
		return nil, ErrMultiVolume
	}
	var assets []subtitle.Asset
	var err error
	switch strings.ToLower(path.Ext(name)) {
	case ".zip":
		assets, err = extractZIP(ctx, data, opts)
	case ".rar":
		assets, err = extractRAR(ctx, data, opts)
	case ".7z":
		assets, err = extract7z(ctx, data, opts)
	default:
		return nil, subtitle.ErrUnsupportedFormat
	}
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if _, err = subtitle.PairVobSub(assets); err != nil {
		return nil, err
	}
	return assets, nil
}

type member struct {
	name      string
	size      uint64
	mode      fs.FileMode
	encrypted bool
}
type budget struct {
	members, assets int
	total           uint64
}

func (b *budget) admit(m member) (string, error) {
	b.members++
	if b.members > MaxMembers {
		return "", subtitle.ErrResourceLimit
	}
	name, err := safePath(m.name)
	if err != nil {
		return "", err
	}
	if kind := m.mode.Type(); kind != 0 && kind != fs.ModeDir {
		return "", subtitle.ErrUnsafePath
	}
	if m.encrypted {
		return "", ErrEncrypted
	}
	if m.mode.IsDir() {
		return name, nil
	}
	if isArchive(name) {
		return "", ErrNestedArchive
	}
	if m.size > MaxBitmapBytes || m.size > MaxTotalBytes-b.total {
		return "", subtitle.ErrResourceLimit
	}
	if subtitle.SupportedExtension(name) {
		b.assets++
		if b.assets > MaxAssets {
			return "", subtitle.ErrResourceLimit
		}
	}
	b.total += m.size
	return name, nil
}

func safePath(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, ':') {
		return "", subtitle.ErrUnsafePath
	}
	parts := strings.Split(strings.TrimSuffix(name, "/"), "/")
	if len(parts) > MaxPathDepth {
		return "", fmt.Errorf("%w: directory depth exceeds %d", subtitle.ErrResourceLimit, MaxPathDepth)
	}
	for _, part := range parts {
		if err := safeComponent(part); err != nil {
			return "", err
		}
	}
	return name, nil
}

func isArchive(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".rar", ".7z":
		return true
	}
	return volumeName.MatchString(name)
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > 32<<10 {
		p = p[:32<<10]
	}
	return r.reader.Read(p)
}

type contextReaderAt struct {
	ctx    context.Context
	reader io.ReaderAt
}

func (r contextReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.ReadAt(p, off)
}

func readMember(ctx context.Context, reader io.Reader, name string, size uint64) ([]byte, error) {
	// Peek only enough to distinguish binary .sub and PGS from text. The final
	// classification below is authoritative, including for misleading suffixes.
	prefix := make([]byte, min(size, 13))
	if _, err := io.ReadFull(contextReader{ctx, reader}, prefix); err != nil {
		return nil, err
	}
	ceiling := int64(MaxTextBytes)
	ext := strings.ToLower(path.Ext(name))
	if ext == ".sup" || ext == ".idx" || bytes.HasPrefix(prefix, []byte("PG")) || bytes.HasPrefix(prefix, []byte{0, 0, 1, 0xba}) || bytes.HasPrefix(prefix, []byte{0, 0, 1, 0xbd}) {
		ceiling = MaxBitmapBytes
	}
	if size > uint64(ceiling) {
		return nil, subtitle.ErrResourceLimit
	}
	content, err := io.ReadAll(io.LimitReader(contextReader{ctx, io.MultiReader(bytes.NewReader(prefix), reader)}, ceiling+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > ceiling {
		return nil, subtitle.ErrResourceLimit
	}
	if uint64(len(content)) != size {
		return nil, fmt.Errorf("%w: member size mismatch", subtitle.ErrInvalidContent)
	}
	info, classifyErr := subtitle.Classify(name, content)
	if (classifyErr != nil || !info.Bitmap) && len(content) > MaxTextBytes {
		return nil, subtitle.ErrResourceLimit
	}
	if isArchiveSignature(content) {
		return nil, ErrNestedArchive
	}
	return content, nil
}

func prepare(name string, index int, content []byte, opts subtitle.Options) (subtitle.Asset, error) {
	asset, err := subtitle.Prepare(name, content, opts)
	if err != nil {
		return subtitle.Asset{}, err
	}
	asset.OriginalName, asset.ArchiveIndex = name, index
	return asset, nil
}

func invalid(format string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, subtitle.ErrResourceLimit) || errors.Is(err, ErrEncrypted) || errors.Is(err, ErrMultiVolume) {
		return err
	}
	return fmt.Errorf("%w: %s: %w", subtitle.ErrInvalidContent, format, err)
}

func isArchiveSignature(data []byte) bool {
	return bytes.HasPrefix(data, []byte{'P', 'K', 3, 4}) || bytes.HasPrefix(data, []byte("Rar!\x1a\x07")) || bytes.HasPrefix(data, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c})
}
