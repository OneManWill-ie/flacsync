// Package watcher adds the three things raw file notifications do not give
// you: whole-tree watches, debouncing, and knowing which library root an event
// belongs to.
package watcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"flacsync/internal/config"
	"flacsync/internal/paths"
)

// Root identifies which of the four configured folders an event came from.
type Root int

const (
	RootUnknown Root = iota
	RootLossless
	RootLossy
	RootPlaylists
	RootMobilePlaylists
)

func (r Root) String() string {
	switch r {
	case RootLossless:
		return "lossless"
	case RootLossy:
		return "lossy"
	case RootPlaylists:
		return "playlists"
	case RootMobilePlaylists:
		return "mobile-playlists"
	default:
		return "unknown"
	}
}

// Event is a debounced change to a single file.
type Event struct {
	Path string
	Root Root
	Op   fsnotify.Op // union of every op seen during the debounce window
}

func (e Event) String() string {
	return fmt.Sprintf("%s %s (%s)", e.Root, e.Path, e.Op)
}

type pending struct {
	timer *time.Timer
	op    fsnotify.Op
	root  Root
}

// Watcher fans filesystem events from all four roots into a single channel.
type Watcher struct {
	cfg      config.Config
	src      source
	logger   *log.Logger
	debounce time.Duration

	events   chan Event
	overflow chan struct{}
	done     chan struct{}

	mu     sync.Mutex
	timers map[string]*pending
	lost   *time.Timer // pending Overflow signal
	closed bool
}

// source delivers raw notifications for whole directory trees. How it does so
// differs by platform; see source_windows.go and source_other.go.
type source interface {
	watchTree(dir string) error   // a configured root
	watchNewDir(dir string) error // a folder that appeared inside one
	events() <-chan fsnotify.Event
	errors() <-chan error
	close() error
}

// New creates the underlying watcher. Call Run to start delivering.
func New(cfg config.Config, logger *log.Logger) (*Watcher, error) {
	src, err := newSource(logger)
	if err != nil {
		return nil, fmt.Errorf("create watcher: %w", err)
	}
	return &Watcher{
		cfg:      cfg,
		src:      src,
		logger:   logger,
		debounce: cfg.Debounce(),
		events:   make(chan Event, 256),
		overflow: make(chan struct{}, 1),
		done:     make(chan struct{}),
		timers:   make(map[string]*pending),
	}, nil
}

// Events is the debounced output stream. It is never closed; consumers should
// select on it together with their own context.
func (w *Watcher) Events() <-chan Event { return w.events }

// Overflow fires when notifications were lost, so only a full diff can tell
// what changed.
func (w *Watcher) Overflow() <-chan struct{} { return w.overflow }

// Run watches all four roots until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	for _, root := range w.cfg.Dirs() {
		if err := w.src.watchTree(root); err != nil {
			w.logger.Printf("watch %s: %v", root, err)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case ev, ok := <-w.src.events():
			if !ok {
				return nil
			}
			w.handle(ev)

		case err, ok := <-w.src.errors():
			if !ok {
				return nil
			}
			w.logger.Printf("watcher: %v", err)
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				w.overflowed()
			}
		}
	}
}

// Close stops every pending timer and releases the fsnotify handles.
func (w *Watcher) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	for _, p := range w.timers {
		p.timer.Stop()
	}
	w.timers = make(map[string]*pending)
	if w.lost != nil {
		w.lost.Stop()
	}
	w.mu.Unlock()

	close(w.done)
	return w.src.close()
}

// handle applies the ignore rules, keeps the watch set up to date as folders
// appear, and hands everything else to the debouncer.
func (w *Watcher) handle(ev fsnotify.Event) {
	name := filepath.Clean(ev.Name)

	root := w.rootOf(name)
	if root == RootUnknown || w.ignored(root, name) {
		return
	}

	if info, err := os.Stat(name); err == nil && info.IsDir() {
		// A whole album can land at once. Watch the new folder, then replay
		// whatever is already inside it, because those files may never be
		// reported on their own. Any other change to a folder says nothing:
		// its files report themselves.
		if ev.Has(fsnotify.Create) {
			if err := w.src.watchNewDir(name); err != nil {
				w.logger.Printf("watch %s: %v", name, err)
			}
			w.replay(name, root)
		}
		return
	}

	w.schedule(name, root, ev.Op)
}

// ignored reports whether a path is scratch output or sits in a folder the
// engine never looks at. Syncthing writes each incoming file to a scratch name
// and renames it into place, and keeps old versions under .stversions; reacting
// to either would mean transcoding a half-transferred or retired file.
func (w *Watcher) ignored(root Root, p string) bool {
	if paths.IsTemp(filepath.Base(p)) {
		return true
	}
	rel, err := paths.Rel(w.dirOf(root), p)
	if err != nil {
		return true
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if paths.SkipDir(part) {
			return true
		}
	}
	return false
}

func (w *Watcher) dirOf(root Root) string {
	switch root {
	case RootLossless:
		return w.cfg.LosslessDir
	case RootLossy:
		return w.cfg.LossyDir
	case RootPlaylists:
		return w.cfg.PlaylistsDir
	case RootMobilePlaylists:
		return w.cfg.MobilePlaylistsDir
	}
	return ""
}

// overflowed arranges one Overflow signal once the burst that caused it has
// been quiet for the debounce period.
func (w *Watcher) overflowed() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return
	}
	if w.lost != nil {
		w.lost.Reset(w.debounce)
		return
	}
	w.lost = time.AfterFunc(w.debounce, func() {
		select {
		case w.overflow <- struct{}{}:
		default:
		}
	})
}

// schedule starts or extends the quiet period for a path. Editors and
// Syncthing both emit a burst of WRITE events per file; only the last one
// matters.
func (w *Watcher) schedule(path string, root Root, op fsnotify.Op) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return
	}
	if p, ok := w.timers[path]; ok {
		p.op |= op
		p.timer.Reset(w.debounce)
		return
	}

	p := &pending{op: op, root: root}
	p.timer = time.AfterFunc(w.debounce, func() { w.fire(path) })
	w.timers[path] = p
}

func (w *Watcher) fire(path string) {
	w.mu.Lock()
	p, ok := w.timers[path]
	if !ok || w.closed {
		w.mu.Unlock()
		return
	}
	delete(w.timers, path)
	w.mu.Unlock()

	select {
	case w.events <- Event{Path: path, Root: p.root, Op: p.op}:
	case <-w.done:
	}
}

// replay schedules events for files that already exist inside a newly created
// directory.
func (w *Watcher) replay(dir string, root Root) {
	_ = paths.WalkFiles(dir, func(p string, d fs.DirEntry) error {
		w.schedule(p, root, fsnotify.Create)
		return nil
	})
}

// rootOf attributes a path to the deepest configured root that contains it,
// so nesting one library inside another still resolves correctly.
func (w *Watcher) rootOf(p string) Root {
	candidates := []struct {
		dir  string
		root Root
	}{
		{w.cfg.LosslessDir, RootLossless},
		{w.cfg.LossyDir, RootLossy},
		{w.cfg.PlaylistsDir, RootPlaylists},
		{w.cfg.MobilePlaylistsDir, RootMobilePlaylists},
	}

	best := RootUnknown
	bestLen := -1
	for _, c := range candidates {
		if c.dir == "" || !paths.Under(c.dir, p) {
			continue
		}
		if len(c.dir) > bestLen {
			best, bestLen = c.root, len(c.dir)
		}
	}
	return best
}
