package transcode

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"flacsync/internal/media"
)

// LossySource reports whether path is a non-FLAC file whose audio codec is
// known not to be lossless, returning the codec name for the message. It is
// what keeps an AAC file that happens to share the .m4a extension with ALAC
// from being re-encoded into another lossy generation.
//
// Probing failures fail open: a missing ffprobe or an unreadable header must
// never stop a conversion by itself.
func LossySource(ctx context.Context, ffmpegPath, path string) (string, bool) {
	if media.IsFLAC(path) {
		return "", false
	}
	codec, err := ProbeCodec(ctx, ffmpegPath, path)
	if err != nil || IsLosslessCodec(codec) {
		return "", false
	}
	return codec, true
}

// ProbeCodec returns the codec name ffprobe reports for the first audio
// stream of path.
func ProbeCodec(ctx context.Context, ffmpegPath, path string) (string, error) {
	cmd := exec.CommandContext(ctx, ffprobePath(ffmpegPath),
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name",
		"-of", "default=nw=1:nk=1",
		path,
	)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	hideWindow(cmd)

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("probe %s: %w: %s", filepath.Base(path), err, lastLines(stderr.String(), 2))
	}

	codec := strings.TrimSpace(out.String())
	if codec == "" {
		return "", fmt.Errorf("probe %s: no audio stream found", filepath.Base(path))
	}
	return codec, nil
}

// IsLosslessCodec reports whether an ffprobe codec name is known to carry
// lossless audio. The list is deliberately an allow-list: anything not
// recognised is left alone and logged rather than risking a lossy-to-lossy
// re-encode, so a new source format needs its codec added here too.
//
// WavPack's hybrid (lossy) mode reports the same "wavpack" name as its
// lossless mode, so that is the one lossy source this cannot catch.
func IsLosslessCodec(codec string) bool {
	codec = strings.ToLower(strings.TrimSpace(codec))
	if strings.HasPrefix(codec, "pcm_") {
		return true // WAV and AIFF
	}
	switch codec {
	case "alac", "flac", "wavpack", "tta", "ape":
		return true
	default:
		return false
	}
}

// ffprobePath finds ffprobe for the configured ffmpeg: beside an absolute
// ffmpeg binary when there is one, otherwise on PATH, which is where packaged
// ffmpeg normally puts it.
func ffprobePath(ffmpegPath string) string {
	p := binOr(ffmpegPath, "ffmpeg")
	dir, base := filepath.Split(p)
	if dir == "" {
		return "ffprobe"
	}
	beside := filepath.Join(dir, "ffprobe"+filepath.Ext(base))
	if _, err := os.Stat(beside); err == nil {
		return beside
	}
	return "ffprobe"
}
