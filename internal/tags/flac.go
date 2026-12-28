package tags

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

const (
	blockStreamInfo = 0
	blockPadding    = 1
	blockComment    = 4

	maxBlock       = 1<<24 - 1 // a block length is 24 bits
	defaultPadding = 4096
)

type block struct {
	kind byte
	body []byte
}

// head is everything in a FLAC file ahead of the audio.
type head struct {
	prefix []byte // an ID3v2 tag some taggers put in front, kept as it is
	blocks []block
	audio  int64 // offset of the first audio byte
}

func readHead(r io.ReadSeeker) (head, error) {
	var h head

	magic := make([]byte, 4)
	if _, err := io.ReadFull(r, magic); err != nil {
		return h, err
	}
	if string(magic[:3]) == "ID3" {
		rest := make([]byte, 6)
		if _, err := io.ReadFull(r, rest); err != nil {
			return h, err
		}
		size := int(rest[2]&0x7f)<<21 | int(rest[3]&0x7f)<<14 | int(rest[4]&0x7f)<<7 | int(rest[5]&0x7f)
		if rest[1]&0x10 != 0 {
			size += 10 // footer
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(r, body); err != nil {
			return h, err
		}
		h.prefix = slices.Concat(magic, rest, body)
		if _, err := io.ReadFull(r, magic); err != nil {
			return h, err
		}
	}
	if string(magic) != "fLaC" {
		return h, errors.New("not a FLAC file")
	}

	hdr := make([]byte, 4)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			return h, fmt.Errorf("truncated metadata: %w", err)
		}
		body := make([]byte, int(hdr[1])<<16|int(hdr[2])<<8|int(hdr[3]))
		if _, err := io.ReadFull(r, body); err != nil {
			return h, fmt.Errorf("truncated metadata: %w", err)
		}
		h.blocks = append(h.blocks, block{kind: hdr[0] & 0x7f, body: body})
		if hdr[0]&0x80 != 0 {
			break
		}
	}

	var err error
	h.audio, err = r.Seek(0, io.SeekCurrent)
	return h, err
}

func (h head) comments() (Comments, error) {
	for _, b := range h.blocks {
		if b.kind == blockComment {
			return parse(b.body)
		}
	}
	return Comments{Vendor: "flacsync"}, nil
}

// ReadFLAC returns the comments of a FLAC file.
func ReadFLAC(path string) (Comments, error) {
	f, err := os.Open(path)
	if err != nil {
		return Comments{}, err
	}
	defer f.Close()

	h, err := readHead(f)
	if err != nil {
		return Comments{}, fmt.Errorf("%s: %w", path, err)
	}
	return h.comments()
}

// EditFLAC changes the comments of a FLAC file. Every other block and the
// audio are carried over byte for byte. The new file is written beside the old
// one, read back and checked, and only then renamed over it, so a failure at
// any point leaves the original as it was.
func EditFLAC(path string, edit func(*Comments)) error {
	before, err := os.Stat(path)
	if err != nil {
		return err
	}

	tmp := path + ".tmp"
	defer os.Remove(tmp) // gone already once renamed

	if err := writeEdited(path, tmp, before.Mode().Perm(), edit); err != nil {
		return fmt.Errorf("rewrite tags of %s: %w", path, err)
	}

	now, err := os.Stat(path)
	if err != nil {
		return err
	}
	if now.Size() != before.Size() || !now.ModTime().Equal(before.ModTime()) {
		return fmt.Errorf("%s changed while its tags were being rewritten", path)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace %s (is it open in a player?): %w", path, err)
	}
	return nil
}

func writeEdited(path, tmp string, perm os.FileMode, edit func(*Comments)) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()

	h, err := readHead(src)
	if err != nil {
		return err
	}
	if len(h.blocks) == 0 || h.blocks[0].kind != blockStreamInfo {
		return errors.New("no stream info block")
	}
	c, err := h.comments()
	if err != nil {
		return err
	}
	edit(&c)

	var blocks []block
	placed := false
	for _, b := range h.blocks {
		switch b.kind {
		case blockPadding:
		case blockComment:
			if !placed {
				blocks = append(blocks, block{blockComment, c.encode()})
				placed = true
			}
		default:
			blocks = append(blocks, b)
		}
	}
	if !placed {
		blocks = slices.Insert(blocks, 1, block{blockComment, c.encode()})
	}

	// Take the difference out of the padding so the file keeps its size.
	padding := h.audio - int64(len(h.prefix)) - 4
	for _, b := range blocks {
		if len(b.body) > maxBlock {
			return errors.New("tags are too large for a FLAC metadata block")
		}
		padding -= int64(4 + len(b.body))
	}
	padding -= 4
	if padding < 0 || padding > maxBlock {
		padding = defaultPadding
	}
	blocks = append(blocks, block{blockPadding, make([]byte, padding)})

	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	defer out.Close()

	meta := slices.Concat(h.prefix, []byte("fLaC"))
	for i, b := range blocks {
		kind := b.kind
		if i == len(blocks)-1 {
			kind |= 0x80
		}
		n := len(b.body)
		meta = append(meta, kind, byte(n>>16), byte(n>>8), byte(n))
		meta = append(meta, b.body...)
	}
	if _, err := out.Write(meta); err != nil {
		return err
	}
	audio := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, audio), src); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}

	// Read it back before it is allowed to replace anything.
	check, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer check.Close()
	written, err := readHead(check)
	if err != nil {
		return fmt.Errorf("check: %w", err)
	}
	got, err := written.comments()
	if err != nil {
		return fmt.Errorf("check: %w", err)
	}
	copied := sha256.New()
	if _, err := io.Copy(copied, check); err != nil {
		return fmt.Errorf("check: %w", err)
	}
	if !slices.Equal(got.List, c.List) || !bytes.Equal(copied.Sum(nil), audio.Sum(nil)) {
		return errors.New("check: the rewritten file does not match")
	}
	return nil
}
