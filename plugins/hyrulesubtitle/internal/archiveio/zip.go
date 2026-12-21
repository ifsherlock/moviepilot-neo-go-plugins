package archiveio

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func extractZIP(ctx context.Context, data []byte, opts subtitle.Options) ([]subtitle.Asset, error) {
	if err := zipVolumes(data); err != nil {
		return nil, err
	}
	reader, err := zip.NewReader(contextReaderAt{ctx, bytes.NewReader(data)}, int64(len(data)))
	if err != nil {
		return nil, invalid("ZIP", err)
	}
	if len(reader.File) > MaxMembers {
		return nil, subtitle.ErrResourceLimit
	}
	var limits budget
	for _, f := range reader.File {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		name, err := limits.admit(member{f.Name, f.UncompressedSize64, f.Mode(), f.Flags&1 != 0})
		if err != nil {
			return nil, err
		}
		if f.Mode().IsDir() {
			continue
		}
		stream, err := f.Open()
		if err != nil {
			return nil, invalid("ZIP", err)
		}
		_, readErr := readMember(ctx, stream, name, f.UncompressedSize64)
		err = errors.Join(readErr, stream.Close())
		if err != nil {
			return nil, invalid("ZIP member "+name, err)
		}
	}
	// Preparation and VobSub behavior remain owned by the existing ZIP parser.
	return subtitle.ExtractZIP(ctx, data, subtitle.ZIPOptions{Prepare: opts, Limits: subtitle.ZIPLimits{
		MaxArchiveBytes: MaxInputBytes, MaxMemberBytes: MaxBitmapBytes, MaxTotalBytes: MaxTotalBytes, MaxMembers: MaxMembers, MaxAssets: MaxAssets,
	}})
}

func zipVolumes(data []byte) error {
	// Locate the real end record, excluding coincidental signatures in comments.
	for at := len(data) - 22; at >= max(0, len(data)-65557); at-- {
		if !bytes.Equal(data[at:at+4], []byte{'P', 'K', 5, 6}) {
			continue
		}
		if at+22+int(binary.LittleEndian.Uint16(data[at+20:])) != len(data) {
			continue
		}
		if binary.LittleEndian.Uint16(data[at+4:]) != 0 || binary.LittleEndian.Uint16(data[at+6:]) != 0 {
			return ErrMultiVolume
		}
		if at >= 20 && bytes.Equal(data[at-20:at-16], []byte{'P', 'K', 6, 7}) {
			if binary.LittleEndian.Uint32(data[at-16:]) != 0 || binary.LittleEndian.Uint32(data[at-4:]) != 1 {
				return ErrMultiVolume
			}
		}
		return nil
	}
	return invalid("ZIP", zip.ErrFormat)
}
