// Package playlist translates M3U playlists between the lossless and lossy
// libraries and implements the loop prevention that keeps a bidirectional
// sync from ping-ponging forever.
//
// The rule is simple: every time we write a playlist we remember the SHA256 of
// the bytes we wrote. When the watcher later reports a change to that file we
// hash it again; if the hash matches what we wrote, the event is our own echo
// and is dropped. Anything else is a real edit and gets translated.
package playlist

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Exts are the playlist file extensions the engine handles.
var Exts = []string{".m3u", ".m3u8"}

// IsPlaylist reports whether path is a playlist the engine should sync. A
// Syncthing conflict copy is not: translating one would turn it into an extra
// playlist on both sides. It is left where it is for the user to look at.
func IsPlaylist(path string) bool {
	if strings.Contains(strings.ToLower(filepath.Base(path)), ".sync-conflict-") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range Exts {
		if ext == e {
			return true
		}
	}
	return false
}

// HashStore records the content hash of every playlist the engine has written
// or consumed. It is safe for concurrent use.
type HashStore struct {
	mu   sync.Mutex
	sums map[string]string
}

// NewHashStore returns an empty store.
func NewHashStore() *HashStore {
	return &HashStore{sums: make(map[string]string)}
}

// Remember stores the hash associated with path.
func (h *HashStore) Remember(path, sum string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sums[filepath.Clean(path)] = sum
}

// Matches reports whether sum is the hash we last saw for path, i.e. whether
// this change is our own echo.
func (h *HashStore) Matches(path, sum string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	known, ok := h.sums[filepath.Clean(path)]
	return ok && known == sum
}

// Forget drops the record for path, e.g. after it is deleted.
func (h *HashStore) Forget(path string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.sums, filepath.Clean(path))
}

// HashBytes returns the hex SHA256 of b.
func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// HashFile returns the hex SHA256 of a file's contents.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// Mapping describes how the media entries inside a playlist must be
// rewritten: from one audio library to its paired one, swapping any of the
// source extensions for one of the destination extensions. These two folders
// are the only ones an entry is ever translated between.
type Mapping struct {
	SrcAudioRoot string   // e.g. /music/_lossless
	DstAudioRoot string   // e.g. /music/_lossy_opus
	SrcExts      []string // e.g. [".flac", ".m4a"]
	DstExts      []string // e.g. [".opus"]
	// KeepSpelling leaves a destination playlist untouched when it already
	// names the same files, however it writes their paths. Set for the phone's
	// copy, which its player may rewrite in a style of its own.
	KeepSpelling bool
}

// Invert returns the mapping for the opposite direction.
func (m Mapping) Invert() Mapping {
	return Mapping{
		SrcAudioRoot: m.DstAudioRoot,
		DstAudioRoot: m.SrcAudioRoot,
		SrcExts:      m.DstExts,
		DstExts:      m.SrcExts,
	}
}

// Translate reads the playlist at src, rewrites every media entry so it points
// at the mirrored library, and writes the result to dst.
//
// Comments and #EXTINF directives are preserved verbatim. Entries are emitted
// relative to dst's own directory with forward slashes, which is what phone
// players expect. A URL, or a path that cannot be placed, is copied through
// unchanged rather than dropped.
//
// The written bytes and the source bytes are both recorded in store, so
// neither side's watcher will treat the result as a new user edit.
func Translate(src, dst string, m Mapping, store *HashStore) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read playlist %s: %w", src, err)
	}

	srcDir := filepath.Dir(src)
	dstDir := filepath.Dir(dst)

	var out bytes.Buffer
	for _, line := range splitLines(string(raw)) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			out.WriteString(trimmed)
			out.WriteByte('\n')
			continue
		}
		out.WriteString(m.rewrite(trimmed, srcDir, dstDir))
		out.WriteByte('\n')
	}
	data := out.Bytes()

	// Writing a playlist that has nothing new to say still changes it in
	// Syncthing's eyes, and can collide with an edit on the other device that
	// has not arrived yet.
	if old, err := os.ReadFile(dst); err == nil && m.upToDate(old, data, dstDir) {
		store.Remember(dst, HashBytes(old))
		store.Remember(src, HashBytes(raw))
		return nil
	}

	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return fmt.Errorf("create playlist dir %s: %w", dstDir, err)
	}

	// Stage through .tmp so the other side never sees a half-written playlist
	// (and so our own watcher ignores the intermediate file).
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write playlist %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replace playlist %s: %w", dst, err)
	}

	store.Remember(dst, HashBytes(data))
	store.Remember(src, HashBytes(raw))
	return nil
}

