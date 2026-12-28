// Package tags reads the Vorbis comments of FLAC and Opus files, and rewrites
// those of a FLAC file without touching anything else in it.
package tags

import (
	"encoding/binary"
	"errors"
	"strings"
)

// Comments is one Vorbis comment list.
type Comments struct {
	Vendor string
	List   []string // "NAME=value", in file order
}

// Get returns every value of name, ignoring the case of the name.
func (c Comments) Get(name string) []string {
	var out []string
	for _, entry := range c.List {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, name) {
			out = append(out, v)
		}
	}
	return out
}

// Set replaces the values of name; none removes it. The position and the
// spelling the file already uses are kept.
func (c *Comments) Set(name string, values []string) {
	out := make([]string, 0, len(c.List)+len(values))
	placed := false
	for _, entry := range c.List {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || !strings.EqualFold(k, name) {
			out = append(out, entry)
			continue
		}
		if !placed {
			for _, v := range values {
				out = append(out, k+"="+v)
			}
			placed = true
		}
	}
	if !placed {
		for _, v := range values {
			out = append(out, name+"="+v)
		}
	}
	c.List = out
}

var errMalformed = errors.New("malformed comment block")

// parse reads a comment structure, ignoring whatever follows it.
func parse(b []byte) (Comments, error) {
	next := func() (string, bool) {
		if len(b) < 4 {
			return "", false
		}
		n := binary.LittleEndian.Uint32(b)
		if uint64(n) > uint64(len(b)-4) {
			return "", false
		}
		s := string(b[4 : 4+n])
		b = b[4+n:]
		return s, true
	}

	var c Comments
	var ok bool
	if c.Vendor, ok = next(); !ok || len(b) < 4 {
		return Comments{}, errMalformed
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	for i := uint32(0); i < count; i++ {
		entry, ok := next()
		if !ok {
			return Comments{}, errMalformed
		}
		c.List = append(c.List, entry)
	}
	return c, nil
}

func (c Comments) encode() []byte {
	var out []byte
	add := func(s string) {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(s)))
		out = append(out, s...)
	}
	add(c.Vendor)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(c.List)))
	for _, entry := range c.List {
		add(entry)
	}
	return out
}
