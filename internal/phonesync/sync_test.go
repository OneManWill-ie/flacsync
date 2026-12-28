package phonesync

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"flacsync/internal/tags"
	"flacsync/internal/tags/tagstest"
)

var names = []string{"RATING", "TRANSLATEDTITLE", "LYRICS"}

type rig struct {
	t         *testing.T
	s         *Syncer
	src, opus string
	serial    uint32
	clock     time.Time
}

func newRig(t *testing.T, write bool, comments ...string) *rig {
	t.Helper()
	root := t.TempDir()
	r := &rig{
		t:     t,
		src:   filepath.Join(root, "lossless", "album", "song.flac"),
		opus:  filepath.Join(root, "lossy", "album", "song.opus"),
		clock: time.Now().Add(-time.Hour),
	}
	r.s = Open(filepath.Join(root, "lossless"), filepath.Join(root, "lossy"), names,
		filepath.Join(root, "state"), write, log.New(io.Discard, "", 0))
	r.check(tagstest.FLAC(r.src, comments...))
	r.touch(r.src)
	r.convert()
	return r
}

func (r *rig) check(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

// touch gives a file the next time on the rig's clock.
func (r *rig) touch(path string) {
	r.t.Helper()
	r.clock = r.clock.Add(time.Minute)
	r.check(os.Chtimes(path, r.clock, r.clock))
}

// convert does what the worker does: a new mirror file with the source's tags.
func (r *rig) convert() {
	r.t.Helper()
	r.check(r.s.BeforeConvert(r.src, r.opus))
	source := StampOf(r.src)
	r.serial++
	r.check(tagstest.Opus(r.opus, r.serial, r.flac()...))
	r.touch(r.opus)
	r.s.Converted(r.src, r.opus, source)
}

// phone replaces the mirror file's tags, keeping the serial as taggers do.
func (r *rig) phone(comments ...string) {
	r.t.Helper()
	r.check(tagstest.Opus(r.opus, r.serial, comments...))
	r.touch(r.opus)
}

func (r *rig) pc(edit func(*tags.Comments)) {
	r.t.Helper()
	r.check(tags.EditFLAC(r.src, edit))
	r.touch(r.src)
}

func (r *rig) sync() {
	r.t.Helper()
	r.check(r.s.Sync(r.src, r.opus))
}

func (r *rig) flac() []string {
	r.t.Helper()
	c, err := tags.ReadFLAC(r.src)
	r.check(err)
	return c.List
}

func (r *rig) wantFLAC(want ...string) {
	r.t.Helper()
	if got := r.flac(); !slices.Equal(got, want) {
		r.t.Fatalf("source tags = %q, want %q", got, want)
	}
}

func (r *rig) stale() bool {
	return r.s.Stale(r.src, r.opus, modTime(r.src), modTime(r.opus))
}

func (r *rig) backups() string {
	r.t.Helper()
	entries, _ := os.ReadDir(filepath.Join(r.s.dir, backupDir))
	var all strings.Builder
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(r.s.dir, backupDir, e.Name()))
		r.check(err)
		all.Write(data)
	}
	return all.String()
}

func TestPhoneTagsReachTheSource(t *testing.T) {
	r := newRig(t, true, "TITLE=A")

	r.phone("TITLE=A", "RATING=5", "LYRICS=one\ntwo", "TRANSLATEDTITLE=B")
	r.sync()
	r.wantFLAC("TITLE=A", "RATING=5", "TRANSLATEDTITLE=B", "LYRICS=one\ntwo")

	// Our own write must not cause another encode.
	if r.stale() || !r.s.UpToDate(r.src, r.opus) {
		t.Fatal("writing the phone's tags made the mirror look out of date")
	}

	// Clearing on the phone clears, and what was there is kept.
	r.phone("TITLE=A", "LYRICS=one\ntwo", "TRANSLATEDTITLE=B")
	r.sync()
	r.wantFLAC("TITLE=A", "TRANSLATEDTITLE=B", "LYRICS=one\ntwo")
	if !strings.Contains(r.backups(), "RATING=5") {
		t.Error("removed rating was not backed up")
	}
}

func TestOtherTagsAreNotCarriedBack(t *testing.T) {
	r := newRig(t, true, "TITLE=A")
	r.phone("TITLE=changed", "ARTIST=new")
	r.sync()
	r.wantFLAC("TITLE=A")
}

func TestSwitchedOffNothingIsWritten(t *testing.T) {
	r := newRig(t, false, "TITLE=A")
	before := StampOf(r.src)

	r.phone("TITLE=A", "RATING=4")
	r.sync()
	if StampOf(r.src) != before {
		t.Fatal("source was written while the switch was off")
	}
	if !r.s.Changed(r.src, r.opus) {
		t.Fatal("the waiting edit was forgotten")
	}

	r.s.SetWrite(true)
	r.sync()
	r.wantFLAC("TITLE=A", "RATING=4")
}

