// Package worker implements the conversion pool: a fixed number of goroutines
// draining a job channel, each of which parks itself while the engine is
// paused.
package worker

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"flacsync/internal/config"
	"flacsync/internal/job"
	"flacsync/internal/media"
	"flacsync/internal/paths"
	"flacsync/internal/phonesync"
	"flacsync/internal/playlist"
	"flacsync/internal/state"
	"flacsync/internal/transcode"
)

// queueDepth is generous: a first-run scan of a large library can enqueue
// thousands of jobs before any worker finishes one.
const queueDepth = 8192

// Pool owns the worker goroutines and the job channel.
type Pool struct {
	cfg    config.Config
	state  *state.State
	hashes *playlist.HashStore
	logger *log.Logger
	phone  *phonesync.Syncer

	tool       transcode.Tool
	writeCover bool

	jobs chan job.Job
	wg   sync.WaitGroup

	// do performs one job. It is p.handle everywhere but in tests.
	do func(context.Context, job.Job) error

	mu       sync.Mutex
	inflight map[string]*flight
}

// flight is what is known about a queued or running job.
type flight struct {
	running bool
	again   bool // resubmitted after a worker had started reading its input
}

// New builds a pool sized by cfg.Workers. The encoder is resolved by the
// caller so a missing binary is reported before any job is queued, rather
// than failing once per track.
func New(cfg config.Config, tool transcode.Tool, st *state.State, hashes *playlist.HashStore, phone *phonesync.Syncer, logger *log.Logger) *Pool {
	// "auto" only writes the sidecar when the encoder cannot embed artwork,
	// so switching to opusenc silently stops littering the mirror.
	writeCover := cfg.CoverArt == "folder" ||
		(cfg.CoverArt == "auto" && !tool.EmbedsCoverArt())

	p := &Pool{
		cfg:        cfg,
		state:      st,
		hashes:     hashes,
		logger:     logger,
		phone:      phone,
		tool:       tool,
		writeCover: writeCover,
		jobs:       make(chan job.Job, queueDepth),
		inflight:   make(map[string]*flight),
	}
	p.do = p.handle
	return p
}

// Start launches the workers. They run until ctx is cancelled.
func (p *Pool) Start(ctx context.Context) {
	for i := 0; i < p.cfg.Workers; i++ {
		p.wg.Add(1)
		go p.run(ctx, i+1)
	}

	art := "embedded"
	if !p.tool.EmbedsCoverArt() {
		art = "dropped"
		if p.writeCover {
			art = "sidecar " + transcode.CoverFile
		}
	}
	p.logger.Printf("worker pool: %d goroutines, %s via %s, cover art %s",
		p.cfg.Workers, p.cfg.Bitrate, p.tool, art)
}

// Wait blocks until every worker has returned.
func (p *Pool) Wait() { p.wg.Wait() }

// Submit queues a job. A job identical to one still waiting is dropped, which
// is what keeps a burst of filesystem events from transcoding the same track
// several times over. One identical to a running job makes that job run once
// more when it finishes: the file may have changed after it was read, and the
// output would be newer than the change, so no later scan would notice.
func (p *Pool) Submit(ctx context.Context, j job.Job) {
	key := j.Key()

	p.mu.Lock()
	if f, dup := p.inflight[key]; dup {
		f.again = f.running
		p.mu.Unlock()
		return
	}
	p.inflight[key] = &flight{}
	p.mu.Unlock()

	p.state.Enqueue(1)

	select {
	case p.jobs <- j:
	case <-ctx.Done():
		p.release(key)
		p.state.Cancel(1)
	}
}

func (p *Pool) release(key string) {
	p.mu.Lock()
	delete(p.inflight, key)
	p.mu.Unlock()
}

// started marks a job as reading its input from here on.
func (p *Pool) started(key string) {
	p.mu.Lock()
	p.inflight[key].running = true
	p.mu.Unlock()
}

// finished releases a job, unless it was resubmitted while it ran, in which
// case it reports true and the caller runs it again.
func (p *Pool) finished(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	f := p.inflight[key]
	if f.again {
		f.running, f.again = false, false
		return true
	}
	delete(p.inflight, key)
	return false
}