// upToDate reports whether the playlist already at the destination, old, needs
// no rewrite to say what fresh says. dir is the destination's folder.
func (m Mapping) upToDate(old, fresh []byte, dir string) bool {
	if bytes.Equal(old, fresh) {
		return true
	}
	if !m.KeepSpelling {
		return false
	}

	a, b := splitLines(string(old)), splitLines(string(fresh))
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := strings.TrimSpace(a[i]), strings.TrimSpace(b[i])
		if x == y {
			continue
		}
		if x == "" || y == "" || x[0] == '#' || y[0] == '#' || m.location(x, dir) != m.location(y, dir) {
			return false
		}
	}
	return true
}

// location is the file an entry literally names, with no extension repair: a
// stale name must count as a difference so that it gets rewritten.
func (m Mapping) location(entry, dir string) string {
	if strings.Contains(entry, "://") {
		return entry
	}
	local := filepath.Clean(fromAnySlash(entry))
	for _, c := range m.candidates(local, dir) {
		if exists(c) {
			return c
		}
	}
	if named, ok := m.named(local, dir); ok {
		return named
	}
	return local
}

// rewrite maps a single playlist entry. An entry changes library only when it
// names a file in the library being translated from, and then only to that
// file's twin: same folders, same name. Anything else still names the same file
// afterwards, written relative to the new playlist. Folders are never dropped
// from a path to find a look-alike song somewhere else.
func (m Mapping) rewrite(entry, srcDir, dstDir string) string {
	if strings.Contains(entry, "://") {
		return entry // stream URL, nothing to map
	}

	local := filepath.Clean(fromAnySlash(entry))

	file, ok := m.find(local, srcDir)
	if !ok {
		// Nothing on disk, so go by what the path says: a track may simply not
		// have synced yet.
		if file, ok = m.named(local, srcDir); !ok {
			return filepath.ToSlash(local)
		}
	}

	if rel, err := relUnder(filepath.Clean(m.SrcAudioRoot), file); err == nil && hasAnyExt(rel, m.SrcExts) {
		file = filepath.Join(filepath.Clean(m.DstAudioRoot), m.targetName(rel))
	}
	if out, err := filepath.Rel(dstDir, file); err == nil {
		file = out
	}
	return filepath.ToSlash(file)
}

// find returns the file on disk that an entry names. An exact match wins. An
// entry carrying one of the engine's own extensions may also be repaired to a
// sibling in the same folder, because older translations could leave a
// playlist saying .opus where only the .m4a exists. Other extensions, an .mp3
// say, are never ours to change.
func (m Mapping) find(local, srcDir string) (string, bool) {
	candidates := m.candidates(local, srcDir)
	for _, c := range candidates {
		if exists(c) {
			return c, true
		}
	}
	if hasAnyExt(local, m.SrcExts) || hasAnyExt(local, m.DstExts) {
		for _, c := range candidates {
			if twin, ok := m.existingTwin(c); ok {
				return twin, true
			}
		}
	}
	return "", false
}

// candidates lists the places an entry could mean, most literal first: the
// path itself, or relative to the playlist, the folder holding the libraries,
// or the source library - the last two being forms several mobile players
// write. Paths from another device are added by deviceCandidates.
func (m Mapping) candidates(local, srcDir string) []string {
	var out []string
	switch {
	case filepath.IsAbs(local):
		out = append(out, local)
	case climbs(local):
		return []string{filepath.Join(srcDir, local)}
	default:
		out = append(out,
			filepath.Join(srcDir, local),
			filepath.Join(filepath.Dir(m.SrcAudioRoot), local),
			filepath.Join(m.SrcAudioRoot, local))
	}
	return append(out, m.deviceCandidates(local)...)
}

// deviceCandidates reads a path written on another machine, such as
// primary/Music/_lossy_opus/... or /sdcard/Music/.... A managed folder name in
// it says exactly which library is meant. Without one, what follows "Music" is
// read as relative to the folder holding the libraries, or else to the source
// library for a device whose Music folder is that library.
func (m Mapping) deviceCandidates(local string) []string {
	if climbs(local) {
		return nil
	}
	parts := strings.Split(filepath.ToSlash(local), "/")
	if !fromDevice(parts) {
		return nil
	}

	for i := 0; i+1 < len(parts); i++ {
		for _, root := range []string{m.SrcAudioRoot, m.DstAudioRoot} {
			if strings.EqualFold(parts[i], filepath.Base(root)) {
				return []string{filepath.Join(root, filepath.Join(parts[i+1:]...))}
			}
		}
	}
	for i := 0; i+1 < len(parts); i++ {
		if strings.EqualFold(parts[i], "music") {
			rest := filepath.Join(parts[i+1:]...)
			return []string{
				filepath.Join(filepath.Dir(m.SrcAudioRoot), rest),
				filepath.Join(m.SrcAudioRoot, rest),
			}
		}
	}
	return nil
}

