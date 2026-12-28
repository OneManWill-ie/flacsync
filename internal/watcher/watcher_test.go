package watcher

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"flacsync/internal/config"
)

func TestFoldersStayRenamableAndEventsArrive(t *testing.T) {
	base := t.TempDir()
	cfg := config.Config{
		LosslessDir:        filepath.Join(base, "lossless"),
		LossyDir:           filepath.Join(base, "lossy"),
		PlaylistsDir:       filepath.Join(base, "playlists"),
		MobilePlaylistsDir: filepath.Join(base, "mobile"),
		DebounceMS:         100,
	}
	for _, d := range cfg.Dirs() {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	artist := filepath.Join(cfg.LosslessDir, "Artist")
	if err := os.MkdirAll(filepath.Join(artist, "Album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(artist, "Album", "song.flac"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	w, err := New(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = w.Run(ctx) }()
	defer func() { cancel(); <-stopped; w.Close() }()
	time.Sleep(300 * time.Millisecond) // let the watches register

	renamed := filepath.Join(cfg.LosslessDir, "Renamed")
	if err := os.Rename(artist, renamed); err != nil {
		t.Fatalf("a folder with a subfolder could not be renamed while watched: %v", err)
	}
	// Scratch and versioned files must stay out of the pipeline.
	for _, p := range []string{
		filepath.Join(renamed, ".stversions", "old.flac"),
		filepath.Join(renamed, "half.flac.tmp"),
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	want := map[string]bool{artist: true, filepath.Join(renamed, "Album", "song.flac"): true}
	deadline := time.After(5 * time.Second)
	quiet := time.After(1500 * time.Millisecond)
	for done := false; !done; {
		select {
		case ev := <-w.Events():
			if b := filepath.Base(ev.Path); b == "old.flac" || b == "half.flac.tmp" {
				t.Errorf("ignored file produced an event: %s", ev)
			}
			delete(want, ev.Path)
		case <-quiet:
			quiet = nil
			done = len(want) == 0
		case <-deadline:
			t.Fatalf("no event for %v", want)
		}
		if quiet == nil && len(want) == 0 {
			done = true
		}
	}
}
