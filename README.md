# flacsync

A background Go service that mirrors a lossless audio library — FLAC, ALAC in
m4a, and the other formats ffmpeg can read — into a mobile-friendly Opus
library, keeps M3U playlists in sync in both directions, and stays out of the
way in the system tray.

Transport between desktop and phone is Syncthing's job. This program only cares
about the four folders Syncthing sees.

## Build

```sh
go mod tidy          # resolves the indirect dependencies
go build -o flacsync.exe .
```

For a Windows build without a console window:

```powershell
go build -ldflags "-H=windowsgui" -o flacsync.exe .
```

On Windows, `build.ps1` wraps the whole dance — it refuses to build over a
running instance (or kills it with `-Force`), rebuilds the icon only when
`logo.ico` changed, and passes the right flags:

```powershell
.\build.ps1              # tray build, no console window
.\build.ps1 -Console     # keep the console so -v logs are visible
.\build.ps1 -Release     # -trimpath -s -w, like the published archives
.\build.ps1 -Test -Run   # vet + test first, then launch the result
```

`build.cmd` is a double-clickable wrapper for the same script. `-Out` puts
the build somewhere other than `flacsync.exe`, which lets a new version be
built while the old one is still running.

The Windows executable includes the application icon. If `logo.ico` changes,
regenerate the Windows resource before building:

```powershell
windres '--preprocessor=gcc -E -xc -DRC_INVOKED' app.rc -O coff -o flacsync_windows_amd64.syso
go build -o flacsync.exe .
```

Requires Go 1.26+ and, on `PATH`:

- **`opusenc`** (from `opus-tools (https://opus-codec.org/downloads/)`) — required. Carries tags *and* embedded
  cover art into the Opus files. `"encoder": "auto"` refuses to run without it
  rather than quietly building an art-less mirror.
- **`ffmpeg`** — needed to decode non-FLAC sources (`m4a`/ALAC, AIFF, WAV, APE,
  WavPack, TTA). It can also encode (`"encoder": "ffmpeg"`), but that cannot
  embed cover art (see below), so it is an explicit choice only.

Platform packages needed by the tray and the folder picker, both of which use
cgo:

| Platform | Packages |
| --- | --- |
| Debian/Ubuntu | `libgtk-3-dev libayatana-appindicator3-dev` |
| Fedora | `gtk3-devel libappindicator-gtk3-devel` |
| macOS | Xcode command line tools |
| Windows | nothing (uses the Win32 API directly) |

On Windows, use `go build -ldflags "-H=windowsgui" -o flacsync.exe .` to
suppress the console window.

## Run

```sh
./flacsync              # tray mode
./flacsync -headless    # no tray, for a systemd user unit or launchd job
./flacsync -v           # log every filesystem event and job
./flacsync -config /path/to/config.json
./flacsync -log /path/to/flacsync.log
```

First launch has no folders configured, so the tray shows `Status: Needs setup`.
Open **Settings…** and pick the four directories; the engine restarts itself as
soon as they are saved.

Logs go to stderr, including pipes and `2>` redirects. Windows builds made
with `-H=windowsgui` have no stderr at all, so they write to `flacsync.log`
beside `config.json` automatically; `-log` selects a different file anywhere.
When no encoder is found the tray shows `Status: Encoder unavailable` and
nothing is queued; install opusenc and save the settings (or restart the app)
to retry. The tray also shows a `Warnings` item whenever there is something
to report; clicking it opens the report described under **Warnings** below.

### Start Automatically on Windows

To start flacsync when you sign in to Windows:

1. Press `Win + R`, enter `shell:startup`, and press Enter.
2. Create a shortcut in the folder that points to `flacsync.exe`.
3. In the shortcut properties, set **Start in** to the folder containing
  `flacsync.exe`.

For this project, the target can be:

```text
C:\Users\<username>\Documents\_misc\coding_projects\flacsync\flacsync.exe
```

No startup or boot arguments are required. To avoid a console window, build the
Windows executable with `-ldflags -H=windowsgui` as described above.

### config.json

