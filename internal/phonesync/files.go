package phonesync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"flacsync/internal/media"
	"flacsync/internal/paths"
)

// syncFiles keeps the lyrics files beside a track the same on both sides.
func (s *Syncer) syncFiles(src, opus string, t *track) error {
	agreed := maps.Clone(t.Files)
	if agreed == nil {
		agreed = make(map[string]string)
	}
	var errs []error
	for _, ext := range media.LyricExts {
		base, err := s.syncFile(withExt(src, ext), withExt(opus, ext), agreed[ext])
		if err != nil {
			errs = append(errs, err)
		}
		if base == "" {
			delete(agreed, ext)
		} else {
			agreed[ext] = base
		}
	}
	t.Files = agreed
	return errors.Join(errs...)
}

// syncFile brings one companion file and its mirror copy together. base is the
// hash of what both sides last agreed on, "" if never, and the new one is
// returned. It works on any pair of files, so other kinds of companion (artist
// images, say) can use it too.
//
// The library copy is never removed. A mirror copy missing from the phone is
// put back, like a missing Opus file.
func (s *Syncer) syncFile(srcFile, mirFile, base string) (string, error) {
	ours, haveOurs, err := readOptional(srcFile)
	if err != nil {
		return base, err
	}
	theirs, haveTheirs, err := readOptional(mirFile)
	if err != nil {
		return base, err
	}

	switch {
	case !haveOurs && !haveTheirs:
		return "", nil

	case haveOurs && !haveTheirs:
		if err := writeFile(mirFile, ours); err != nil {
			return base, err
		}
		return hashOf(ours), nil

	case !haveOurs:
		if base != "" && hashOf(theirs) == base {
			return "", s.removeMirrored(mirFile) // removed on the PC
		}

	case bytes.Equal(ours, theirs):
		return hashOf(ours), nil

	default:
		takePhone := modTime(mirFile).After(modTime(srcFile))
		switch base {
		case hashOf(ours):
			takePhone = true
		case hashOf(theirs):
			takePhone = false
		}
		if !takePhone {
			if err := s.backup(filepath.Base(mirFile), theirs); err != nil {
				return base, err
			}
			if err := writeFile(mirFile, ours); err != nil {
				return base, err
			}
			return hashOf(ours), nil
		}
	}

	// The phone's copy goes into the library.
	if !s.write.Load() {
		return base, nil
	}
	if haveOurs {
		if err := s.backup(filepath.Base(srcFile), ours); err != nil {
			return base, err
		}
	}
	if err := writeFile(srcFile, theirs); err != nil {
		return base, err
	}
	s.logger.Printf("phone sync: copied %s into the library", srcFile)
	return hashOf(theirs), nil
}

// An artist picture belongs to a folder, not a track. It is copied into the
// mirror once the mirror folder holds music, and leaves it when neither the
// mirror folder nor the library folder does. In between - a conversion or a
// prune still to come - it is left alone. The agreed hash is remembered under
// the mirror picture's path, which no track can have.
type pictureAction int

const (
	pictureWait pictureAction = iota
	pictureSync
	pictureRemove
)

func pictureState(src, mir string) pictureAction {
	library := paths.HasFile(filepath.Dir(src), media.IsLossless)
	mirror := paths.HasFile(filepath.Dir(mir), media.IsOpus)
	switch {
	case library && mirror && media.IsPicture(mir):
		return pictureSync
	case !library && !mirror:
		return pictureRemove
	}
	return pictureWait
}

// PictureChanged reports whether SyncPicture may have something to do.
func (s *Syncer) PictureChanged(src, mir string) bool {
	if s == nil {
		return false
	}
	t, known := s.get(mir)
	switch pictureState(src, mir) {
	case pictureRemove:
		return known || paths.Exists(mir)
	case pictureWait:
		return false
	}
	ours, haveOurs, err := readOptional(src)
	if err != nil {
		return true // let the job report it
	}
	theirs, haveTheirs, err := readOptional(mir)
	if err != nil {
		return true
	}
	if !haveOurs && !haveTheirs {
		return known
	}
	return !haveOurs || !haveTheirs || !bytes.Equal(ours, theirs) || t.Files[""] != hashOf(ours)
}

// SyncPicture brings an artist picture and its mirror copy together. It locks
// the picture itself.
func (s *Syncer) SyncPicture(src, mir string) error {
	if s == nil {
		return nil
	}
	defer s.Lock(mir)()

	t, _ := s.get(mir)
	base := t.Files[""]
	var err error
	switch pictureState(src, mir) {
	case pictureWait:
		return nil
	case pictureRemove:
		if err = s.removeMirrored(mir); err == nil || os.IsNotExist(err) {
			base, err = "", nil
		}
	default:
		base, err = s.syncFile(src, mir, base)
	}

	if base == "" {
		s.forget(mir)
	} else {
		s.put(mir, track{Files: map[string]string{"": base}})
	}
	return err
}

// removeMirrored deletes a mirror-side companion file, keeping a copy.
func (s *Syncer) removeMirrored(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := s.backup(filepath.Base(path), data); err != nil {
		return err
	}
	return os.Remove(path)
}

func readOptional(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}

func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	defer os.Remove(tmp) // gone already once renamed
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
