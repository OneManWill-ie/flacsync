package tags_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flacsync/internal/tags"
	"flacsync/internal/tags/tagstest"
)

func TestEditFLACChangesOnlyTheComments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.flac")
	if err := tagstest.FLAC(path, "TITLE=A", "rating=3", "RATING=4", "ARTIST=B"); err != nil {
		t.Fatal(err)
	}
	size := func() int64 {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	before := size()

	edit := func(f func(*tags.Comments)) []string {
		t.Helper()
		if err := tags.EditFLAC(path, f); err != nil {
			t.Fatal(err)
		}
		c, err := tags.ReadFLAC(path)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasSuffix(raw, []byte(tagstest.Audio)) {
			t.Fatal("audio did not survive")
		}
		return c.List
	}

	got := edit(func(c *tags.Comments) { c.Set("RATING", []string{"5"}) })
	if want := []string{"TITLE=A", "rating=5", "ARTIST=B"}; !slices.Equal(got, want) {
		t.Fatalf("after set = %q, want %q", got, want)
	}
	got = edit(func(c *tags.Comments) { c.Set("RATING", nil) })
	if want := []string{"TITLE=A", "ARTIST=B"}; !slices.Equal(got, want) {
		t.Fatalf("after remove = %q, want %q", got, want)
	}
	if size() != before {
		t.Errorf("size %d -> %d, padding should have absorbed it", before, size())
	}

	// Larger than the padding.
	words := strings.Repeat("la la\n", 2000)
	got = edit(func(c *tags.Comments) { c.Set("LYRICS", []string{words}) })
	if got[len(got)-1] != "LYRICS="+words {
		t.Fatal("long lyrics were not stored")
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Error("temporary file left behind")
	}
}

func TestReadOpusAcrossPages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.opus")
	art := "METADATA_BLOCK_PICTURE=" + strings.Repeat("A", 200_000)
	if err := tagstest.Opus(path, 77, art, "RATING=2"); err != nil {
		t.Fatal(err)
	}
	c, serial, err := tags.ReadOpus(path)
	if err != nil {
		t.Fatal(err)
	}
	if serial != 77 || !slices.Equal(c.Get("rating"), []string{"2"}) {
		t.Fatalf("serial %d, rating %q", serial, c.Get("rating"))
	}
}
