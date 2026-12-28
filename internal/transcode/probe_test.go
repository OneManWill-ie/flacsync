package transcode

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsLosslessCodec(t *testing.T) {
	lossless := []string{"alac", "flac", "wavpack", "tta", "ape", "pcm_s16le", "pcm_s24be", "ALAC", " pcm_f32le "}
	for _, codec := range lossless {
		if !IsLosslessCodec(codec) {
			t.Errorf("IsLosslessCodec(%q) = false, want true", codec)
		}
	}

	lossy := []string{"aac", "mp3", "opus", "vorbis", "adpcm_ms", "ac3", "wmav2", ""}
	for _, codec := range lossy {
		if IsLosslessCodec(codec) {
			t.Errorf("IsLosslessCodec(%q) = true, want false", codec)
		}
	}
}

func TestFFprobePath(t *testing.T) {
	if got := ffprobePath("ffmpeg"); got != "ffprobe" {
		t.Fatalf("ffprobePath(bare) = %q, want ffprobe", got)
	}

	dir := t.TempDir()
	ffmpeg := filepath.Join(dir, "ffmpeg.exe")
	if err := os.WriteFile(ffmpeg, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// No ffprobe beside an absolute ffmpeg: fall back to PATH.
	if got := ffprobePath(ffmpeg); got != "ffprobe" {
		t.Fatalf("ffprobePath(absolute without sibling) = %q, want ffprobe", got)
	}

	probe := filepath.Join(dir, "ffprobe.exe")
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ffprobePath(ffmpeg); got != probe {
		t.Fatalf("ffprobePath(absolute with sibling) = %q, want %q", got, probe)
	}
}
