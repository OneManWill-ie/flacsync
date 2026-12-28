package paths

import "testing"

func TestConflictOriginal(t *testing.T) {
	cases := map[string]string{
		"a/song.sync-conflict-20260101-120000-ABCDEFG.opus": "a/song.opus",
		"a/1.5 song.sync-conflict-20260101-120000.opus":     "a/1.5 song.opus",
		"a/song.opus":                   "",
		"a/my.sync-conflict-notes.opus": "",
	}
	for in, want := range cases {
		got, ok := ConflictOriginal(in)
		if got != want || ok != (want != "") {
			t.Errorf("ConflictOriginal(%q) = %q, %v", in, got, ok)
		}
	}
}
