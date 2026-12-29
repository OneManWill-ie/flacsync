// Package scanner implements the boot-time diff between the two libraries.
// It is also re-run on demand from the tray, and after a settings change.
package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"flacsync/internal/config"
	"flacsync/internal/job"
	"flacsync/internal/media"
	"flacsync/internal/paths"
	"flacsync/internal/phonesync"
	"flacsync/internal/playlist"
	"flacsync/internal/transcode"
)

// skew is the slack allowed when comparing modification times across the two
// playlist folders. Syncthing does not preserve sub-second timestamps on every
// filesystem, so an exact comparison would flap.
const skew = 2 * time.Second

// Stats summarises what a scan found.
type Stats struct {
	Converts  int
	Deletes   int
	Playlists int
	Syncs     int // tracks to check for phone edits
}

// Skipped is a file that looks like a lossless source by extension but does
// not hold lossless audio, so the engine leaves it alone.
type Skipped struct {
	Path  string
	Codec string
}

// Result is the work a scan produced.
type Result struct {
	Jobs []job.Job
	// Skipped lists non-lossless files found in the lossless library. They
	// are deliberately not converted.
	Skipped []Skipped
	Stats   Stats
}

// Scan walks all four roots and returns the jobs needed to bring the mirror
// back in line with the source.
func Scan(ctx context.Context, cfg config.Config, phone *phonesync.Syncer) (Result, error) {
	if err := cfg.Validate(); err != nil {
		return Result{}, err
	}

	var res Result

	audio, skipped, err := scanAudio(ctx, cfg, phone, &res.Stats)
	if err != nil {
		return res, err
	}
	res.Jobs = append(res.Jobs, audio...)
	res.Skipped = skipped

	pictures, err := scanPictures(cfg, phone, &res.Stats)
	if err != nil {
		return res, err
	}
	res.Jobs = append(res.Jobs, pictures...)

	lists, err := scanPlaylists(cfg, &res.Stats)
	if err != nil {
		return res, err
	}
	res.Jobs = append(res.Jobs, lists...)

	return res, nil
}

// scanAudio compares _lossless against _lossy_opus in both directions:
// missing or stale .opus files are queued for conversion, and orphaned .opus
// files whose source is gone are queued for pruning. Files that merely have a
// lossless extension but hold lossy audio are reported instead, never
// converted.
func scanAudio(ctx context.Context, cfg config.Config, phone *phonesync.Syncer, stats *Stats) ([]job.Job, []Skipped, error) {
	var jobs []job.Job
	var skipped []Skipped

	err := paths.WalkFiles(cfg.LosslessDir, func(p string, d fs.DirEntry) error {
		if !media.IsLossless(p) {
			return nil
		}
		// When two formats own the same twin, only the preferred one is
		// worth converting.
		if media.PreferredSource(cfg.LosslessDir, p) != p {
			return nil
		}
		dst, err := media.OpusPath(cfg.LosslessDir, cfg.LossyDir, p)
		if err != nil {
			return nil
		}

		src, err := d.Info()
		if err != nil {
			return nil
		}
		out, err := os.Stat(dst)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// never converted
		case err != nil:
			return nil
		case phone.Stale(p, dst, src.ModTime(), out.ModTime()):
			// source re-tagged or replaced since the last conversion
		default:
			if phone.Changed(p, dst) {
				jobs = append(jobs, job.Job{Kind: job.Sync, Src: p, Dst: dst, Root: cfg.LossyDir})
				stats.Syncs++
			}
			return nil
		}

		if codec, ok := transcode.LossySource(ctx, cfg.FFmpegPath, p); ok {
			skipped = append(skipped, Skipped{Path: p, Codec: codec})
			return nil
		}

		jobs = append(jobs, job.Job{Kind: job.Convert, Src: p, Dst: dst, Root: cfg.LossyDir})
		stats.Converts++
		return nil
	})
	if err != nil {
		return jobs, skipped, err
	}

	err = paths.WalkFiles(cfg.LossyDir, func(p string, d fs.DirEntry) error {
		if !media.IsOpus(p) {
			return nil
		}
		if _, ok := media.SourcePath(cfg.LosslessDir, cfg.LossyDir, p); ok {
			return nil
		}
		// A conflict copy may hold phone edits; take them out before it goes.
		if original, ok := paths.ConflictOriginal(p); ok {
			if src, ok := media.SourcePath(cfg.LosslessDir, cfg.LossyDir, original); ok && phone != nil {
				jobs = append(jobs, job.Job{Kind: job.Salvage, Src: src, Dst: p, Root: cfg.LossyDir})
				stats.Syncs++
				return nil
			}
		}
		jobs = append(jobs, job.Job{Kind: job.Delete, Dst: p, Root: cfg.LossyDir})
		stats.Deletes++
		return nil
	})

	return jobs, skipped, err
}

