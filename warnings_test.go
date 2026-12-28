package main

import (
	"bytes"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"flacsync/internal/state"
)

func TestWriteWarningsReportEscapesContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "warnings.html")
	warnings := []state.Warning{
		{Path: `C:\music\<bad>&"song".m4a`, Message: "aac <not> lossless", When: time.Now()},
	}

	if err := writeWarningsReport(path, warnings, time.Now()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Contains(raw, []byte("<bad>")) || bytes.Contains(raw, []byte("aac <not>")) {
		t.Fatalf("report contains unescaped content:\n%s", raw)
	}
	if !bytes.Contains(raw, []byte("&lt;bad&gt;")) {
		t.Fatalf("report is missing the escaped path:\n%s", raw)
	}
	if !bytes.Contains(raw, []byte("1 warning")) {
		t.Fatal("report is missing the summary")
	}
}

func TestWriteWarningsReportEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "warnings.html")
	if err := writeWarningsReport(path, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("Nothing to report")) {
		t.Fatal("empty report is missing its placeholder")
	}
}

func TestAppWriteWarningsUsesConfigDir(t *testing.T) {
	dir := t.TempDir()
	app := &App{
		cfgPath: filepath.Join(dir, "config.json"),
		st:      state.New(),
		logger:  log.New(io.Discard, "", 0),
	}
	app.st.Warn(state.WarnLibrary, `C:\music\song.m4a`, "aac is not lossless")

	path, err := app.writeWarnings()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "warnings.html"); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("aac is not lossless")) || !bytes.Contains(raw, []byte("1 warning")) {
		t.Fatalf("report is missing the warning:\n%s", raw)
	}
}
