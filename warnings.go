package main

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"time"

	"flacsync/internal/state"
)

// warningsTemplate renders the click-through report as a plain HTML table: no
// scripts, readable from a file:// URL, and legible in light and dark browser
// themes.
var warningsTemplate = template.Must(template.New("warnings").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>flacsync warnings</title>
<style>
  :root { color-scheme: light dark; }
  body { margin: 2rem auto; max-width: 72rem; padding: 0 1rem; font: 14px/1.5 system-ui, sans-serif; }
  h1 { font-size: 1.3rem; margin: 0 0 .25rem; }
  p.meta { opacity: .7; margin: 0 0 1.25rem; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .5rem .6rem; border-bottom: 1px solid color-mix(in srgb, currentColor 18%, transparent); vertical-align: top; }
  th { position: sticky; top: 0; background: Canvas; }
  code { font: 12px/1.4 ui-monospace, SFMono-Regular, Consolas, monospace; word-break: break-all; }
  td.when { white-space: nowrap; opacity: .75; }
  p.none { opacity: .7; }
</style>
</head>
<body>
<h1>flacsync warnings</h1>
<p class="meta">{{.Summary}} &middot; generated {{.Generated}}</p>
{{if .Warnings}}<table>
<thead><tr><th>File</th><th>Warning</th><th>When</th></tr></thead>
<tbody>
{{range .Warnings}}<tr><td><code>{{.Path}}</code></td><td>{{.Message}}</td><td class="when">{{.When}}</td></tr>
{{end}}</tbody>
</table>{{else}}<p class="none">Nothing to report.</p>{{end}}
</body>
</html>
`))

type warningsPage struct {
	Summary   string
	Generated string
	Warnings  []warningsRow
}

type warningsRow struct {
	Path    string
	Message string
	When    string
}

// ShowWarnings writes the report beside config.json and opens it in the
// browser. The tray calls it on its own goroutine.
func (a *App) ShowWarnings() {
	path, err := a.writeWarnings()
	if err != nil {
		a.logger.Printf("warnings: %v", err)
		return
	}
	if err := openInBrowser(path); err != nil {
		a.logger.Printf("warnings: open %s: %v", path, err)
	}
}

// writeWarnings regenerates warnings.html next to config.json and returns
// its path, so the browser always opens a current report.
func (a *App) writeWarnings() (string, error) {
	a.mu.Lock()
	cfgPath := a.cfgPath
	a.mu.Unlock()

	if cfgPath == "" {
		return "", errors.New("no config path to write the report next to")
	}
	path := filepath.Join(filepath.Dir(cfgPath), "warnings.html")
	if err := writeWarningsReport(path, a.st.Warnings(), time.Now()); err != nil {
		return "", err
	}
	return path, nil
}

// writeWarningsReport renders warnings to path atomically, next to
// config.json, so the browser always opens a complete file.
func writeWarningsReport(path string, warnings []state.Warning, now time.Time) error {
	page := warningsPage{
		Summary:   "no warnings",
		Generated: now.Format("2006-01-02 15:04:05"),
	}
	switch len(warnings) {
	case 0:
	case 1:
		page.Summary = "1 warning"
	default:
		page.Summary = fmt.Sprintf("%d warnings", len(warnings))
	}
	for _, w := range warnings {
		page.Warnings = append(page.Warnings, warningsRow{
			Path:    w.Path,
			Message: w.Message,
			When:    w.When.Format("2006-01-02 15:04:05"),
		})
	}

	var buf bytes.Buffer
	if err := warningsTemplate.Execute(&buf, page); err != nil {
		return fmt.Errorf("render report: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create report dir: %w", err)
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replace report: %w", err)
	}
	return nil
}
