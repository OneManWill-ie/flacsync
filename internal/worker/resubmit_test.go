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

// A source retagged while it is being converted must be converted again.
func TestResubmitWhileRunningRunsAgain(t *testing.T) {
	st := state.New()
	pool := New(config.Config{Workers: 2}, transcode.Opusenc, st, playlist.NewHashStore(), nil, log.New(io.Discard, "", 0))

	runs := make(chan struct{}, 10)
	release := make(chan struct{})
	pool.do = func(context.Context, job.Job) error {
		runs <- struct{}{}
		<-release
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); pool.Wait() }()
	pool.Start(ctx)

	j := job.Job{Kind: job.Convert, Src: "song.flac", Dst: "song.opus"}
	wait := func(what string) {
		t.Helper()
		select {
		case <-runs:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s did not start", what)
		}
	}

	pool.Submit(ctx, j)
	wait("first run")
	pool.Submit(ctx, j) // twice while running is still only one rerun
	pool.Submit(ctx, j)
	select {
	case <-runs:
		t.Fatal("the same job ran on two workers at once")
	case <-time.After(100 * time.Millisecond):
	}
	release <- struct{}{}
	wait("rerun")
	release <- struct{}{}

	select {
	case <-runs:
		t.Fatal("ran a third time")
	case <-time.After(200 * time.Millisecond):
	}
	if s := st.Snapshot(); s.Remaining() != 0 || s.Done != 2 {
		t.Fatalf("counters = %+v, want nothing left and two done", s)
	}
}