func TestSwitchedOffAnEditAboutToBeLostIsSaved(t *testing.T) {
	r := newRig(t, false, "TITLE=A")
	r.phone("TITLE=A", "RATING=4")
	r.pc(func(c *tags.Comments) { c.Set("TITLE", []string{"Z"}) })

	r.convert()
	r.wantFLAC("TITLE=Z")
	if !strings.Contains(r.backups(), "RATING=4") {
		t.Error("the phone's rating was lost without a trace")
	}
}

func TestChangesOnBothSides(t *testing.T) {
	r := newRig(t, true, "RATING=1")

	// The PC re-rates; the phone, still holding the old copy, adds a title.
	r.pc(func(c *tags.Comments) { c.Set("RATING", []string{"3"}) })
	r.phone("RATING=1", "TRANSLATEDTITLE=B")
	r.sync()
	r.wantFLAC("RATING=3", "TRANSLATEDTITLE=B")
	if !r.stale() {
		t.Fatal("the PC's rating still has to reach the mirror")
	}

	// A conversion now settles both, and a late copy of the phone's old file
	// is still judged against what it started from.
	old := r.serial
	r.convert()
	r.check(tagstest.Opus(r.opus, old, "RATING=1", "TRANSLATEDTITLE=B"))
	r.touch(r.opus)
	r.sync()
	r.wantFLAC("RATING=3", "TRANSLATEDTITLE=B")
}

func TestWithoutHistoryNothingIsRemoved(t *testing.T) {
	r := newRig(t, true, "RATING=2")
	r.s.tracks = map[string]track{}

	r.phone("LYRICS=la")
	r.sync()
	r.wantFLAC("RATING=2", "LYRICS=la")
}

func TestStateSurvivesRestart(t *testing.T) {
	r := newRig(t, true, "RATING=2")
	r.s.Flush()
	r.s = Open(r.s.lossless, r.s.lossy, names, r.s.dir, true, r.s.logger)

	r.phone() // rating cleared while the program was closed
	r.sync()
	r.wantFLAC()
}

func TestConflictCopyIsSalvaged(t *testing.T) {
	r := newRig(t, true, "TITLE=A")
	r.pc(func(c *tags.Comments) { c.Set("TITLE", []string{"Z"}) })
	r.convert()

	conflict := strings.TrimSuffix(r.opus, ".opus") + ".sync-conflict-20260101-120000-ABCDEFG.opus"
	r.check(tagstest.Opus(conflict, r.serial-1, "TITLE=A", "RATING=5"))

	done, err := r.s.Salvage(r.src, conflict)
	r.check(err)
	if !done {
		t.Fatal("copy should be removable once its edit is saved")
	}
	r.wantFLAC("TITLE=Z", "RATING=5")
	if !r.stale() {
		t.Fatal("the salvaged rating has to reach the mirror")
	}
}

func TestLyricsFiles(t *testing.T) {
	r := newRig(t, true)
	lib, mirror := withExt(r.src, ".lrc"), withExt(r.opus, ".lrc")
	write := func(path, text string) {
		r.check(os.WriteFile(path, []byte(text), 0o644))
		r.touch(path)
	}
	want := func(path, text string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if text == "" {
			if err == nil {
				t.Fatalf("%s should not exist", path)
			}
			return
		}
		r.check(err)
		if string(got) != text {
			t.Fatalf("%s = %q, want %q", path, got, text)
		}
	}

	write(mirror, "from phone")
	r.sync()
	want(lib, "from phone")

	// Removed on the phone: the library keeps it and the copy comes back.
	r.check(os.Remove(mirror))
	r.sync()
	want(lib, "from phone")
	want(mirror, "from phone")

	write(mirror, "phone fix")
	r.sync()
	want(lib, "phone fix")

	write(lib, "pc fix")
	r.sync()
	want(mirror, "pc fix")

	// Removed on the PC: the mirror follows.
	r.check(os.Remove(lib))
	r.sync()
	want(mirror, "")
	want(lib, "")

	// The track going takes the mirror's lyrics with it, never the library's.
	write(lib, "kept")
	r.sync()
	r.s.Drop(r.opus)
	want(mirror, "")
	want(lib, "kept")
}

func TestLyricsFilesSwitchedOff(t *testing.T) {
	r := newRig(t, false)
	lib, mirror := withExt(r.src, ".lrc"), withExt(r.opus, ".lrc")

	r.check(os.WriteFile(mirror, []byte("from phone"), 0o644))
	r.sync()
	if _, err := os.Stat(lib); err == nil {
		t.Fatal("library written while the switch was off")
	}
}
