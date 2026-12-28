package state

import (
	"sort"
	"time"
)

// Warning sources. WarnLibrary covers files sitting in the library that the
// engine will not process (a lossy file with a lossless extension); a full
// scan replaces those, so a file the user moved or fixed stops showing.
// WarnJob covers failed conversions and translations and stays until the
// path converts or the process restarts.
const (
	WarnLibrary = "library"
	WarnJob     = "job"
)

// Warning is one problem worth surfacing in the tray.
type Warning struct {
	Source  string
	Path    string
	Message string
	When    time.Time
}

// Warn records a warning. A warning with the same source, path and message
// replaces the previous one, so repeated scans refresh the timestamp instead
// of piling up duplicates.
func (s *State) Warn(source, path, message string) {
	key := source + "\x00" + path + "\x00" + message

	s.mu.Lock()
	s.warnings[key] = Warning{Source: source, Path: path, Message: message, When: time.Now()}
	n := len(s.warnings)
	s.mu.Unlock()

	s.publishWarnings(n)
}

// ClearSource drops every warning from one source. A full scan calls it for
// WarnLibrary before recording what it found this time.
func (s *State) ClearSource(source string) {
	s.mu.Lock()
	for key, w := range s.warnings {
		if w.Source == source {
			delete(s.warnings, key)
		}
	}
	n := len(s.warnings)
	s.mu.Unlock()

	s.publishWarnings(n)
}

// ClearPath drops every warning about path, whatever its source. Workers
// call it when a file finally converts so a fixed problem stops showing.
func (s *State) ClearPath(path string) {
	s.mu.Lock()
	for key, w := range s.warnings {
		if w.Path == path {
			delete(s.warnings, key)
		}
	}
	n := len(s.warnings)
	s.mu.Unlock()

	s.publishWarnings(n)
}

// Warnings returns a snapshot, newest first.
func (s *State) Warnings() []Warning {
	s.mu.Lock()
	out := make([]Warning, 0, len(s.warnings))
	for _, w := range s.warnings {
		out = append(out, w)
	}
	s.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].When.Equal(out[j].When) {
			return out[i].Path < out[j].Path
		}
		return out[i].When.After(out[j].When)
	})
	return out
}

// WarningUpdates yields the warning count whenever it changes. Like Updates
// the channel holds one slot and always keeps the newest value.
func (s *State) WarningUpdates() <-chan int { return s.warnUpdates }

func (s *State) publishWarnings(n int) {
	select {
	case s.warnUpdates <- n:
		return
	default:
	}
	select {
	case <-s.warnUpdates:
	default:
	}
	select {
	case s.warnUpdates <- n:
	default:
	}
}
