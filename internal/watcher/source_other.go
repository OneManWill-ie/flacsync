//go:build !windows

package watcher

import (
	"io/fs"
	"log"
	"path/filepath"

	"github.com/fsnotify/fsnotify"

	"flacsync/internal/paths"
)

// dirSource watches every folder of a tree individually through fsnotify.
type dirSource struct {
	fsw    *fsnotify.Watcher
	logger *log.Logger
}

func newSource(logger *log.Logger) (source, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &dirSource{fsw: fsw, logger: logger}, nil
}

func (s *dirSource) events() <-chan fsnotify.Event { return s.fsw.Events }
func (s *dirSource) errors() <-chan error          { return s.fsw.Errors }
func (s *dirSource) close() error                  { return s.fsw.Close() }

func (s *dirSource) watchNewDir(dir string) error { return s.watchTree(dir) }

// watchTree registers dir and every subdirectory under it.
func (s *dirSource) watchTree(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if p != filepath.Clean(dir) && paths.SkipDir(d.Name()) {
			return filepath.SkipDir
		}
		if err := s.fsw.Add(p); err != nil {
			s.logger.Printf("watch %s: %v", p, err)
		}
		return nil
	})
}
