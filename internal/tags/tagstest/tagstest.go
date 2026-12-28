// Package tagstest writes the smallest FLAC and Opus files the tag code can
// read, so tests need no encoder.
package tagstest

import (
	"encoding/binary"
	"os"
	"path/filepath"
)

// Audio stands in for the audio frames of a FLAC file.
const Audio = "\xff\xf8 not really audio, but it must survive unchanged"

func comments(list []string) []byte {
	var b []byte
	add := func(s string) {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
		b = append(b, s...)
	}
	add("test")
	b = binary.LittleEndian.AppendUint32(b, uint32(len(list)))
	for _, s := range list {
		add(s)
	}
	return b
}

func save(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// FLAC writes a FLAC file with the given "NAME=value" comments.
func FLAC(path string, list ...string) error {
	out := []byte("fLaC")
	block := func(kind byte, body []byte) {
		n := len(body)
		out = append(out, kind, byte(n>>16), byte(n>>8), byte(n))
		out = append(out, body...)
	}
	block(0, make([]byte, 34))
	block(4, comments(list))
	block(0x81, make([]byte, 512))
	return save(path, append(out, Audio...))
}

// Opus writes an Opus file with the given stream serial and comments.
func Opus(path string, serial uint32, list ...string) error {
	var out []byte
	sequence := uint32(0)
	packet := func(data []byte) {
		lacing := make([]byte, len(data)/255+1)
		for i := range lacing {
			lacing[i] = 255
		}
		lacing[len(lacing)-1] = byte(len(data) % 255)

		for len(lacing) > 0 {
			n := min(len(lacing), 255)
			size := 0
			for _, l := range lacing[:n] {
				size += int(l)
			}
			page := append([]byte("OggS"), 0, 0)
			page = binary.LittleEndian.AppendUint64(page, 0)
			page = binary.LittleEndian.AppendUint32(page, serial)
			page = binary.LittleEndian.AppendUint32(page, sequence)
			page = binary.LittleEndian.AppendUint32(page, 0) // checksum, unchecked
			page = append(page, byte(n))
			page = append(page, lacing[:n]...)
			out = append(out, page...)
			out = append(out, data[:size]...)
			data, lacing = data[size:], lacing[n:]
			sequence++
		}
	}
	packet(append([]byte("OpusHead"), make([]byte, 11)...))
	packet(append([]byte("OpusTags"), comments(list)...))
	return save(path, out)
}
