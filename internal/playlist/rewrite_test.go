package playlist

import (
	"path/filepath"
	"testing"
)

// library lays out the four folders the engine manages, plus two it does not,
// all holding the same artist/album so a look-alike is always on offer.
func library(t *testing.T) (toMobile Mapping, desktop, mobile string) {
	t.Helper()
	base := t.TempDir()
	for _, f := range []string{
		"_lossless/Artist/Album/song.flac",
		"_lossy_opus/Artist/Album/song.opus",
		"_lossy/Artist/Album/song.mp3",
		"_archive/Artist/Album/song.flac",
		"_lossless/root.flac",
	} {
		writeTestFile(t, filepath.Join(base, filepath.FromSlash(f)))
	}
	toMobile = Mapping{
		SrcAudioRoot: filepath.Join(base, "_lossless"),
		DstAudioRoot: filepath.Join(base, "_lossy_opus"),
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}
	return toMobile, filepath.Join(base, "_playlists"), filepath.Join(base, "_mobileplaylists")
}

func TestRewriteNeverMovesASongToAnotherFolder(t *testing.T) {
	m, desktop, mobile := library(t)

	cases := []struct{ entry, want string }{
		{"../_lossy/Artist/Album/song.mp3", "../_lossy/Artist/Album/song.mp3"},
		{"_lossy/Artist/Album/song.mp3", "../_lossy/Artist/Album/song.mp3"},
		{"primary/Music/_lossy/Artist/Album/song.mp3", "../_lossy/Artist/Album/song.mp3"},
		{"/storage/emulated/0/Music/_lossy/Artist/Album/song.mp3", "../_lossy/Artist/Album/song.mp3"},
		{"../_archive/Artist/Album/song.flac", "../_archive/Artist/Album/song.flac"},
		{"primary/Music/_archive/Artist/Album/song.flac", "../_archive/Artist/Album/song.flac"},
		// Missing files stay missing rather than borrowing a same-named one.
		{"../_lossy/Artist/Album/gone.mp3", "../_lossy/Artist/Album/gone.mp3"},
		{"primary/Music/_old_mp3s/Artist/Album/song.mp3", "../_old_mp3s/Artist/Album/song.mp3"},
		{"../_backup/_lossless/Artist/Album/song.flac", "../_backup/_lossless/Artist/Album/song.flac"},
		{"Elsewhere/Artist/Album/song.flac", "Elsewhere/Artist/Album/song.flac"},
		{"/stale/Device/Artist/Album/song.flac", "/stale/Device/Artist/Album/song.flac"},
		{"Artist/Music/root.flac", "Artist/Music/root.flac"},
	}
	for _, c := range cases {
		if got := m.rewrite(c.entry, desktop, mobile); got != c.want {
			t.Errorf("to mobile: %q = %q, want %q", c.entry, got, c.want)
		}
		if got := m.Invert().rewrite(c.entry, mobile, desktop); got != c.want {
			t.Errorf("to desktop: %q = %q, want %q", c.entry, got, c.want)
		}
	}
}

func TestRewriteTranslatesBetweenThePairedFolders(t *testing.T) {
	m, desktop, mobile := library(t)
	const flac, opus = "../_lossless/Artist/Album/song.flac", "../_lossy_opus/Artist/Album/song.opus"

	for _, entry := range []string{
		flac,
		"Artist/Album/song.flac",
		"_lossless/Artist/Album/song.flac",
		"/stale/Device/_lossless/Artist/Album/song.flac",
		`D:\Elsewhere\_lossless\Artist\Album\song.flac`,
	} {
		if got := m.rewrite(entry, desktop, mobile); got != opus {
			t.Errorf("to mobile: %q = %q, want %q", entry, got, opus)
		}
	}
	for _, entry := range []string{
		opus,
		"primary/Music/_lossy_opus/Artist/Album/song.opus",
		"1A2B-3C4D/Music/_lossy_opus/Artist/Album/song.opus",
		"/storage/emulated/0/Music/Artist/Album/song.opus", // phone's Music folder is the mirror
		"../_lossy_opus/Artist/Album/song.flac",            // stale extension, same folder
	} {
		if got := m.Invert().rewrite(entry, mobile, desktop); got != flac {
			t.Errorf("to desktop: %q = %q, want %q", entry, got, flac)
		}
	}
}

// A track that has not synced yet still changes library and extension
// together; it must never end up as a .flac inside the Opus folder.
func TestRewriteTranslatesMissingTrackToItsOwnTwin(t *testing.T) {
	m, desktop, mobile := library(t)
	const flac, opus = "../_lossless/Artist/Album/later.flac", "../_lossy_opus/Artist/Album/later.opus"

	if got := m.Invert().rewrite(opus, mobile, desktop); got != flac {
		t.Errorf("to desktop = %q, want %q", got, flac)
	}
	if got := m.Invert().rewrite("primary/Music/_lossy_opus/Artist/Album/later.opus", mobile, desktop); got != flac {
		t.Errorf("to desktop from phone path = %q, want %q", got, flac)
	}
	if got := m.rewrite(flac, desktop, mobile); got != opus {
		t.Errorf("to mobile = %q, want %q", got, opus)
	}
}

// Playlists in subfolders need one more "..", including for phone paths.
func TestRewriteRelativisesFromSubfolderPlaylists(t *testing.T) {
	m, desktop, mobile := library(t)

	got := m.Invert().rewrite("primary/Music/_lossy/Artist/Album/song.mp3",
		filepath.Join(mobile, "sub"), filepath.Join(desktop, "sub"))
	if want := "../../_lossy/Artist/Album/song.mp3"; got != want {
		t.Errorf("subfolder playlist = %q, want %q", got, want)
	}
}
