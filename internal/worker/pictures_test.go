package worker

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"

	"flacsync/internal/config"
	"flacsync/internal/job"
	"flacsync/internal/phonesync"
	"flacsync/internal/playlist"
	"flacsync/internal/scanner"
	"flacsync/internal/state"
	"flacsync/internal/transcode"
)

// pictureRig runs the engine's picture handling on temporary folders, with the
// encoder left out: encode stands in for a conversion.
type pictureRig struct {
	t     *testing.T
	cfg   config.Config
	phone *phonesync.Syncer
	pool  *Pool
	dir   string // phonesync state and backups
}

func newPictureRig(t *testing.T, write bool) *pictureRig {
	t.Helper()
	base := t.TempDir()
	cfg := config.Config{
		LosslessDir:        filepath.Join(base, "lossless"),
		LossyDir:           filepath.Join(base, "lossy"),
		PlaylistsDir:       filepath.Join(base, "playlists"),
		MobilePlaylistsDir: filepath.Join(base, "mobile"),
	}
	for _, d := range cfg.Dirs() {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	quiet := log.New(io.Discard, "", 0)
	dir := filepath.Join(base, "state")
	phone := phonesync.Open(cfg.LosslessDir, cfg.LossyDir, nil, dir, write, quiet)
	return &pictureRig{
		t:     t,
		cfg:   cfg,
		phone: phone,
		pool:  New(cfg, transcode.Opusenc, state.New(), playlist.NewHashStore(), phone, quiet),
		dir:   dir,
	}
}

func (r *pictureRig) lib(rel string) string    { return filepath.Join(r.cfg.LosslessDir, rel) }
func (r *pictureRig) mirror(rel string) string { return filepath.Join(r.cfg.LossyDir, rel) }

func (r *pictureRig) write(path, data string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *pictureRig) remove(path string) {
	r.t.Helper()
	if err := os.RemoveAll(path); err != nil {
		r.t.Fatal(err)
	}
}

// want checks a file's content; "" means it must not exist.
func (r *pictureRig) want(path, data string) {
	r.t.Helper()
	got, err := os.ReadFile(path)
	switch {
	case data == "" && err == nil:
		r.t.Fatalf("%s should not exist", path)
	case data != "" && (err != nil || string(got) != data):
		r.t.Fatalf("%s = %q (%v), want %q", path, got, err, data)
	}
}

// encode makes the mirror file of a track, then does what follows a conversion.
func (r *pictureRig) encode(rel string) {
	r.t.Helper()
	stem := rel[:len(rel)-len(filepath.Ext(rel))]
	r.write(r.mirror(stem+".opus"), "opus")
	r.pool.syncPictures(filepath.Dir(r.lib(rel)))
}

// scan runs a boot scan and the picture and delete jobs it finds, and returns
// how many picture jobs there were.
func (r *pictureRig) scan() int {
	r.t.Helper()
	res, err := scanner.Scan(context.Background(), r.cfg, r.phone)
	if err != nil {
		r.t.Fatal(err)
	}
	pictures := 0
	for _, j := range res.Jobs {
		if j.Kind == job.Picture {
			pictures++
		} else if j.Kind != job.Delete {
			continue
		}
		if err := r.pool.handle(context.Background(), j); err != nil {
			r.t.Fatal(err)
		}
	}
	return pictures
}

func (r *pictureRig) backups() int {
	entries, _ := os.ReadDir(filepath.Join(r.dir, "replaced"))
	return len(entries)
}

func TestPicturesFollowTheLibrary(t *testing.T) {
	r := newPictureRig(t, true)
	r.write(r.lib("Artist/Album/song.flac"), "flac")
	r.write(r.lib("Artist/Logo.PNG"), "logo")
	r.write(r.lib("Artist/clearlogo.webp"), "clear")
	r.write(r.lib("Artist/Album/icon.jpg"), "icon")
	r.write(r.lib("artist.jpeg"), "root")
	r.write(r.lib("Artist/folder.jpg"), "album art")
	r.write(r.lib("Artist/logo-icon.png"), "other")
	r.write(r.lib("Pictures only/logo.png"), "no music")

	// Nothing goes into the mirror ahead of the music.
	if n := r.scan(); n != 0 {
		t.Fatalf("%d picture jobs before any conversion", n)
	}
	r.encode("Artist/Album/song.flac")
	r.want(r.mirror("Artist/Logo.PNG"), "logo")
	r.want(r.mirror("Artist/clearlogo.webp"), "clear")
	r.want(r.mirror("Artist/Album/icon.jpg"), "icon")
	r.want(r.mirror("artist.jpeg"), "root")
	r.want(r.mirror("Artist/folder.jpg"), "")
	r.want(r.mirror("Artist/logo-icon.png"), "")
	if _, err := os.Stat(r.mirror("Pictures only")); err == nil {
		t.Fatal("a folder without music was made in the mirror")
	}
	if n := r.scan(); n != 0 {
		t.Fatalf("%d picture jobs with both sides the same", n)
	}

	// Added, changed and deleted afterwards.
	r.write(r.lib("Artist/icon.png"), "added")
	r.write(r.lib("Artist/Logo.PNG"), "new logo")
	r.remove(r.lib("Artist/clearlogo.webp"))
	r.scan()
	r.want(r.mirror("Artist/icon.png"), "added")
	r.want(r.mirror("Artist/Logo.PNG"), "new logo")
	r.want(r.mirror("Artist/clearlogo.webp"), "")
	r.want(r.lib("Artist/clearlogo.webp"), "")
}

func TestPicturesDoNotKeepAnEmptyFolder(t *testing.T) {
	r := newPictureRig(t, false)
	r.write(r.lib("Artist/One/song.flac"), "flac")
	r.write(r.lib("Artist/Two/song.flac"), "flac")
	r.write(r.lib("Artist/logo.png"), "logo")
	r.encode("Artist/One/song.flac")
	r.encode("Artist/Two/song.flac")
	// Put there by the phone, and not copied back while the switch is off.
	r.write(r.mirror("Artist/icon.png"), "phone")
	r.write(r.mirror("Artist/Extra/artist.jpg"), "phone")
	r.write(r.mirror("Artist/logo.sync-conflict-20260101-120000-ABCDEFG.png"), "old")
	r.write(r.mirror("Artist/One/cover.jpg"), "cover")
	r.write(r.mirror("Artist/Two/cover.jpg"), "cover")

	// One album going leaves the artist's pictures alone.
	r.remove(r.lib("Artist/One"))
	r.scan()
	if _, err := os.Stat(r.mirror("Artist/One")); err == nil {
		t.Fatal("the deleted album's folder is still there")
	}
	r.want(r.mirror("Artist/logo.png"), "logo")
	r.want(r.mirror("Artist/icon.png"), "phone")

	// The last one going takes the folder, but not the library's picture.
	before := r.backups()
	r.remove(r.lib("Artist/Two"))
	r.scan()
	if _, err := os.Stat(r.mirror("Artist")); err == nil {
		t.Fatal("pictures kept the artist folder alive")
	}
	r.want(r.lib("Artist/logo.png"), "logo")
	r.want(r.lib("Artist/icon.png"), "")
	if r.backups() <= before {
		t.Fatal("the removed pictures were not saved")
	}
	if n := r.scan(); n != 0 {
		t.Fatalf("%d picture jobs once the folder is gone", n)
	}
}

func TestPictureFromThePhone(t *testing.T) {
	for _, write := range []bool{false, true} {
		r := newPictureRig(t, write)
		r.write(r.lib("Artist/song.flac"), "flac")
		r.encode("Artist/song.flac")

		r.write(r.mirror("Artist/icon.png"), "phone")
		r.scan()
		want := ""
		if write {
			want = "phone"
		}
		r.want(r.lib("Artist/icon.png"), want)
		r.want(r.mirror("Artist/icon.png"), "phone")

		// Deleted on the phone, it is put back.
		if write {
			r.remove(r.mirror("Artist/icon.png"))
			r.scan()
			r.want(r.mirror("Artist/icon.png"), "phone")
		}
	}
}
