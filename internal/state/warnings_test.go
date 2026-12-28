package state

import "testing"

func TestWarningsDedupeAndSort(t *testing.T) {
	s := New()

	s.Warn(WarnLibrary, "a.m4a", "aac is not lossless")
	s.Warn(WarnLibrary, "b.wav", "adpcm_ms is not lossless")
	s.Warn(WarnLibrary, "a.m4a", "aac is not lossless") // duplicate

	if got := len(s.Warnings()); got != 2 {
		t.Fatalf("Warnings() count = %d, want 2", got)
	}

	// Newest first: the refreshed a.m4a entry should lead.
	if got := s.Warnings()[0].Path; got != "a.m4a" {
		t.Fatalf("Warnings()[0].Path = %q, want a.m4a", got)
	}
}

func TestWarningsClearPathAndSource(t *testing.T) {
	s := New()
	s.Warn(WarnLibrary, "a.m4a", "aac is not lossless")
	s.Warn(WarnJob, "a.m4a", "boom")
	s.Warn(WarnJob, "b.flac", "boom")

	s.ClearPath("a.m4a")
	if got := len(s.Warnings()); got != 1 || s.Warnings()[0].Path != "b.flac" {
		t.Fatalf("after ClearPath: %+v", s.Warnings())
	}

	s.ClearSource(WarnLibrary)
	if got := len(s.Warnings()); got != 1 {
		t.Fatalf("after ClearSource(library): count = %d, want 1", got)
	}
	s.ClearSource(WarnJob)
	if got := len(s.Warnings()); got != 0 {
		t.Fatalf("after ClearSource(job): count = %d, want 0", got)
	}
}
