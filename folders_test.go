package main

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"

	"flacsync/internal/config"
	"flacsync/internal/job"
	"flacsync/internal/state"
	"flacsync/internal/watcher"
)

func mustWrite(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A renamed or moved folder arrives as one event naming the folder.
func TestJobsForFolderThatLeft(t *testing.T) {
	base := t.TempDir()
	cfg := config.Config{LosslessDir: filepath.Join(base, "lossless"), LossyDir: filepath.Join(base, "lossy")}
	a := &App{st: state.New(), logger: log.New(io.Discard, "", 0)}

	old := filepath.Join(cfg.LossyDir, "Artist", "Vol. 1", "song.opus")
	mustWrite(t, old)
	mustWrite(t, filepath.Join(cfg.LosslessDir, "Artist", "Renamed", "song.flac"))

	jobs := a.jobsFor(context.Background(), cfg, watcher.Event{
		Root: watcher.RootLossless, Path: filepath.Join(cfg.LosslessDir, "Artist", "Vol. 1"),
	})
	if len(jobs) != 1 || jobs[0].Kind != job.Delete || jobs[0].Dst != old {
		t.Fatalf("source folder gone: jobs = %v, want the old mirror file deleted", jobs)
	}

	// The mirror folder leaving while its sources stay means re-encode.
	jobs = a.jobsFor(context.Background(), cfg, watcher.Event{
		Root: watcher.RootLossy, Path: filepath.Join(cfg.LossyDir, "Artist", "Renamed"),
	})
	if len(jobs) != 1 || jobs[0].Kind != job.Convert {
		t.Fatalf("mirror folder gone: jobs = %v, want one conversion", jobs)
	}
}

// A library whose drive has gone away must not empty the mirror.
func TestJobsForMissingLibraryRootDeletesNothing(t *testing.T) {
	base := t.TempDir()
	cfg := config.Config{LosslessDir: filepath.Join(base, "unplugged"), LossyDir: filepath.Join(base, "lossy")}
	a := &App{st: state.New(), logger: log.New(io.Discard, "", 0)}
	mustWrite(t, filepath.Join(cfg.LossyDir, "Artist", "song.opus"))

	for _, path := range []string{cfg.LosslessDir, filepath.Join(cfg.LosslessDir, "Artist")} {
		jobs := a.jobsFor(context.Background(), cfg, watcher.Event{Root: watcher.RootLossless, Path: path})
		if len(jobs) != 0 {
			t.Fatalf("%s: jobs = %v, want none", path, jobs)
		}
	}
}
