package archiveio

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"testing"
	"unicode/utf16"

	"github.com/ulikunitz/xz/lzma"
)

const sampleSRT = "1\n00:00:01,000 --> 00:00:02,000\nHello world\n\n"

type fixtureMember struct {
	name  string
	data  []byte
	mode  uint32
	flags uint16
}

func sampleMembers() []fixtureMember {
	return []fixtureMember{{name: "Show.S01E02.en.srt", data: []byte(sampleSRT)}}
}

func makeZIP(t *testing.T, members []fixtureMember) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, m := range members {
		header := zip.FileHeader{Name: m.name, Method: zip.Deflate, Flags: m.flags}
		if m.mode != 0 {
			header.CreatorVersion = 3 << 8
			header.ExternalAttrs = m.mode << 16
		}
		stream, err := writer.CreateHeader(&header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = stream.Write(m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func rarBlock(kind byte, flags uint16, body []byte) []byte {
	header := make([]byte, 7+len(body))
	header[2] = kind
	binary.LittleEndian.PutUint16(header[3:], flags)
	binary.LittleEndian.PutUint16(header[5:], uint16(len(header)))
	copy(header[7:], body)
	binary.LittleEndian.PutUint16(header, uint16(crc32.ChecksumIEEE(header[2:])))
	return header
}

func makeRAR4(members []fixtureMember, mainFlags uint16) []byte {
	out := append([]byte("Rar!\x1a\x07\x00"), rarBlock(0x73, mainFlags, make([]byte, 6))...)
	for _, m := range members {
		body := make([]byte, 25+len(m.name))
		binary.LittleEndian.PutUint32(body, uint32(len(m.data)))
		binary.LittleEndian.PutUint32(body[4:], uint32(len(m.data)))
		body[8] = 3 // Unix host in RAR4.
		binary.LittleEndian.PutUint32(body[9:], crc32.ChecksumIEEE(m.data))
		body[17], body[18] = 20, 0x30 // stored member, RAR 2.0 compatible.
		binary.LittleEndian.PutUint16(body[19:], uint16(len(m.name)))
		mode := m.mode
		if mode == 0 {
			mode = 0x81a4
		}
		binary.LittleEndian.PutUint32(body[21:], mode)
		copy(body[25:], m.name)
		out = append(out, rarBlock(0x74, 0x8000|m.flags, body)...)
		out = append(out, m.data...)
	}
	return append(out, rarBlock(0x7b, 0, nil)...)
}

func rar5Block(header []byte) []byte {
	size := binary.AppendUvarint(nil, uint64(len(header)))
	data := append(size, header...)
	out := binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE(data))
	return append(out, data...)
}

func makeRAR5(members []fixtureMember, flags byte) []byte {
	out := append([]byte("Rar!\x1a\x07\x01\x00"), rar5Block([]byte{1, 0, flags})...)
	for _, m := range members {
		header := []byte{2, 2}
		header = binary.AppendUvarint(header, uint64(len(m.data)))
		header = append(header, 4)
		header = binary.AppendUvarint(header, uint64(len(m.data)))
		mode := m.mode
		if mode == 0 {
			mode = 0x81a4
		}
		header = binary.AppendUvarint(header, uint64(mode))
		header = binary.LittleEndian.AppendUint32(header, crc32.ChecksumIEEE(m.data))
		header = append(header, 0, 1) // stored, Unix.
		header = binary.AppendUvarint(header, uint64(len(m.name)))
		header = append(header, m.name...)
		out = append(out, rar5Block(header)...)
		out = append(out, m.data...)
	}
	return append(out, rar5Block([]byte{5, 0, 0})...)
}

func sevenNumber(value uint64) []byte {
	for bytes := uint(0); bytes < 8; bytes++ {
		if value < uint64(1)<<(7+7*bytes) {
			out := []byte{byte(0xff<<(8-bytes)) | byte(value>>(8*bytes))}
			for i := uint(0); i < bytes; i++ {
				out = append(out, byte(value>>(8*i)))
			}
			return out
		}
	}
	out := []byte{255}
	return binary.LittleEndian.AppendUint64(out, value)
}

func make7z(members []fixtureMember) []byte {
	var payload []byte
	for _, m := range members {
		payload = append(payload, m.data...)
	}
	h := []byte{1, 4, 6, 0, 1, 9}
	h = append(h, sevenNumber(uint64(len(payload)))...)
	h = append(h, 0, 7, 11, 1, 0, 1, 1, 0, 12)
	h = append(h, sevenNumber(uint64(len(payload)))...)
	h = append(h, 0, 8, 13)
	h = append(h, sevenNumber(uint64(len(members)))...)
	h = append(h, 9)
	for i := 0; i < len(members)-1; i++ {
		h = append(h, sevenNumber(uint64(len(members[i].data)))...)
	}
	h = append(h, 10, 1)
	for _, m := range members {
		h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(m.data))
	}
	h = append(h, 0, 0, 5)
	h = append(h, sevenNumber(uint64(len(members)))...)
	names := []byte{0}
	for _, m := range members {
		for _, r := range utf16.Encode([]rune(m.name + "\x00")) {
			names = binary.LittleEndian.AppendUint16(names, r)
		}
	}
	h = append(h, 17)
	h = append(h, sevenNumber(uint64(len(names)))...)
	h = append(h, names...)
	attrs := []byte{1, 0}
	for _, m := range members {
		mode := m.mode
		if mode == 0 {
			mode = 0x81a4
		}
		attrs = binary.LittleEndian.AppendUint32(attrs, mode<<16)
	}
	h = append(h, 21)
	h = append(h, sevenNumber(uint64(len(attrs)))...)
	h = append(h, attrs...)
	h = append(h, 0, 0)
	out := make([]byte, 32)
	copy(out, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c, 0, 4})
	binary.LittleEndian.PutUint64(out[12:], uint64(len(payload)))
	binary.LittleEndian.PutUint64(out[20:], uint64(len(h)))
	binary.LittleEndian.PutUint32(out[28:], crc32.ChecksumIEEE(h))
	binary.LittleEndian.PutUint32(out[8:], crc32.ChecksumIEEE(out[12:]))
	return append(append(out, payload...), h...)
}

func makeCompressedHeader7z(t *testing.T, members []fixtureMember) []byte {
	t.Helper()
	original := make7z(members)
	start := 32 + int(binary.LittleEndian.Uint64(original[12:]))
	header := original[start:]
	var compressed bytes.Buffer
	writer, err := lzma.NewWriter2(&compressed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Write(header); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := []byte{0x17, 6}
	encoded = append(encoded, sevenNumber(uint64(start-32))...)
	encoded = append(encoded, 1, 9)
	encoded = append(encoded, sevenNumber(uint64(compressed.Len()))...)
	encoded = append(encoded, 0, 7, 11, 1, 0, 1, 0x21, 0x21, 1, 22, 12)
	encoded = append(encoded, sevenNumber(uint64(len(header)))...)
	encoded = append(encoded, 10, 1)
	encoded = binary.LittleEndian.AppendUint32(encoded, crc32.ChecksumIEEE(header))
	encoded = append(encoded, 0, 0)
	out := append([]byte(nil), original[:start]...)
	out = append(out, compressed.Bytes()...)
	binary.LittleEndian.PutUint64(out[12:], uint64(len(out)-32))
	binary.LittleEndian.PutUint64(out[20:], uint64(len(encoded)))
	binary.LittleEndian.PutUint32(out[28:], crc32.ChecksumIEEE(encoded))
	binary.LittleEndian.PutUint32(out[8:], crc32.ChecksumIEEE(out[12:32]))
	return append(out, encoded...)
}