// scanPictures queues the artist pictures, on either side, that are not yet in
// step with their counterpart.
func scanPictures(cfg config.Config, phone *phonesync.Syncer, stats *Stats) ([]job.Job, error) {
	var jobs []job.Job
	seen := make(map[string]bool)

	for _, root := range []string{cfg.LosslessDir, cfg.LossyDir} {
		err := paths.WalkFiles(root, func(p string, _ fs.DirEntry) error {
			if !media.IsPicture(p) {
				return nil
			}
			rel, err := paths.Rel(root, p)
			if err != nil || seen[strings.ToLower(rel)] {
				return nil
			}
			seen[strings.ToLower(rel)] = true

			src := filepath.Join(cfg.LosslessDir, rel)
			dst := filepath.Join(cfg.LossyDir, rel)
			if phone.PictureChanged(src, dst) {
				jobs = append(jobs, job.Job{Kind: job.Picture, Src: src, Dst: dst, Root: cfg.LossyDir})
				stats.Syncs++
			}
			return nil
		})
		if err != nil {
			return jobs, err
		}
	}
	return jobs, nil
}

// scanPlaylists diffs the two playlist folders in both directions. Whichever
// copy is newer wins; a playlist that exists on only one side is copied to the
// other, which is how a playlist created on the phone reaches the desktop.
//
// Deletions are deliberately not propagated here. At boot there is no way to
// tell "the user deleted this on the phone" apart from "this has not synced
// yet", and guessing wrong destroys data. Live deletions seen by the watcher
// are unambiguous and do propagate.
func scanPlaylists(cfg config.Config, stats *Stats) ([]job.Job, error) {
	desktop, err := listPlaylists(cfg.PlaylistsDir)
	if err != nil {
		return nil, err
	}
	mobile, err := listPlaylists(cfg.MobilePlaylistsDir)
	if err != nil {
		return nil, err
	}

	var jobs []job.Job

	for rel, left := range desktop {
		right, ok := mobile[rel]
		if ok && !left.ModTime().After(right.ModTime().Add(skew)) {
			continue
		}
		jobs = append(jobs, job.Job{
			Kind:      job.Translate,
			Src:       filepath.Join(cfg.PlaylistsDir, rel),
			Dst:       filepath.Join(cfg.MobilePlaylistsDir, rel),
			Root:      cfg.MobilePlaylistsDir,
			Direction: job.ToMobile,
		})
		stats.Playlists++
	}

	for rel, right := range mobile {
		left, ok := desktop[rel]
		if ok && !right.ModTime().After(left.ModTime().Add(skew)) {
			continue
		}
		jobs = append(jobs, job.Job{
			Kind:      job.Translate,
			Src:       filepath.Join(cfg.MobilePlaylistsDir, rel),
			Dst:       filepath.Join(cfg.PlaylistsDir, rel),
			Root:      cfg.PlaylistsDir,
			Direction: job.ToDesktop,
		})
		stats.Playlists++
	}

	return jobs, nil
}

// listPlaylists maps every playlist under root to its FileInfo, keyed by the
// path relative to root.
func listPlaylists(root string) (map[string]os.FileInfo, error) {
	found := make(map[string]os.FileInfo)

	err := paths.WalkFiles(root, func(p string, d fs.DirEntry) error {
		if !playlist.IsPlaylist(p) {
			return nil
		}
		rel, err := paths.Rel(root, p)
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		found[rel] = info
		return nil
	})

	return found, err
}
