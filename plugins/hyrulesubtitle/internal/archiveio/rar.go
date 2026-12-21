package archiveio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
	"github.com/nwaples/rardecode/v2"
)

func extractRAR(ctx context.Context, data []byte, opts subtitle.Options) ([]subtitle.Asset, error) {
	if err := rarVolume(data); err != nil {
		return nil, err
	}
	reader, err := rardecode.NewReader(contextReader{ctx, bytes.NewReader(data)}, rardecode.MaxDictionarySize(MaxTotalBytes))
	if err != nil {
		return nil, rarError(err)
	}
	assets := make([]subtitle.Asset, 0)
	var limits budget
	for index := 0; ; index++ {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, rarError(err)
		}
		if header.UnKnownSize || header.UnPackedSize < 0 {
			return nil, subtitle.ErrResourceLimit
		}
		mode := header.Mode()
		if header.LinkType != rardecode.LinkTypeNone || header.HostOS == rardecode.HostOSWindows && header.Attributes&0x400 != 0 {
			mode |= fs.ModeSymlink
		}
		if header.HostOS == rardecode.HostOSUnix {
			kind := header.Attributes & 0xf000
			if kind != 0 && kind != 0x8000 && kind != 0x4000 {
				mode |= fs.ModeIrregular
			}
		}
		name, err := limits.admit(member{header.Name, uint64(header.UnPackedSize), mode, header.Encrypted || header.HeaderEncrypted})
		if err != nil {
			return nil, err
		}
		if header.IsDir {
			continue
		}
		content, err := readMember(ctx, reader, name, uint64(header.UnPackedSize))
		if err != nil {
			return nil, rarError(err)
		}
		if !subtitle.SupportedExtension(name) {
			continue
		}
		asset, err := prepare(name, index, content, opts)
		if err != nil {
			return nil, err
		}
		assets = append(assets, asset)
	}
	return assets, nil
}

func rarError(err error) error {
	if errors.Is(err, rardecode.ErrArchiveEncrypted) || errors.Is(err, rardecode.ErrArchivedFileEncrypted) {
		return errors.Join(ErrEncrypted, err)
	}
	if errors.Is(err, rardecode.ErrMultiVolume) || errors.Is(err, rardecode.ErrFileNameRequired) || errors.Is(err, rardecode.ErrBadVolumeNumber) {
		return errors.Join(ErrMultiVolume, err)
	}
	return invalid("RAR", err)
}

func rarVolume(data []byte) error {
	if bytes.HasPrefix(data, []byte("Rar!\x1a\x07\x00")) {
		if len(data) < 14 {
			return invalid("RAR", io.ErrUnexpectedEOF)
		}
		if data[9] == 0x73 && binary.LittleEndian.Uint16(data[10:])&1 != 0 {
			return ErrMultiVolume
		}
		return nil
	}
	if !bytes.HasPrefix(data, []byte("Rar!\x1a\x07\x01\x00")) {
		return invalid("RAR", rardecode.ErrUnknownVersion)
	}
	c := headerCursor{data: data[8:]}
	c.skip(4)
	size := c.uleb()
	if size > uint64(len(c.data)) {
		return invalid("RAR", io.ErrUnexpectedEOF)
	}
	kind, flags := c.uleb(), c.uleb()
	if flags&1 != 0 {
		c.uleb()
	}
	if flags&2 != 0 {
		c.uleb()
	}
	if kind == 4 {
		return ErrEncrypted
	}
	if kind == 1 && c.uleb()&1 != 0 {
		return ErrMultiVolume
	}
	return c.err
}
