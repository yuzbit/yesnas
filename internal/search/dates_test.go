package search

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
	"time"
)

// camera makes the notes a camera writes, with these texts by tag
func camera(order binary.AppendByteOrder, sign string, texts map[uint16]string) []byte {
	b := order.AppendUint32([]byte(sign), 8)
	entry := func(tag, kind uint16, n, v uint32) {
		b = order.AppendUint32(order.AppendUint32(order.AppendUint16(order.AppendUint16(b, tag), kind), n), v)
	}
	b = order.AppendUint16(b, 1)
	entry(0x8769, 4, 1, 26)
	b = order.AppendUint32(b, 0)
	b = order.AppendUint16(b, uint16(len(texts)))
	at, tail := uint32(26+2+12*len(texts)+4), []byte{}
	for _, tag := range []uint16{0x9003, 0x9004, 0x9011} {
		if v, ok := texts[tag]; ok {
			entry(tag, 2, uint32(len(v)+1), at+uint32(len(tail)))
			tail = append(append(tail, v...), 0)
		}
	}
	return append(order.AppendUint32(b, 0), tail...)
}

func TestPhotoDate(t *testing.T) {
	zoned := camera(binary.BigEndian, "MM\x00*", map[uint16]string{0x9003: "2024:05:06 07:08:09", 0x9011: "+08:00"})
	plain := camera(binary.LittleEndian, "II*\x00", map[uint16]string{0x9004: "2023:01:02 03:04:05"})
	empty := camera(binary.LittleEndian, "II*\x00", map[uint16]string{0x9003: "0000:00:00 00:00:00"})
	in := func(before int, notes []byte) []byte {
		return slices.Concat(bytes.Repeat([]byte{0xff}, before), []byte("Exif\x00\x00"), notes, make([]byte, 100))
	}
	local := time.Date(2023, 1, 2, 3, 4, 5, 0, time.Local).UnixMilli()
	east := time.Date(2024, 5, 5, 23, 8, 9, 0, time.UTC).UnixMilli()
	for _, x := range []struct {
		name, ext string
		file      []byte
		want      int64
	}{
		{"jpeg", ".jpg", in(20, zoned), east},
		{"without a zone", ".jpg", in(20, plain), local},
		{"heic, late in the file", ".heic", in(3<<20, zoned), east},
		{"across two pieces", ".heic", in(256<<10-3, zoned), east},
		{"heic names the notes before they come", ".heic", slices.Concat([]byte("infeExif\x00\x00\x00"), in(20, zoned)), east},
		{"png", ".png", slices.Concat([]byte("....eXIf"), plain), local},
		{"raw", ".dng", plain, local},
		{"no date", ".jpg", in(20, empty), 0},
		{"cut off", ".jpg", in(20, zoned)[:60], 0},
		{"no notes", ".jpg", make([]byte, 3000), 0},
		{"nothing", ".tif", nil, 0},
	} {
		if got := photoDate(bytes.NewReader(x.file), x.ext); got != x.want {
			t.Errorf("%s: %d, want %d", x.name, got, x.want)
		}
	}
}
