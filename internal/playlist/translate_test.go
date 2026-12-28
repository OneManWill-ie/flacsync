package playlist

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTranslateLeavesAnUpToDatePhoneCopyAlone(t *testing.T) {
	m, desktop, mobile := library(t)
	m.KeepSpelling = true
	store := NewHashStore()
	src := filepath.Join(desktop, "fav.m3u8")
	dst := filepath.Join(mobile, "fav.m3u8")

	put := func(path, text string) {
		t.Helper()
		writeTestFile(t, path)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	translate := func() string {
		t.Helper()
		if err := Translate(src, dst, m, store); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	put(src, "#EXTM3U\n#EXT-X-RATING:0\n../_lossless/Artist/Album/song.flac\n../_lossy/Artist/Album/song.mp3\n")
	const phone = "#EXTM3U\r\n#EXT-X-RATING:0\r\nprimary/Music/_lossy_opus/Artist/Album/song.opus\r\nprimary/Music/_lossy/Artist/Album/song.mp3\r\n"
	put(dst, phone)
	if got := translate(); got != phone {
		t.Fatalf("same tracks in another spelling were rewritten:\n%q", got)
	}

	// A changed rating, a stale extension or a different track all count.
	for _, stale := range []string{
		"#EXTM3U\n#EXT-X-RATING:5\n../_lossy_opus/Artist/Album/song.opus\n../_lossy/Artist/Album/song.mp3\n",
		"#EXTM3U\n#EXT-X-RATING:0\n../_lossy_opus/Artist/Album/song.flac\n../_lossy/Artist/Album/song.mp3\n",
		"#EXTM3U\n#EXT-X-RATING:0\n../_lossy/Artist/Album/song.mp3\n../_lossy_opus/Artist/Album/song.opus\n",
	} {
		put(dst, stale)
		const want = "#EXTM3U\n#EXT-X-RATING:0\n../_lossy_opus/Artist/Album/song.opus\n../_lossy/Artist/Album/song.mp3\n"
		if got := translate(); got != want {
			t.Fatalf("from %q got %q, want %q", stale, got, want)
		}
	}
}

// The desktop copy is always brought to relative paths.
func TestTranslateNormalisesTheDesktopCopy(t *testing.T) {
	m, desktop, mobile := library(t)
	src := filepath.Join(mobile, "fav.m3u8")
	dst := filepath.Join(desktop, "fav.m3u8")
	for _, p := range []string{src, dst} {
		writeTestFile(t, p)
		if err := os.WriteFile(p, []byte("primary/Music/_lossy/Artist/Album/song.mp3\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := Translate(src, dst, m.Invert(), NewHashStore()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if want := "../_lossy/Artist/Album/song.mp3\n"; string(got) != want {
		t.Fatalf("desktop copy = %q, want %q", got, want)
	}
}

func TestSyncConflictCopiesAreNotPlaylists(t *testing.T) {
	if IsPlaylist("favorites.sync-conflict-20261228-101500-ABCDEFG.m3u8") {
		t.Fatal("a Syncthing conflict copy would be synced as a playlist of its own")
	}
	if !IsPlaylist("favorites.m3u8") {
		t.Fatal("an ordinary playlist was rejected")
	}
}
