package tags

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// maxHeader bounds the header packets; embedded artwork makes them large.
const maxHeader = 64 << 20

// ReadOpus returns the comments of an Ogg Opus file, and the serial number of
// its stream. The encoder picks a new serial for every file it writes and
// taggers keep it, so it says which conversion an edited file started from.
func ReadOpus(path string) (Comments, uint32, error) {
	f, err := os.Open(path)
	if err != nil {
		return Comments{}, 0, err
	}
	defer f.Close()

	c, serial, err := readOpus(bufio.NewReader(f))
	if err != nil {
		return Comments{}, 0, fmt.Errorf("%s: %w", path, err)
	}
	return c, serial, nil
}

func readOpus(r io.Reader) (Comments, uint32, error) {
	var (
		serial  uint32
		packets [][]byte
		packet  []byte
		total   int
	)

	hdr := make([]byte, 27)
	for first := true; len(packets) < 2; first = false {
		if _, err := io.ReadFull(r, hdr); err != nil {
			return Comments{}, 0, fmt.Errorf("truncated Ogg stream: %w", err)
		}
		if string(hdr[:4]) != "OggS" {
			return Comments{}, 0, errors.New("not an Ogg file")
		}
		lacing := make([]byte, hdr[26])
		if _, err := io.ReadFull(r, lacing); err != nil {
			return Comments{}, 0, err
		}
		page := binary.LittleEndian.Uint32(hdr[14:])
		if first {
			serial = page
		}
		for _, n := range lacing {
			segment := make([]byte, n)
			if _, err := io.ReadFull(r, segment); err != nil {
				return Comments{}, 0, err
			}
			if page != serial {
				continue
			}
			if total += int(n); total > maxHeader {
				return Comments{}, 0, errors.New("header too large")
			}
			packet = append(packet, segment...)
			if n < 255 {
				packets = append(packets, packet)
				packet = nil
			}
		}
	}

	if !bytes.HasPrefix(packets[0], []byte("OpusHead")) || !bytes.HasPrefix(packets[1], []byte("OpusTags")) {
		return Comments{}, 0, errors.New("not an Opus stream")
	}
	c, err := parse(packets[1][len("OpusTags"):])
	return c, serial, err
}
