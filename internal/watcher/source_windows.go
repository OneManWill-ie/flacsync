//go:build windows

package watcher

// fsnotify watches each folder on Windows through its own open handle, and
// Windows refuses to rename or move a folder while anything beneath it is open:
// every artist folder stayed locked for as long as the engine ran. One handle
// per root, asking for the whole tree, locks nothing inside it.

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"
)

const (
	bufferSize = 64 * 1024 // the largest a network share accepts
	notifyMask = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
)

type treeSource struct {
	ev   chan fsnotify.Event
	errs chan error

	mu     sync.Mutex
	closed bool
	stop   windows.Handle // manual-reset event, set once on close
	quit   chan struct{}
	wg     sync.WaitGroup
}

// tree is one watched root and the read pending on it.
type tree struct {
	dir  string
	h    windows.Handle
	ov   windows.Overlapped
	done windows.Handle
	buf  []byte
}

func newSource(*log.Logger) (source, error) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("create stop event: %w", err)
	}
	return &treeSource{
		ev:   make(chan fsnotify.Event, 4096),
		errs: make(chan error, 16),
		stop: stop,
		quit: make(chan struct{}),
	}, nil
}

func (s *treeSource) events() <-chan fsnotify.Event { return s.ev }
func (s *treeSource) errors() <-chan error          { return s.errs }

// watchNewDir has nothing to do: a root's handle already covers new folders.
func (s *treeSource) watchNewDir(string) error { return nil }

func (s *treeSource) watchTree(dir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}

	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	done, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(h)
		return fmt.Errorf("create event: %w", err)
	}

	t := &tree{dir: dir, h: h, done: done, buf: make([]byte, bufferSize)}
	// Issue the first read before returning, so nothing that happens from
	// here on is missed.
	if err := t.read(); err != nil {
		windows.CloseHandle(h)
		windows.CloseHandle(done)
		return err
	}

	s.wg.Add(1)
	go s.serve(t)
	return nil
}

func (t *tree) read() error {
	if err := windows.ResetEvent(t.done); err != nil {
		return err
	}
	t.ov = windows.Overlapped{HEvent: t.done}
	return windows.ReadDirectoryChanges(t.h, &t.buf[0], uint32(len(t.buf)), true,
		notifyMask, nil, &t.ov, 0)
}

func (s *treeSource) serve(t *tree) {
	defer s.wg.Done()
	defer windows.CloseHandle(t.done)
	defer windows.CloseHandle(t.h)

	for {
		which, err := windows.WaitForMultipleObjects([]windows.Handle{t.done, s.stop}, false, windows.INFINITE)
		if err != nil || which != windows.WAIT_OBJECT_0 {
			// Closing: cancel the read and wait for it to let go of the buffer.
			var n uint32
			_ = windows.CancelIoEx(t.h, &t.ov)
			_ = windows.GetOverlappedResult(t.h, &t.ov, &n, true)
			return
		}

		var n uint32
		err = windows.GetOverlappedResult(t.h, &t.ov, &n, false)
		if err != nil && !errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
			s.report(fmt.Errorf("watch %s stopped: %w", t.dir, err))
			return
		}

		// Copy the records out, then read again before delivering them.
		var events []fsnotify.Event
		if err == nil && n > 0 {
			events = t.parse()
		} else {
			// Too many changes for the buffer: Windows dropped them all.
			s.report(fsnotify.ErrEventOverflow)
		}
		if err := t.read(); err != nil {
			s.report(fmt.Errorf("watch %s stopped: %w", t.dir, err))
			return
		}
		for _, e := range events {
			select {
			case s.ev <- e:
			case <-s.quit:
				return
			}
		}
	}
}

func (t *tree) parse() []fsnotify.Event {
	var out []fsnotify.Event
	for off := uint32(0); ; {
		info := (*windows.FileNotifyInformation)(unsafe.Pointer(&t.buf[off]))
		name := windows.UTF16ToString(unsafe.Slice(&info.FileName, info.FileNameLength/2))

		var op fsnotify.Op
		switch info.Action {
		case windows.FILE_ACTION_ADDED, windows.FILE_ACTION_RENAMED_NEW_NAME:
			op = fsnotify.Create
		case windows.FILE_ACTION_REMOVED:
			op = fsnotify.Remove
		case windows.FILE_ACTION_RENAMED_OLD_NAME:
			op = fsnotify.Rename
		case windows.FILE_ACTION_MODIFIED:
			op = fsnotify.Write
		}
		if op != 0 {
			out = append(out, fsnotify.Event{Name: filepath.Join(t.dir, name), Op: op})
		}

		if info.NextEntryOffset == 0 {
			return out
		}
		off += info.NextEntryOffset
	}
}

func (s *treeSource) report(err error) {
	select {
	case s.errs <- err:
	case <-s.quit:
	}
}

func (s *treeSource) close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.quit)
	err := windows.SetEvent(s.stop)
	s.mu.Unlock()

	s.wg.Wait()
	windows.CloseHandle(s.stop)
	return err
}
