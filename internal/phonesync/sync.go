// Package phonesync carries what was changed on the phone - a few tags in the
// Opus files, the lyrics files beside them and the artist pictures - back to the
// lossless library.
//
// Three rules bound it. Nothing in the lossless library is ever deleted. It is
// only written while the user has switched that on. And whatever is replaced is
// first saved under the backup folder.
//
// Telling a phone edit from a PC edit needs to know what both started from, so
// the package remembers, per track, the values each conversion wrote. The
// encoder gives every Opus file a new stream serial and taggers keep it, which
// says which of those conversions an incoming file was edited from: a stale
// copy from the phone is then compared with what it was, not with what the PC
// has since become.
package phonesync

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"flacsync/internal/media"
	"flacsync/internal/paths"
	"flacsync/internal/tags"
)

const (
	stateFile   = "phonesync.json"
	backupDir   = "replaced"
	generations = 4 // conversions remembered per track
)

// Stamp identifies a version of a file cheaply.
type Stamp struct {
	Size int64 `json:"size"`
	Mod  int64 `json:"mod"`
}

// StampOf returns the stamp of path, zero if it cannot be read.
func StampOf(path string) Stamp {
	info, err := os.Stat(path)
	if err != nil {
		return Stamp{}
	}
	return Stamp{Size: info.Size(), Mod: info.ModTime().UnixNano()}
}

type generation struct {
	Serial uint32              `json:"serial"`
	Tags   map[string][]string `json:"tags,omitempty"` // as the Opus file had them
}

// track is what is remembered about one mirrored file. It is copied out,
// changed and stored back; its slices and maps are replaced, never altered.
type track struct {
	Source Stamp             `json:"source"` // the source the mirror reflects
	Opus   Stamp             `json:"opus"`   // the mirror file as last examined
	Gens   []generation      `json:"gens,omitempty"`
	Files  map[string]string `json:"files,omitempty"` // lyrics extension -> agreed hash
}

func (t track) generation(serial uint32) (generation, bool) {
	for _, g := range t.Gens {
		if g.Serial == serial {
			return g, true
		}
	}
	return generation{}, false
}

func (t *track) remember(g generation) {
	gens := slices.DeleteFunc(slices.Clone(t.Gens), func(o generation) bool { return o.Serial == g.Serial })
	gens = append(gens, g)
	if len(gens) > generations {
		gens = gens[len(gens)-generations:]
	}
	t.Gens = gens
}

// Syncer is safe for concurrent use; callers hold Lock around work on a track.
// A nil *Syncer answers the scanner's questions the way the engine did before
// it existed.
type Syncer struct {
	lossless, lossy string
	names           []string // tags carried back, upper case
	dir             string   // where the state and the backups live
	logger          *log.Logger
	write           atomic.Bool // may the lossless library be changed?

	mu     sync.Mutex
	tracks map[string]track
	locks  map[string]*sync.Mutex
	dirty  bool
}

// Open loads the remembered state from dir.
func Open(lossless, lossy string, names []string, dir string, write bool, logger *log.Logger) *Syncer {
	s := &Syncer{
		lossless: lossless,
		lossy:    lossy,
		dir:      dir,
		logger:   logger,
		tracks:   make(map[string]track),
		locks:    make(map[string]*sync.Mutex),
	}
	for _, n := range names {
		if n = strings.ToUpper(strings.TrimSpace(n)); n != "" {
			s.names = append(s.names, n)
		}
	}
	s.write.Store(write)

	raw, err := os.ReadFile(filepath.Join(dir, stateFile))
	if err == nil {
		err = json.Unmarshal(raw, &s.tracks)
	}
	if err != nil && !os.IsNotExist(err) {
		// Losing it is safe: without it only additions are carried back.
		logger.Printf("phone sync: ignoring unreadable state: %v", err)
		s.tracks = make(map[string]track)
	}
	return s
}

// SetWrite switches changes to the lossless library on or off.
func (s *Syncer) SetWrite(on bool) {
	if s != nil {
		s.write.Store(on)
	}
}

// Flush saves the state if it has changed.
func (s *Syncer) Flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return
	}
	raw, err := json.Marshal(s.tracks)
	if err == nil {
		err = os.MkdirAll(s.dir, 0o755)
	}
	path := filepath.Join(s.dir, stateFile)
	if err == nil {
		err = os.WriteFile(path+".tmp", raw, 0o644)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		s.logger.Printf("phone sync: save state: %v", err)
		return
	}
	s.dirty = false
}

func (s *Syncer) key(opus string) string {
	rel, err := paths.Rel(s.lossy, opus)
	if err != nil {
		rel = opus
	}
	return filepath.ToSlash(rel)
}

