package archiveio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"

	"github.com/bodgit/sevenzip"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func extract7z(ctx context.Context, data []byte, opts subtitle.Options) ([]subtitle.Asset, error) {
	if err := inspect7z(ctx, data); err != nil {
		return nil, invalid("7z header", err)
	}
	reader, err := sevenzip.NewReader(contextReaderAt{ctx, bytes.NewReader(data)}, int64(len(data)))
	if err != nil {
		return nil, sevenError(err)
	}
	var limits budget
	assets := make([]subtitle.Asset, 0)
	for index, file := range reader.File {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		mode := file.Mode()
		if file.Attributes&0x400 != 0 {
			return nil, subtitle.ErrUnsafePath
		} // Windows reparse point.
		name, err := limits.admit(member{file.Name, file.UncompressedSize, mode, false})
		if err != nil {
			return nil, err
		}
		if mode.IsDir() {
			continue
		}
		stream, err := file.Open()
		if err != nil {
			return nil, sevenError(err)
		}
		content, readErr := readMember(ctx, stream, name, file.UncompressedSize)
		err = errors.Join(readErr, stream.Close())
		if err != nil {
			return nil, sevenError(err)
		}
		// sevenzip exposes the digest but does not verify per-file CRC on Read.
		if file.CRC32 != 0 && crc32.ChecksumIEEE(content) != file.CRC32 {
			return nil, invalid("7z CRC", subtitle.ErrInvalidContent)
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

func sevenError(err error) error {
	var readErr *sevenzip.ReadError
	if errors.As(err, &readErr) && readErr.Encrypted {
		return errors.Join(ErrEncrypted, err)
	}
	return invalid("7z", err)
}

func inspect7z(ctx context.Context, data []byte) error {
	if len(data) < 32 || !bytes.Equal(data[:6], []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}) {
		return io.ErrUnexpectedEOF
	}
	if crc32.ChecksumIEEE(data[12:32]) != binary.LittleEndian.Uint32(data[8:]) {
		return subtitle.ErrInvalidContent
	}
	offset, size := binary.LittleEndian.Uint64(data[12:]), binary.LittleEndian.Uint64(data[20:])
	if offset > uint64(len(data)-32) || size > uint64(len(data)-32)-offset {
		return io.ErrUnexpectedEOF
	}
	if size > maxHeaderBytes {
		return subtitle.ErrResourceLimit
	}
	if size == 0 {
		return nil
	}
	start := 32 + int(offset)
	header := data[start : start+int(size)]
	if crc32.ChecksumIEEE(header) != binary.LittleEndian.Uint32(data[28:]) {
		return subtitle.ErrInvalidContent
	}
	if header[0] == 0x17 {
		var err error
		header, err = decodeHeader(ctx, data, header, start)
		if err != nil {
			return err
		}
	}
	return inspectHeader(header)
}

func decodeHeader(ctx context.Context, data, encoded []byte, start int) ([]byte, error) {
	c := headerCursor{data: encoded, at: 1}
	layout := c.streams()
	if c.err != nil {
		return nil, c.err
	}
	if len(layout.outputs) != 1 {
		return nil, subtitle.ErrUnsupportedFormat
	}
	for _, size := range layout.sizes {
		if size > maxHeaderBytes {
			return nil, subtitle.ErrResourceLimit
		}
	}
	// Present the encoded metadata as one ordinary file to the mature decoder.
	// Its original packed bytes and method IDs stay intact; no codec is copied or
	// globally replaced. Joining ReaderAt slices avoids copying the media payload.
	plain := append([]byte{1, 4}, encoded[1:]...)
	plain = append(plain, 5, 1, 17, 5, 0, 'h', 0, 0, 0, 0, 0)
	signature := append([]byte(nil), data[:32]...)
	binary.LittleEndian.PutUint64(signature[20:], uint64(len(plain)))
	binary.LittleEndian.PutUint32(signature[28:], crc32.ChecksumIEEE(plain))
	binary.LittleEndian.PutUint32(signature[8:], crc32.ChecksumIEEE(signature[12:]))
	joined := joinedReaderAt{signature, data[32:start], plain}
	reader, err := sevenzip.NewReader(contextReaderAt{ctx, joined}, int64(start+len(plain)))
	if err != nil {
		return nil, sevenError(err)
	}
	if len(reader.File) != 1 || reader.File[0].UncompressedSize > maxHeaderBytes {
		return nil, subtitle.ErrResourceLimit
	}
	stream, err := reader.File[0].Open()
	if err != nil {
		return nil, sevenError(err)
	}
	decoded, readErr := io.ReadAll(io.LimitReader(contextReader{ctx, stream}, maxHeaderBytes+1))
	if err = errors.Join(readErr, stream.Close()); err != nil {
		return nil, sevenError(err)
	}
	if len(decoded) > maxHeaderBytes {
		return nil, subtitle.ErrResourceLimit
	}
	if uint64(len(decoded)) != reader.File[0].UncompressedSize {
		return nil, io.ErrUnexpectedEOF
	}
	if reader.File[0].CRC32 != 0 && crc32.ChecksumIEEE(decoded) != reader.File[0].CRC32 {
		return nil, subtitle.ErrInvalidContent
	}
	return decoded, nil
}

type joinedReaderAt [][]byte

func (r joinedReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, subtitle.ErrInvalidContent
	}
	total := 0
	for _, part := range r {
		if offset >= int64(len(part)) {
			offset -= int64(len(part))
			continue
		}
		n := copy(p[total:], part[offset:])
		total += n
		offset = 0
		if total == len(p) {
			return total, nil
		}
	}
	return total, io.EOF
}
