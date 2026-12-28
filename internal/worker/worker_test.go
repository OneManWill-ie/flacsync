package worker

import (
	"context"
	"io"
	"log"
	"testing"
	"time"

	"flacsync/internal/config"
	"flacsync/internal/job"
	"flacsync/internal/playlist"
	"flacsync/internal/state"
	"flacsync/internal/transcode"
)

func TestRunRecordsFailureWarning(t *testing.T) {
	st := state.New()
	pool := New(config.Config{Workers: 1}, transcode.Opusenc, st, playlist.NewHashStore(), nil, log.New(io.Discard, "", 0))

	ctx, cancel := context.WithCancel(context.Background())
	pool.Start(ctx)
	pool.Submit(ctx, job.Job{Kind: job.Kind(999), Src: `C:\music\song.flac`})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(st.Warnings()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	pool.Wait()

	warnings := st.Warnings()
	if len(warnings) != 1 {
		t.Fatalf("warnings = %+v, want exactly one", warnings)
	}
	got := warnings[0]
	if got.Source != state.WarnJob || got.Path != `C:\music\song.flac` || got.Message != "unknown job kind" {
		t.Fatalf("unexpected warning: %+v", got)
	}
}