// fromDevice reports whether a path starts the way another machine writes
// one: rooted, a drive letter, Android's "primary" or SD card ID, or "Music".
// It keeps an artist or album folder called Music from being mistaken for a
// device's music folder.
func fromDevice(parts []string) bool {
	head := parts[0]
	switch {
	case head == "": // rooted, including UNC
		return true
	case len(head) == 2 && head[1] == ':' && isLetter(head[0]):
		return true
	case strings.EqualFold(head, "primary"), strings.EqualFold(head, "music"):
		return true
	default:
		return sdCardID.MatchString(head)
	}
}

var sdCardID = regexp.MustCompile(`^[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}$`)

// named says where a missing file would be, when the path makes that plain.
func (m Mapping) named(local, srcDir string) (string, bool) {
	if climbs(local) {
		return filepath.Join(srcDir, local), true
	}
	if device := m.deviceCandidates(local); len(device) > 0 {
		return device[0], true
	}
	head, _, _ := strings.Cut(filepath.ToSlash(local), "/")
	for _, root := range []string{m.SrcAudioRoot, m.DstAudioRoot} {
		if strings.EqualFold(head, filepath.Base(root)) {
			return filepath.Join(filepath.Dir(m.SrcAudioRoot), local), true
		}
	}
	return "", false
}

// climbs reports whether a path starts by leaving its own directory.
func climbs(p string) bool {
	return p == ".." || strings.HasPrefix(p, ".."+string(filepath.Separator))
}

// existingTwin finds the same file name with another audio extension beside a
// missing entry. Only the mapping's own extensions are considered, so a
// random neighbour is never picked up.
func (m Mapping) existingTwin(p string) (string, bool) {
	stem := strings.TrimSuffix(p, filepath.Ext(p))
	seen := make(map[string]bool, len(m.SrcExts)+len(m.DstExts))
	for _, ext := range append(append([]string(nil), m.SrcExts...), m.DstExts...) {
		if ext == "" || seen[strings.ToLower(ext)] {
			continue
		}
		seen[strings.ToLower(ext)] = true

		candidate := stem + ext
		if strings.EqualFold(candidate, p) {
			continue
		}
		if exists(candidate) {
			return candidate, true
		}
	}
	return "", false
}

// fromAnySlash converts an entry to the host's path syntax. A backslash is a
// legal character in a Unix filename, so it is only treated as a separator
// when the entry looks like a Windows path: a drive letter, a UNC prefix, or
// backslashes with no forward slash anywhere. Desktop players on Windows write
// these, and the engine may well be running on Linux.
func fromAnySlash(entry string) string {
	if looksLikeWindowsPath(entry) {
		entry = strings.ReplaceAll(entry, `\`, "/")
	}
	return filepath.FromSlash(entry)
}

func looksLikeWindowsPath(entry string) bool {
	if !strings.Contains(entry, `\`) {
		return false
	}
	if strings.HasPrefix(entry, `\\`) { // UNC share
		return true
	}
	if len(entry) > 2 && entry[1] == ':' && isLetter(entry[0]) {
		return true
	}
	return !strings.Contains(entry, "/")
}

func isLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// targetName turns a located source-relative path into the relative name of
// its twin. It is the first destination extension, except when going back to
// the desktop: there several lossless formats share one Opus twin, so the
// twin that really exists on disk wins.
func (m Mapping) targetName(rel string) string {
	if !hasAnyExt(rel, m.SrcExts) || len(m.DstExts) == 0 {
		return rel
	}
	if len(m.DstExts) == 1 {
		return replaceExt(rel, m.DstExts[0])
	}

	stem := strings.TrimSuffix(rel, filepath.Ext(rel))
	for _, ext := range m.DstExts {
		if exists(filepath.Join(m.DstAudioRoot, stem+ext)) {
			return stem + ext
		}
	}
	return replaceExt(rel, m.DstExts[0])
}

// hasAnyExt reports whether p ends in one of exts, ignoring case.
func hasAnyExt(p string, exts []string) bool {
	ext := filepath.Ext(p)
	for _, e := range exts {
		if strings.EqualFold(ext, e) {
			return true
		}
	}
	return false
}

func replaceExt(p, ext string) string {
	old := filepath.Ext(p)
	if old == "" || ext == "" {
		return p
	}
	return strings.TrimSuffix(p, old) + ext
}

func relUnder(root, p string) (string, error) {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside %s", p, root)
	}
	return rel, nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// splitLines normalises CRLF and drops a single trailing blank line.
func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimPrefix(s, "\ufeff") // strip UTF-8 BOM
	lines := strings.Split(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}
