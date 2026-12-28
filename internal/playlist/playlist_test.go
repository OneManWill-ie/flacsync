package playlist

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRewriteMatchesForeignLossyExtension(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()
	track := filepath.Join(srcRoot, "chryst", "damage", "damage_(ft._sophie_meiers).opus")
	if err := os.MkdirAll(filepath.Dir(track), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(track, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	m := Mapping{
		SrcAudioRoot: srcRoot,
		DstAudioRoot: dstRoot,
		SrcExts:      []string{".opus"},
		DstExts:      []string{".flac"},
	}
	got := m.rewrite("primary/Music/_lossy/chryst/damage/damage_(ft._sophie_meiers).mp3", srcRoot, dstRoot)
	want := filepath.ToSlash(filepath.Join("..", "_lossy", "chryst", "damage", "damage_(ft._sophie_meiers).mp3"))
	if got != want {
		t.Fatalf("rewrite() = %q, want %q", got, want)
	}
}

func TestRewriteForeignLossyPathWithoutMirrorTwin(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()
	m := Mapping{
		SrcAudioRoot: srcRoot,
		DstAudioRoot: dstRoot,
		SrcExts:      []string{".opus"},
		DstExts:      []string{".flac"},
	}

	got := m.rewrite("primary/Music/_lossy/girls_und_panzer_original_soundtrack/panzerlied.mp3", srcRoot, dstRoot)
	want := filepath.ToSlash(filepath.Join("..", "_lossy", "girls_und_panzer_original_soundtrack", "panzerlied.mp3"))
	if got != want {
		t.Fatalf("rewrite() = %q, want %q", got, want)
	}
}

func TestRewriteForeignAudioDirectoryPreservesDirectoryAndExtension(t *testing.T) {
	m := Mapping{
		SrcAudioRoot: filepath.Join("primary", "Music", "_lossless"),
		DstAudioRoot: filepath.Join("primary", "Music", "_lossy_opus"),
		SrcExts:      []string{".flac"},
		DstExts:      []string{".opus"},
	}

	playlists := filepath.Join("primary", "Music", "playlists")
	got := m.rewrite("primary/Music/_old_mp3s/album/song.mp3", playlists, playlists)
	want := filepath.ToSlash(filepath.Join("..", "_old_mp3s", "album", "song.mp3"))
	if got != want {
		t.Fatalf("rewrite() = %q, want %q", got, want)
	}
}

func TestRewriteForeignNamedDirectoryPreservesDirectoryAndExtension(t *testing.T) {
	m := Mapping{
		SrcAudioRoot: filepath.Join("primary", "Music", "_lossless"),
		DstAudioRoot: filepath.Join("primary", "Music", "_lossy_opus"),
		SrcExts:      []string{".flac"},
		DstExts:      []string{".opus"},
	}

	playlists := filepath.Join("primary", "Music", "playlists")
	got := m.rewrite("primary/Music/folder2/album/song.mp3", playlists, playlists)
	want := filepath.ToSlash(filepath.Join("..", "folder2", "album", "song.mp3"))
	if got != want {
		t.Fatalf("rewrite() = %q, want %q", got, want)
	}
}

func TestRewriteM4AToOpus(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()
	track := filepath.Join(srcRoot, "artist", "album", "song.m4a")
	if err := os.MkdirAll(filepath.Dir(track), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(track, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	m := Mapping{
		SrcAudioRoot: srcRoot,
		DstAudioRoot: dstRoot,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	got := m.rewrite("artist/album/song.m4a", srcDir, dstDir)
	want, err := filepath.Rel(dstDir, filepath.Join(dstRoot, "artist", "album", "song.opus"))
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.ToSlash(want) {
		t.Fatalf("rewrite() = %q, want %q", got, filepath.ToSlash(want))
	}
}

func TestRewriteOpusToExistingM4ATwin(t *testing.T) {
	lossyRoot := t.TempDir()
	losslessRoot := t.TempDir()
	opus := filepath.Join(lossyRoot, "artist", "album", "song.opus")
	m4a := filepath.Join(losslessRoot, "artist", "album", "song.m4a")
	for _, p := range []string{opus, m4a} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m := Mapping{
		SrcAudioRoot: lossyRoot,
		DstAudioRoot: losslessRoot,
		SrcExts:      []string{".opus"},
		DstExts:      []string{".flac", ".m4a"},
	}

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	got := m.rewrite("artist/album/song.opus", srcDir, dstDir)
	want, err := filepath.Rel(dstDir, filepath.Join(losslessRoot, "artist", "album", "song.m4a"))
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.ToSlash(want) {
		t.Fatalf("rewrite() = %q, want %q", got, filepath.ToSlash(want))
	}
}

func TestRewriteOpusFallsBackToFLACWithoutTwin(t *testing.T) {
	lossyRoot := t.TempDir()
	losslessRoot := t.TempDir()
	opus := filepath.Join(lossyRoot, "artist", "album", "song.opus")
	if err := os.MkdirAll(filepath.Dir(opus), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opus, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	m := Mapping{
		SrcAudioRoot: lossyRoot,
		DstAudioRoot: losslessRoot,
		SrcExts:      []string{".opus"},
		DstExts:      []string{".flac", ".m4a"},
	}

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	got := m.rewrite("artist/album/song.opus", srcDir, dstDir)
	want, err := filepath.Rel(dstDir, filepath.Join(losslessRoot, "artist", "album", "song.flac"))
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.ToSlash(want) {
		t.Fatalf("rewrite() = %q, want %q", got, filepath.ToSlash(want))
	}
}

func writeTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRewritePassesThroughMirrorEntry(t *testing.T) {
	base := t.TempDir()
	lossless := filepath.Join(base, "_lossless")
	lossy := filepath.Join(base, "_lossy")
	playlists := filepath.Join(base, "_playlists")
	mobile := filepath.Join(base, "_mobileplaylists")
	writeTestFile(t, filepath.Join(lossy, "hat_films", "alan.m4a"))
	writeTestFile(t, filepath.Join(lossless, "Artist", "song.flac"))

	m := Mapping{
		SrcAudioRoot: lossless,
		DstAudioRoot: lossy,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	// A lossy-only file kept in the mirror must keep its own extension, both
	// when the entry is relative to the playlist and relative to the music
	// root.
	const want = "../_lossy/hat_films/alan.m4a"
	if got := m.rewrite("../_lossy/hat_films/alan.m4a", playlists, mobile); got != want {
		t.Fatalf("playlist-relative mirror entry = %q, want %q", got, want)
	}
	if got := m.rewrite("_lossy/hat_films/alan.m4a", playlists, mobile); got != want {
		t.Fatalf("music-root-relative mirror entry = %q, want %q", got, want)
	}

	// Normal lossless entries still translate.
	if got := m.rewrite("Artist/song.flac", playlists, mobile); got != "../_lossy/Artist/song.opus" {
		t.Fatalf("lossless entry = %q, want ../_lossy/Artist/song.opus", got)
	}
}

func TestRewriteRepairsStaleMirrorExtension(t *testing.T) {
	base := t.TempDir()
	lossless := filepath.Join(base, "_lossless")
	lossy := filepath.Join(base, "_lossy")
	playlists := filepath.Join(base, "_playlists")
	mobile := filepath.Join(base, "_mobileplaylists")
	writeTestFile(t, filepath.Join(lossy, "hat_films", "alan.m4a"))

	m := Mapping{
		SrcAudioRoot: lossless,
		DstAudioRoot: lossy,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	// Coming back to the desktop from a playlist the old bug had renamed:
	// only the .m4a is real, so the entry must point at it rather than being
	// swapped to .flac. Invert must keep the mirror root intact for this.
	got := m.Invert().rewrite("../_lossy/hat_films/alan.opus", mobile, playlists)
	const want = "../_lossy/hat_films/alan.m4a"
	if got != want {
		t.Fatalf("stale mirror entry = %q, want %q", got, want)
	}
}

func TestRewriteLeavesUnmanagedExistingFileAlone(t *testing.T) {
	base := t.TempDir()
	lossless := filepath.Join(base, "_lossless")
	lossy := filepath.Join(base, "_lossy_opus")
	unmanaged := filepath.Join(base, "_lossy") // a third folder the engine does not own
	playlists := filepath.Join(base, "_playlists")
	mobile := filepath.Join(base, "_mobileplaylists")
	writeTestFile(t, filepath.Join(unmanaged, "hat_films", "bootleg.m4a"))
	writeTestFile(t, filepath.Join(lossless, "Artist", "song.flac"))

	m := Mapping{
		SrcAudioRoot: lossless,
		DstAudioRoot: lossy,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	const entry = "../_lossy/hat_films/bootleg.m4a"
	if got := m.rewrite(entry, playlists, mobile); got != entry {
		t.Fatalf("unmanaged existing file = %q, want %q", got, entry)
	}
	// The music-root-relative spelling resolves to the same file.
	if got := m.rewrite("_lossy/hat_films/bootleg.m4a", playlists, mobile); got != entry {
		t.Fatalf("music-root-relative unmanaged file = %q, want %q", got, entry)
	}
	// Both directions, so the desktop playlist is not corrupted on the way back.
	if got := m.Invert().rewrite(entry, mobile, playlists); got != entry {
		t.Fatalf("reverse unmanaged existing file = %q, want %q", got, entry)
	}

	// Genuine lossless entries still translate.
	if got := m.rewrite("Artist/song.flac", playlists, mobile); got != "../_lossy_opus/Artist/song.opus" {
		t.Fatalf("audio-root-relative source = %q, want ../_lossy_opus/Artist/song.opus", got)
	}
}

func TestRewriteRepairsStaleUnmanagedExtension(t *testing.T) {
	base := t.TempDir()
	lossless := filepath.Join(base, "_lossless")
	lossy := filepath.Join(base, "_lossy_opus")
	unmanaged := filepath.Join(base, "_lossy")
	playlists := filepath.Join(base, "_playlists")
	mobile := filepath.Join(base, "_mobileplaylists")
	writeTestFile(t, filepath.Join(unmanaged, "hat_films", "bootleg.m4a"))

	m := Mapping{
		SrcAudioRoot: lossless,
		DstAudioRoot: lossy,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	// The old bug renamed the entry to .opus while only the .m4a exists, so
	// translating back repairs it to the real file.
	got := m.Invert().rewrite("../_lossy/hat_films/bootleg.opus", mobile, playlists)
	const want = "../_lossy/hat_films/bootleg.m4a"
	if got != want {
		t.Fatalf("stale unmanaged entry = %q, want %q", got, want)
	}
}

func TestRewriteKeepsSameNamedSongsInDifferentAlbums(t *testing.T) {
	base := t.TempDir()
	lossless := filepath.Join(base, "_lossless")
	lossy := filepath.Join(base, "_lossy_opus")
	playlists := filepath.Join(base, "_playlists")
	mobile := filepath.Join(base, "_mobileplaylists")
	writeTestFile(t, filepath.Join(lossless, "ArtistA", "First", "01 Intro.flac"))
	writeTestFile(t, filepath.Join(lossless, "ArtistB", "Second", "01 Intro.flac"))
	writeTestFile(t, filepath.Join(lossy, "ArtistA", "First", "01 Intro.opus"))
	writeTestFile(t, filepath.Join(lossy, "ArtistB", "Second", "01 Intro.opus"))

	m := Mapping{
		SrcAudioRoot: lossless,
		DstAudioRoot: lossy,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	cases := []struct{ src, dst string }{
		{"../_lossless/ArtistA/First/01 Intro.flac", "../_lossy_opus/ArtistA/First/01 Intro.opus"},
		{"../_lossless/ArtistB/Second/01 Intro.flac", "../_lossy_opus/ArtistB/Second/01 Intro.opus"},
	}
	for _, c := range cases {
		if got := m.rewrite(c.src, playlists, mobile); got != c.dst {
			t.Fatalf("%s = %q, want %q", c.src, got, c.dst)
		}
		// Real mirror files translate back to their own lossless twin, not
		// to themselves and not to the other album.
		if got := m.Invert().rewrite(c.dst, mobile, playlists); got != c.src {
			t.Fatalf("reverse %s = %q, want %q", c.dst, got, c.src)
		}
	}
}

func TestRewriteKeepsAlbumNamedMusic(t *testing.T) {
	base := t.TempDir()
	lossless := filepath.Join(base, "_lossless")
	lossy := filepath.Join(base, "_lossy_opus")
	playlists := filepath.Join(base, "_playlists")
	mobile := filepath.Join(base, "_mobileplaylists")
	writeTestFile(t, filepath.Join(lossless, "Artist", "Music", "01 Song.flac"))

	m := Mapping{
		SrcAudioRoot: lossless,
		DstAudioRoot: lossy,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	got := m.rewrite("../_lossless/Artist/Music/01 Song.flac", playlists, mobile)
	const want = "../_lossy_opus/Artist/Music/01 Song.opus"
	if got != want {
		t.Fatalf("album named Music = %q, want %q", got, want)
	}
}

func TestLocateDoesNotMatchBareFilenameAtRoot(t *testing.T) {
	base := t.TempDir()
	lossless := filepath.Join(base, "_lossless")
	lossy := filepath.Join(base, "_lossy_opus")
	playlists := filepath.Join(base, "_playlists")
	mobile := filepath.Join(base, "_mobileplaylists")
	writeTestFile(t, filepath.Join(lossless, "01 Intro.flac")) // same name, unrelated place

	m := Mapping{
		SrcAudioRoot: lossless,
		DstAudioRoot: lossy,
		SrcExts:      []string{".flac", ".m4a"},
		DstExts:      []string{".opus"},
	}

	// A stale foreign path whose own folder is gone must not grab the
	// root-level file just because the filename matches.
	got := m.rewrite("/stale/Device/Concert/01 Intro.flac", playlists, mobile)
	if got == "../_lossy_opus/01 Intro.opus" {
		t.Fatalf("stale entry matched an unrelated root file: %q", got)
	}
}