Written to the per-user config directory (`~/.config/flacsync/config.json` on
Linux, `~/Library/Application Support/flacsync/` on macOS,
`%AppData%\flacsync\` on Windows).

```json
{
  "lossless_dir": "/music/_lossless",
  "lossy_dir": "/music/_lossy_opus",
  "playlists_dir": "/music/_playlists",
  "mobile_playlists_dir": "/music/_mobileplaylists",
  "bitrate": "192k",
  "workers": 4,
  "debounce_ms": 2000,
  "encoder": "auto",
  "ffmpeg_path": "ffmpeg",
  "opusenc_path": "opusenc",
  "cover_art": "auto",
  "phone_sync": false,
  "phone_tags": ["RATING", "TRANSLATEDTITLE", "LYRICS", "UNSYNCEDLYRICS",
                 "UNSYNCED LYRICS", "SYNCEDLYRICS", "SYNCED LYRICS"]
}
```

`workers` defaults to half the CPU count, leaving headroom for everything else
on the machine. `encoder` is `auto`, `ffmpeg` or `opusenc`; `auto` means
opusenc and errors if it is missing. `cover_art` is `auto`, `folder` or
`none`. `phone_sync` and `phone_tags` are described under **Phone edits**.

## Layout

```
main.go                    flags, signals, hands the main goroutine to the tray
app.go                     pipeline lifecycle, event routing, settings dialog
internal/config            config.json load/save/validate
internal/state             counters, pause flag, status channel  (Module A)
internal/tray              systray menu                          (Module B)
internal/scanner           boot-time diff of both libraries      (Module C)
internal/watcher           whole-tree watch + debounce            (Module D)
internal/worker            worker pool                           (Module E)
internal/playlist          M3U translation + SHA256 loop guard   (Module F)
internal/transcode         ffmpeg/opusenc command lines
internal/phonesync         phone edits back into the library
internal/tags              Vorbis comments: read Opus and FLAC, write FLAC
internal/media             lossless extensions -> Opus mapping
internal/paths             mirror path mapping, ignore rules
internal/job               the unit of work
internal/icon              embedded tray icon
```

## How it behaves

**Formats.** Anything with a lossless extension the engine knows — `.flac`,
`.m4a` (ALAC), `.aiff`, `.aif`, `.wav`, `.ape`, `.wv`, `.tta` — is treated as
a source. FLAC goes straight to opusenc; everything else is decoded to a
temporary FLAC with ffmpeg first, which carries the tags and the attached
picture across. If several formats own the same Opus twin (`song.flac` and
`song.m4a`), the earlier extension in that list wins, and deleting the loser
does not touch the mirror.

**Startup diff.** Walks all four roots. A source with no Opus twin, or one
newer than its twin, is queued for conversion. An Opus file whose source is
gone is deleted, and any directories that leaves empty are removed.

**Watching.** Every root is watched recursively; new subdirectories are picked
up as they appear, and the files already inside them are replayed (an album can
land all at once). Events are debounced for two seconds because editors and
Syncthing both emit a burst of writes per file. A folder that is renamed, moved
or deleted takes its mirrored files with it. On Windows one handle per root
covers the whole tree, so folders inside the libraries stay renamable while the
engine runs. If Windows reports that notifications were lost, the engine
rescans.

A change to a file that is being converted at that moment makes it convert
again when it finishes.

**Ignored files.** Anything ending in `.tmp` or `~`, plus `.syncthing.*`,
`~syncthing~*`, and the `.stfolder` / `.stversions` trees. Our own output is
staged through `.tmp` and renamed into place, so a half-written file is never
visible and never triggers work.

**Pausing.** Workers park in `sync.Cond.Wait` between jobs rather than polling.
The job in flight finishes; the queue is preserved.

**Warnings.** Problems worth a look — a lossy file wearing a lossless
extension, or a conversion that failed — are counted above the status line in
the tray. Clicking opens `warnings.html`, written beside `config.json`, in the
default browser: one row per problem with the file, the reason and the time.
A rescan replaces the skipped-source warnings with what it finds now, and a
file that converts clears its own.

**Phone edits.** A few things changed on the phone are carried back to the
lossless library: the tags listed in `phone_tags` (ratings, translated titles
and lyrics by default; add yours if your player saves lyrics under another
name) and lyrics files named like a track (`.lrc`, `.elrc`, `.txt`).

Writing into the library is **off** until **Copy phone edits to lossless** is
ticked in the tray (`phone_sync` in the config). While it is off the library is
only read, and edits wait in the mirror until it is turned on. Lyrics files
already in the library are copied to the mirror either way.

- Nothing in the lossless library is ever deleted. An Opus or lyrics file
  deleted on the phone is put back. A lyrics file deleted in the library is
  deleted from the mirror, and a track deleted there takes its mirrored lyrics
  with it.
- Clearing a tag on the phone clears it in the FLAC.
- Changes are told apart by what each conversion wrote, so a PC retag is not
  undone by a phone copy that has not caught up. If the same value changed on
  both sides, the file saved last wins. A track with no history yet only gains
  values, never loses them.
- Whatever is replaced or cleared is saved first, in `replaced/` beside
  `config.json`. Nothing there is cleared out automatically. The history itself
  is `phonesync.json` in the same folder.
- A FLAC is rewritten as a new file beside the old one, checked (same audio
  bytes, the intended tags) and then renamed over it. Its other metadata blocks
  are kept. It is not encoded again for that.
- Tags are only written to FLAC sources. Lyrics files work for every format.
- A Syncthing conflict copy of an Opus file is searched for edits before it is
  removed.
- While the switch is off, a track that is retagged on the PC is still encoded
  again; the phone's unsaved values for it go to `replaced/`.

**Artist pictures.** Images named `logo`, `clearlogo`, `icon` or `artist`, with
or without a number after the name (`logo2`, `logo3`), ending `.png`, `.webp`,
`.jpg` or `.jpeg` (any capitals), are copied from any folder of the library that
holds music to the same folder of the mirror. Other images, `folder.jpg` and
`logo_2` among them, are not copied.

- Adding, changing or deleting one in the library does the same in the mirror.
  A folder gets its pictures once a track in it, or below it, has been converted.
- One saved or changed on the phone is carried back like a lyrics file: only
  while **Copy phone edits to lossless** is ticked, and what it replaces goes to
  `replaced/`. One deleted on the phone is put back.
- When a mirror folder's music is gone its pictures go too, saved to
  `replaced/` first, so they never keep an empty folder alive. The library's own
  copies are not touched.
- Playlist pictures are not copied.

**Loop prevention.** Every playlist the engine writes has its SHA256 recorded,
along with the source it was translated from. When a watcher event arrives, the
file is hashed and compared: a match means this is our own write coming back
through Syncthing, and the event is dropped. Anything else is a real edit.
Translation is also idempotent, so even if a hash is missed the two sides
converge instead of oscillating.

**Playlist entries.** Rewritten relative to the playlist's own location with
forward slashes. The rule: an entry is only translated between the two paired
folders (lossless and Opus mirror), and only to the twin with the same folders
and name. A lossless source becomes `.opus` on the mobile side; coming back, an
`.opus` entry maps to whichever lossless twin (`.flac`, `.m4a`, …) actually
exists on the desktop.

Every other entry keeps naming the same file. An MP3 from a third folder stays
that MP3, even when the same song exists in the lossless library; only the way
the path is written changes. Folders are never dropped from a path to find a
look-alike somewhere else, and a missing file is not swapped for one with the
same name.

Understood forms: relative to the playlist file, relative to the music root or
to the source library, a path from another device such as
`primary/Music/…`, `/storage/emulated/0/Music/…` or `/sdcard/Music/…`, and a
Windows path with backslashes, including UNC shares. A foreign path is placed by
the managed folder name in it, or else by what follows `Music`. An entry that
cannot be placed is left as written, and stream URLs pass through untouched.

A stale extension left by an older translation is repaired to a file of the same
name in the same folder. That applies only to the extensions the engine itself
writes, so an `.mp3` entry is never changed.

**Unchanged playlists are not rewritten.** A write with nothing new in it can
still collide, in Syncthing, with an edit that has not arrived yet. The phone's
copy is left alone whenever it already names the same files, even if its paths
are written differently; the desktop copy is always brought to relative paths.
Syncthing conflict copies (`*.sync-conflict-*`) are not synced as playlists.

**Playlist file names are never changed.** The two sides are paired by relative
path, so renaming `My Playlist.m3u` to `my_playlist.m3u8` during translation
would make the engine see two unrelated playlists and copy them back and forth
forever. Normalise names once on the desktop side instead.

## Deliberate choices worth knowing about

- **Playlist deletions do not propagate at startup**, only when the watcher
  sees them live. At boot there is no way to distinguish "deleted on the phone"
  from "not synced yet", and guessing wrong destroys a playlist.
- **opusenc is required to keep artwork.** ffmpeg silently discards the
  attached picture when muxing Ogg Opus and will not write the
  `METADATA_BLOCK_PICTURE` comment that Opus files use for artwork; `-vn` just
  makes that explicit. `"encoder": "auto"` therefore refuses to fall back to
  ffmpeg: the tray shows `Status: Encoder unavailable` instead of quietly
  building an art-less mirror. Selecting `"encoder": "ffmpeg"` on purpose
  still works, and `cover_art: "auto"` then writes a `cover.jpg` beside the
  tracks, which mainstream mobile players fall back to. WebP covers are
  converted to JPEG in-process, so artwork survives even without ffmpeg.
  Pictures decoded out of non-FLAC sources are re-tagged as `Front Cover`,
  because ffmpeg writes every picture it muxes as type 0 (`Other`), which
  foobar2000 and friends refuse to show. Tags survive either way, as
  stream-level Vorbis comments.
- **Sidecar covers are cleaned up.** When the last track in a mirrored folder
  is deleted, any `cover.jpg` / `folder.jpg` left beside it goes too, otherwise
  it would keep empty album folders alive forever.
- **Size and modification time drive the audio diff.** A source that differs
  from what its Opus file was made from is re-encoded. For a track with no
  history yet, only a source newer than its Opus file is.
- **The mirror is derived state, not a second library.** Delete an `.opus` whose
  source still exists and it is re-encoded; add one with no source and it is
  pruned. Apart from what **Phone edits** and **Artist pictures** list, changes
  made in the mirror are not carried back, and are lost the next time the track
  is encoded.
- **The folder picker runs off the main thread.** `systray` owns the main
  goroutine, so the dialog is opened from a separate one. This is fine on Linux
  and Windows; on macOS some GTK/Cocoa dialog builds insist on the main thread,
  so if Settings misbehaves there, edit `config.json` directly and restart.

## Tests

```sh
go test ./...
```

Covers playlist translation across the entry forms and extension sets
(m4a ↔ opus both ways), the lossless-extension preference rules, codec
probing, the warnings store and report rendering, the worker failure path, the
FLAC tag rewrite, the rules for merging phone edits, and the copying and
pruning of artist pictures.
