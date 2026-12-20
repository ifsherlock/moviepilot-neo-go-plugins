package subtitle

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
)

// ZIPLimits bounds both advertised and actual decompressed bytes. Zero fields
// select defaults: archive 50MiB, member 50MiB, total 80MiB, 512 members/100 assets.
type ZIPLimits struct {
	MaxArchiveBytes, MaxMemberBytes, MaxTotalBytes int64
	MaxMembers, MaxAssets                          int
}

// ZIPOptions applies Prepare to each subtitle. Limits include ignored files so
// unsupported entries cannot hide a decompression bomb or an unsafe path.
type ZIPOptions struct {
	Prepare Options
	Limits  ZIPLimits
}

// ReadZIP is the upload convenience API; ExtractZIP also supports cancellation.
func ReadZIP(data []byte, opts ZIPOptions) ([]Asset, error) {
	return ExtractZIP(context.Background(), data, opts)
}

// ExtractZIP returns assets in archive order and verifies all VobSub pairs.
// It never creates files. Duplicate members retain distinct ArchiveIndex values.
func ExtractZIP(ctx context.Context, data []byte, opts ZIPOptions) ([]Asset, error) {
	limits, err := zipLimits(opts.Limits)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if int64(len(data)) > limits.MaxArchiveBytes {
		return nil, ErrResourceLimit
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: ZIP: %v", ErrInvalidContent, err)
	}
	if len(reader.File) > limits.MaxMembers {
		return nil, ErrResourceLimit
	}
	assets := make([]Asset, 0)
	var total int64
	for i, f := range reader.File {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		member, err := safeZIPPath(f)
		if err != nil {
			return nil, fmt.Errorf("member %d: %w", i, err)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Flags&1 != 0 {
			return nil, fmt.Errorf("%w: encrypted ZIP member", ErrUnsupportedFormat)
		}
		if f.UncompressedSize64 > uint64(limits.MaxMemberBytes) || f.UncompressedSize64 > uint64(limits.MaxTotalBytes-total) {
			return nil, ErrResourceLimit
		}
		stream, e := f.Open()
		if e != nil {
			return nil, fmt.Errorf("%w: open member %d: %v", ErrInvalidContent, i, e)
		}
		ceiling := limits.MaxMemberBytes
		if left := limits.MaxTotalBytes - total; left < ceiling {
			ceiling = left
		}
		content, readErr := io.ReadAll(io.LimitReader(contextReader{ctx, stream}, ceiling+1))
		closeErr := stream.Close()
		if readErr != nil {
			return nil, fmt.Errorf("ZIP member %d: %w", i, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("ZIP member %d: %w", i, closeErr)
		}
		if int64(len(content)) > ceiling {
			return nil, ErrResourceLimit
		}
		if uint64(len(content)) != f.UncompressedSize64 {
			return nil, fmt.Errorf("%w: ZIP member size mismatch", ErrInvalidContent)
		}
		total += int64(len(content))
		if !SupportedExtension(member) {
			continue
		}
		if len(assets) >= limits.MaxAssets {
			return nil, ErrResourceLimit
		}
		asset, e := Prepare(member, content, opts.Prepare)
		if e != nil {
			return nil, fmt.Errorf("ZIP member %d (%s): %w", i, member, e)
		}
		asset.OriginalName = member
		asset.ArchiveIndex = i
		assets = append(assets, asset)
	}
	if _, err = PairVobSub(assets); err != nil {
		return nil, err
	}
	return assets, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(b)
}

func safeZIPPath(f *zip.File) (string, error) {
	name := strings.ReplaceAll(f.Name, "\\", "/")
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, ':') {
		return "", ErrUnsafePath
	}
	for _, part := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			return "", ErrUnsafePath
		}
		if err := validateBase(part); err != nil {
			return "", err
		}
	}
	if kind := f.Mode().Type(); kind != 0 && kind != fs.ModeDir {
		return "", fmt.Errorf("%w: special ZIP member", ErrUnsafePath)
	}
	return path.Clean(name), nil
}

func zipLimits(l ZIPLimits) (ZIPLimits, error) {
	if l.MaxArchiveBytes == 0 {
		l.MaxArchiveBytes = 50 << 20
	}
	if l.MaxMemberBytes == 0 {
		l.MaxMemberBytes = 50 << 20
	}
	if l.MaxTotalBytes == 0 {
		l.MaxTotalBytes = 80 << 20
	}
	if l.MaxMembers == 0 {
		l.MaxMembers = 512
	}
	if l.MaxAssets == 0 {
		l.MaxAssets = 100
	}
	const maxBytes = int64(1 << 40)
	if l.MaxArchiveBytes < 0 || l.MaxMemberBytes < 0 || l.MaxTotalBytes < 0 || l.MaxMembers < 0 || l.MaxAssets < 0 || l.MaxMemberBytes >= maxBytes || l.MaxTotalBytes >= maxBytes {
		return l, ErrResourceLimit
	}
	return l, nil
}