func (p *Pool) run(ctx context.Context, id int) {
	defer p.wg.Done()

	for {
		select {
		case <-ctx.Done():
			return
		case j := <-p.jobs:
			// The rerun happens here rather than through the channel, which a
			// worker must never block on.
			for p.runOne(ctx, id, j) {
				p.state.Enqueue(1)
			}
		}
	}
}

// runOne performs one queued job and reports whether it has to run again.
func (p *Pool) runOne(ctx context.Context, id int, j job.Job) bool {
	// Park here rather than at the channel read, so the queue keeps draining
	// into the workers and the "left" count stays honest.
	if err := p.state.WaitWhilePaused(ctx); err != nil {
		p.release(j.Key())
		p.state.Cancel(1)
		return false
	}

	p.state.Begin()
	p.started(j.Key())
	err := p.do(ctx, j)
	p.state.Complete(err)

	if err != nil && !errors.Is(err, context.Canceled) {
		p.logger.Printf("worker %d: %v", id, err)
		p.state.Warn(state.WarnJob, jobPath(j), oneLine(err.Error()))
	} else if err == nil {
		// A file that finally converts is no longer a problem.
		p.state.ClearPath(jobPath(j))
	}
	return p.finished(j.Key())
}

func (p *Pool) handle(ctx context.Context, j job.Job) error {
	switch j.Kind {
	case job.Convert:
		return p.convert(ctx, j)

	case job.Delete:
		return p.remove(j)

	case job.Translate:
		return playlist.Translate(j.Src, j.Dst, p.mapping(j.Direction), p.hashes)

	case job.Sync:
		defer p.phone.Lock(j.Dst)()
		if !paths.Exists(j.Src) || !paths.Exists(j.Dst) {
			return nil // gone since it was queued; its own job handles that
		}
		return p.phone.Sync(j.Src, j.Dst)

	case job.Salvage:
		return p.salvage(j)

	case job.Picture:
		if err := p.phone.SyncPicture(j.Src, j.Dst); err != nil {
			return err
		}
		return paths.PruneEmptyDirs(filepath.Dir(j.Dst), j.Root)

	default:
		return errors.New("unknown job kind")
	}
}

// salvage takes what the phone changed out of a conflict copy, which would
// otherwise be pruned as an orphan.
func (p *Pool) salvage(j job.Job) error {
	original, ok := paths.ConflictOriginal(j.Dst)
	if !ok || !paths.Exists(j.Dst) {
		return nil
	}
	defer p.phone.Lock(original)()
	done, err := p.phone.Salvage(j.Src, j.Dst)
	if err != nil || !done {
		return err
	}
	return p.remove(j)
}

func (p *Pool) convert(ctx context.Context, j job.Job) error {
	defer p.phone.Lock(j.Dst)()

	// The mirror file is about to be replaced: save what the phone changed.
	if err := p.phone.BeforeConvert(j.Src, j.Dst); err != nil {
		return err
	}
	source := phonesync.StampOf(j.Src)

	if err := transcode.Convert(ctx, transcode.Options{
		Tool:        p.tool,
		FFmpegPath:  p.cfg.FFmpegPath,
		OpusencPath: p.cfg.OpusencPath,
		Input:       j.Src,
		Output:      j.Dst,
		Bitrate:     p.cfg.Bitrate,
	}); err != nil {
		return err
	}
	p.phone.Converted(j.Src, j.Dst, source)
	p.syncPictures(filepath.Dir(j.Src))

	if !p.writeCover {
		return nil
	}
	// Best effort: missing artwork is not a failed conversion, and the check
	// short-circuits on a stat once the album's first track is done.
	if _, err := transcode.ExtractCover(ctx, p.cfg.FFmpegPath, j.Src, filepath.Dir(j.Dst)); err != nil {
		p.logger.Printf("cover art for %s: %v", filepath.Base(j.Src), err)
	}
	return nil
}