// Lock serialises work on one mirrored track and returns the unlock.
func (s *Syncer) Lock(opus string) func() {
	if s == nil {
		return func() {}
	}
	s.mu.Lock()
	m, ok := s.locks[s.key(opus)]
	if !ok {
		m = new(sync.Mutex)
		s.locks[s.key(opus)] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (s *Syncer) get(opus string) (track, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tracks[s.key(opus)]
	return t, ok
}

func (s *Syncer) put(opus string, t track) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tracks[s.key(opus)] = t
	s.dirty = true
}

// Stale reports whether the source has changed since the mirror file was made
// from it. Once that is remembered it beats comparing the two dates, which a
// phone edit would win even when the PC's change never reached the mirror.
func (s *Syncer) Stale(src, opus string, srcMod, opusMod time.Time) bool {
	if s != nil {
		if t, ok := s.get(opus); ok && t.Source != (Stamp{}) {
			return StampOf(src) != t.Source
		}
	}
	return srcMod.After(opusMod)
}

// UpToDate reports whether the source is still what the mirror file reflects,
// so an event for it - our own tag write, say - is no reason to encode again.
func (s *Syncer) UpToDate(src, opus string) bool {
	if s == nil {
		return false
	}
	t, ok := s.get(opus)
	return ok && t.Source != (Stamp{}) && t.Source == StampOf(src)
}

// Changed reports whether Sync may have something to do for a track.
func (s *Syncer) Changed(src, opus string) bool {
	if s == nil {
		return false
	}
	t, ok := s.get(opus)
	if !ok || t.Opus != StampOf(opus) || len(t.Files) > 0 {
		return true
	}
	for _, ext := range media.LyricExts {
		if paths.Exists(withExt(src, ext)) || paths.Exists(withExt(opus, ext)) {
			return true
		}
	}
	return false
}

// Sync brings the two sides of one track together. An error means a phone edit
// could not be saved, and the mirror file must not be replaced yet.
func (s *Syncer) Sync(src, opus string) error {
	if s == nil {
		return nil
	}
	return s.sync(src, opus, false)
}

// BeforeConvert is Sync for a mirror file that is about to be replaced.
func (s *Syncer) BeforeConvert(src, opus string) error {
	if s == nil || !paths.Exists(opus) {
		return nil
	}
	return s.sync(src, opus, true)
}

func (s *Syncer) sync(src, opus string, replacing bool) error {
	t, _ := s.get(opus)
	if t.Source == (Stamp{}) && !modTime(src).After(modTime(opus)) {
		t.Source = StampOf(src)
	}

	var err error
	if now := StampOf(opus); now != t.Opus {
		var pending bool
		if pending, err = s.mergeTags(src, opus, &t, replacing); err == nil && !pending {
			t.Opus = now
		}
	}
	if err == nil {
		err = s.syncFiles(src, opus, &t)
	}
	s.put(opus, t)
	return err
}

// Converted records a freshly encoded mirror file. source is the stamp of the
// source taken before it was read.
func (s *Syncer) Converted(src, opus string, source Stamp) {
	if s == nil {
		return
	}
	t, _ := s.get(opus)
	t.Source, t.Opus = source, StampOf(opus)
	if c, serial, err := tags.ReadOpus(opus); err != nil {
		s.logger.Printf("phone sync: %v", err)
	} else {
		t.remember(generation{Serial: serial, Tags: s.pick(c)})
	}
	if err := s.syncFiles(src, opus, &t); err != nil {
		s.logger.Printf("phone sync: lyrics of %s: %v", filepath.Base(src), err)
	}
	s.put(opus, t)
}

// Salvage takes the phone's edits out of a Syncthing conflict copy of a mirror
// file. remove reports that the copy holds nothing more and may be deleted.
func (s *Syncer) Salvage(src, conflict string) (remove bool, err error) {
	original, ok := paths.ConflictOriginal(conflict)
	if s == nil || !ok {
		return false, nil
	}
	// Worked on a copy that is not stored: what is remembered still describes
	// the older source, so a write here gets the mirror file encoded again and
	// it picks up what was saved.
	t, _ := s.get(original)
	pending, err := s.mergeTags(src, conflict, &t, false)
	if err != nil {
		return false, err
	}
	return !pending, nil
}

// pick takes the synced tags out of a comment list.
func (s *Syncer) pick(c tags.Comments) map[string][]string {
	out := make(map[string][]string)
	for _, n := range s.names {
		if v := c.Get(n); len(v) > 0 {
			out[n] = v
		}
	}
	return out
}

// mergeTags carries the phone's tag changes in opus into the source. pending
// reports changes that were found but not saved.
func (s *Syncer) mergeTags(src, opus string, t *track, replacing bool) (pending bool, err error) {
	theirs, serial, err := tags.ReadOpus(opus)
	if err != nil {
		// Nothing can be read from it, so nothing can be preserved either.
		s.logger.Printf("phone sync: %v", err)
		return false, nil
	}
	before, known := t.generation(serial)
	if !media.IsFLAC(src) {
		// Only FLAC tags can be written. Keep what would be lost.
		if changed := s.pick(theirs); replacing && known && !maps.EqualFunc(changed, before.Tags, slices.Equal) {
			return false, s.saveValues(opus, changed, "phone values that cannot be written to this format")
		}
		return false, nil
	}
	ours, err := tags.ReadFLAC(src)
	if err != nil {
		return true, err
	}

	phoneNewer := modTime(opus).After(modTime(src))
	changes := make(map[string][]string)
	for _, n := range s.names {
		phone, pc := theirs.Get(n), ours.Get(n)
		if slices.Equal(phone, pc) {
			continue
		}
		var take bool
		switch was := before.Tags[n]; {
		case !known:
			// With nothing to compare against, a missing value is never
			// read as a removal.
			take = len(phone) > 0 && (len(pc) == 0 || phoneNewer)
		case slices.Equal(phone, was):
			take = false // the PC changed it
		case slices.Equal(pc, was):
			take = true // the phone did
		default:
			take = phoneNewer
			s.logger.Printf("phone sync: %s of %s changed on both sides, keeping the %s value",
				n, filepath.Base(src), map[bool]string{true: "phone's", false: "PC's"}[take])
		}
		if take {
			changes[n] = phone
		}
	}

	if len(changes) > 0 {
		if !s.write.Load() {
			if replacing {
				s.saveValues(opus, changes, "phone values not copied to the library")
			}
			return true, nil
		}
		if err := s.writeTags(src, opus, ours, changes, t); err != nil {
			return true, err
		}
	}
	t.remember(generation{Serial: serial, Tags: s.pick(theirs)})
	return false, nil
}

func (s *Syncer) writeTags(src, opus string, ours tags.Comments, changes map[string][]string, t *track) error {
	// Was the mirror up to date with the source before this write?
	current := !modTime(src).After(modTime(opus))
	if t.Source != (Stamp{}) {
		current = t.Source == StampOf(src)
	}

	old := make(map[string][]string, len(changes))
	for n := range changes {
		old[n] = ours.Get(n)
	}
	if err := s.saveValues(src, old, "values before the phone's were copied in"); err != nil {
		return fmt.Errorf("back up tags of %s: %w", src, err)
	}

	err := tags.EditFLAC(src, func(c *tags.Comments) {
		for _, n := range s.names {
			if v, ok := changes[n]; ok {
				c.Set(n, v)
			}
		}
	})
	if err != nil {
		return err
	}
	for n, v := range changes {
		s.logger.Printf("phone sync: %s of %s: %s -> %s", n, src, short(old[n]), short(v))
	}
	if current {
		t.Source = StampOf(src)
	}
	return nil
}

// saveValues writes tag values that are about to disappear to the backup folder.
func (s *Syncer) saveValues(file string, values map[string][]string, what string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s\n\n", file, what)
	for _, n := range s.names {
		v, ok := values[n]
		if !ok {
			continue
		}
		if len(v) == 0 {
			fmt.Fprintf(&b, "%s was not set\n", n)
		}
		for _, one := range v {
			fmt.Fprintf(&b, "%s=%s\n", n, one)
		}
	}
	return s.backup(filepath.Base(file)+".tags.txt", []byte(b.String()))
}

// backup keeps data under a name that never overwrites an earlier one.
func (s *Syncer) backup(name string, data []byte) error {
	dir := filepath.Join(s.dir, backupDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	stamp := time.Now().Format("20060102-150405")
	for i := 0; ; i++ {
		f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%s-%d-%s", stamp, i, name)),
			os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
}

// Drop tidies up after a mirror file whose source is gone: its lyrics files go
// with it, saved first, and it is forgotten.
func (s *Syncer) Drop(opus string) {
	if s == nil {
		return
	}
	for _, ext := range media.LyricExts {
		if err := s.removeMirrored(withExt(opus, ext)); err != nil && !os.IsNotExist(err) {
			s.logger.Printf("phone sync: %v", err)
		}
	}
	s.forget(opus)
}

func (s *Syncer) forget(mirrored string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tracks[s.key(mirrored)]; ok {
		delete(s.tracks, s.key(mirrored))
		s.dirty = true
	}
}

func short(v []string) string {
	if len(v) == 0 {
		return "(none)"
	}
	s := strings.Join(v, "; ")
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40]) + "..."
	}
	return fmt.Sprintf("%q", s)
}

func modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func withExt(p, ext string) string {
	return strings.TrimSuffix(p, filepath.Ext(p)) + ext
}