// remove deletes a mirrored file and tidies up what it leaves behind, so a
// deleted album does not leave an empty folder tree on the phone.
func (p *Pool) remove(j job.Job) error {
	if j.Kind == job.Delete {
		defer p.phone.Lock(j.Dst)()
		p.phone.Drop(j.Dst)
	}
	if err := os.Remove(j.Dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	p.hashes.Forget(j.Dst)

	dir := filepath.Dir(j.Dst)
	if j.Root == p.cfg.LossyDir {
		p.removeOrphanPictures(dir) // first, or they keep cover.jpg alive
	}
	removeOrphanArt(dir)
	return paths.PruneEmptyDirs(dir, j.Root)
}

// syncPictures handles the artist pictures of a folder that has just gained a
// mirrored track, and of the folders above it: they can only be copied once the
// mirror folder holds music.
func (p *Pool) syncPictures(dir string) {
	for ; paths.Under(p.cfg.LosslessDir, dir); dir = filepath.Dir(dir) {
		rel, err := paths.Rel(p.cfg.LosslessDir, dir)
		if err != nil {
			return
		}
		mirror := filepath.Join(p.cfg.LossyDir, rel)

		names := make(map[string]bool) // on either side
		for _, side := range []string{dir, mirror} {
			entries, _ := os.ReadDir(side)
			for _, e := range entries {
				if !e.IsDir() && media.IsPicture(e.Name()) {
					names[e.Name()] = true
				}
			}
		}
		for name := range names {
			p.syncPicture(filepath.Join(dir, name), filepath.Join(mirror, name))
		}
		if rel == "." {
			return
		}
	}
}

// removeOrphanPictures takes the artist pictures out of dir and the mirror
// folders above it that no longer have any music, so they can be pruned.
func (p *Pool) removeOrphanPictures(dir string) {
	for ; paths.Under(p.cfg.LossyDir, dir); dir = filepath.Dir(dir) {
		rel, err := paths.Rel(p.cfg.LossyDir, dir)
		if err != nil || rel == "." {
			return
		}
		library := filepath.Join(p.cfg.LosslessDir, rel)
		if paths.HasFile(dir, media.IsOpus) || paths.HasFile(library, media.IsLossless) {
			return
		}

		var found []string
		_ = paths.WalkFiles(dir, func(path string, _ fs.DirEntry) error {
			original := path
			if o, ok := paths.ConflictOriginal(path); ok {
				original = o
			}
			if media.IsPicture(original) {
				found = append(found, path)
			}
			return nil
		})
		for _, path := range found {
			sub, err := paths.Rel(dir, path)
			if err != nil {
				continue
			}
			p.syncPicture(filepath.Join(library, sub), path)
			if parent := filepath.Dir(path); parent != dir {
				_ = paths.PruneEmptyDirs(parent, dir)
			}
		}
	}
}

// syncPicture is SyncPicture for a picture handled alongside another job: a
// failure is reported against the picture, not the job.
func (p *Pool) syncPicture(src, mirror string) {
	if err := p.phone.SyncPicture(src, mirror); err != nil {
		p.logger.Printf("picture %s: %v", src, err)
		p.state.Warn(state.WarnJob, src, oneLine(err.Error()))
	}
}

// removeOrphanArt deletes a cover image once the last track beside it is gone.
// Without this the sidecar would keep otherwise-empty album folders alive
// forever and pruning would never reach them.
func removeOrphanArt(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	var art []string
	for _, e := range entries {
		if e.IsDir() {
			return // a subdirectory still holds content
		}
		switch strings.ToLower(e.Name()) {
		case "cover.jpg", "cover.png", "folder.jpg", "folder.png":
			art = append(art, e.Name())
		default:
			if !paths.IsTemp(e.Name()) {
				return // a real file remains
			}
		}
	}

	for _, name := range art {
		os.Remove(filepath.Join(dir, name))
	}
}

// mapping turns a job direction into the concrete roots and extensions the
// playlist translator needs.
func (p *Pool) mapping(d job.Direction) playlist.Mapping {
	toMobile := playlist.Mapping{
		SrcAudioRoot: p.cfg.LosslessDir,
		DstAudioRoot: p.cfg.LossyDir,
		SrcExts:      media.Lossless,
		DstExts:      []string{media.OpusExt},
	}
	if d == job.ToDesktop {
		return toMobile.Invert()
	}
	toMobile.KeepSpelling = true
	return toMobile
}

// jobPath names the file a warning is about, whichever side of the job it is
// on.
func jobPath(j job.Job) string {
	if j.Src != "" {
		return j.Src
	}
	return j.Dst
}

// oneLine flattens an error message for a table cell and keeps it short
// enough to read.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const maxLen = 300
	if len(s) > maxLen {
		s = s[:maxLen] + "..."
	}
	return s
}
