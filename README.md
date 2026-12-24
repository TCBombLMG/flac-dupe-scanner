# FLAC Duplicate Finder for Navidrome

Scans your FLAC library for **exact duplicates** — files that are
byte-for-byte identical (same size and same SHA-256 hash) — and gives
you the option to remove the extra copies.

Two ways to use it, sharing one detection engine:

| | Navidrome plugin (`plugin/`) | Desktop scanner (`scanner/`) |
|---|---|---|
| Runs where | Inside Navidrome (Wasm sandbox) | Anywhere Go runs, against a music folder |
| Output | `report.json` in the plugin's storage folder + Navidrome log lines | Console listing + optional JSON report |
| Removing duplicates | Moves them to `<storage>/quarantine/` (admin must grant write access) | `--remove` moves them to `<music>/.quarantine/` |
| Deleting | **Never hard-deletes.** You review quarantine, then delete by hand. | Same |

## How duplicates are detected

Three stages, cheapest first (see `plugin/duplicates.go`):

1. **Size** — files of different sizes can never be duplicates.
2. **Partial hash** — sample hash (head/middle/tail) of same-size files.
3. **Full SHA-256** — only files still tied after stage 2 are hashed
   fully. Results are cached in the plugin storage between scans, so
   unchanged files aren't re-read.

Files that merely share a title/tags (e.g. a remaster next to the
original) are **not** flagged — only byte-identical copies are. For each
group, the alphabetically-first path is kept and the rest are listed as
duplicates.

## Option A: Navidrome plugin

### Build

You need three things on Windows:

1. **Go 1.26 or newer** — TinyGo requires it.
   Download from <https://go.dev/dl/> (Windows, 64-bit MSI installer),
   then open a **new** terminal and check:
   ```powershell
   go version
   ```
2. **TinyGo** — compiles the plugin to WebAssembly. Easiest with
   [Scoop](https://scoop.sh) (install Scoop first if you don't have it):
   ```powershell
   scoop install tinygo binaryen
   tinygo version
   ```
   Manual alternative: download `tinygo0.45.0.windows-amd64.zip` from
   <https://github.com/tinygo-org/tinygo/releases>, unzip it to
   `C:\tinygo`, and add `C:\tinygo\bin` to your PATH
   (Settings → System → Environment variables).
3. **A Navidrome checkout** — Navidrome's plugin SDK (the Go package
   this plugin imports) is not published as a downloadable module yet,
   so `plugin/go.mod` points at a local copy. Clone Navidrome **next
   to this project folder** (as a sibling, not inside it):
   ```powershell
   cd E:\Projects            # the folder that contains Project-Navidrone
   git clone --depth 1 https://github.com/navidrome/navidrome navidrome
   ```
   Resulting layout — this exact shape matters (`../../navidrome/…`
   in `plugin/go.mod`):
   ```
   E:\Projects\Project-Navidrone\plugin\go.mod
   E:\Projects\navidrome\plugins\pdk\go\…
   ```
   `--depth 1` downloads only the latest snapshot (much faster/smaller);
   drop it if you want full history. You only need one file from it —
   `plugins/pdk/go` — the rest is unused by the build.

Then build:

```powershell
cd E:\Projects\Project-Navidrone
.\build.ps1
```

This produces `flac-duplicate-finder.ndp` and (optionally)
`flac-dedupe-scanner.exe`.

### Install

1. Copy `flac-duplicate-finder.ndp` into Navidrome's plugins folder
   (`<DataFolder>/plugins` by default, or your `Plugins.Folder`).
2. In the web UI: **Settings → Plugins → Rescan**, then enable
   **FLAC Duplicate Finder**.
3. Grant library access to the libraries you want scanned.
4. *(Only needed to move duplicates)* grant write access:
   `navidrome plugin edit flac-duplicate-finder --write-access`
5. Configure under the plugin's settings:
   - `run_scan_now` — the "Run now" toggle (see below).
   - `scan_cron` — e.g. `0 4 * * 0` for Sundays 04:00, or `@every 1h`.
     Leave empty to scan only on demand.
   - `auto_quarantine` — **off by default.** When on, each scan also
     moves duplicates into quarantine.

### Triggering a scan on demand ("Run now")

Navidrome's plugin API has **no custom UI** — a plugin cannot add a
button (or any page) to the Navidrome web interface. The closest
equivalent, and what this plugin uses: plugin **settings** are the
only UI a plugin gets, and saving settings re-initialises the plugin.
So **"Run scan now"** is a boolean toggle in the plugin's settings:

1. **Settings → Plugins → FLAC Duplicate Finder**
2. Turn **Run scan now** ON → **Save**
3. A scan is enqueued immediately (watch the log for
   `scan task started` … `scanned N FLAC files`).
4. Turn **Run scan now** back OFF and Save, so the next settings save
   doesn't re-trigger a scan.

(Setting a fast cron like `* * * * *` also works, but the toggle above
is simpler and immediate.)

After a scan, look for:

- Navidrome logs: `FLAC Duplicate Finder: scanned N FLAC files …`
- `<DataFolder>/plugins/flac-duplicate-finder/storage/report.json`

### Removing duplicates (quarantine flow)

1. Turn **on** `auto_quarantine` in the plugin settings and grant write
   access (step 4 above).
2. Run a scan. Duplicates are **copied** to
   `<storage>/quarantine/<library id>/<original relative path>`, then
   the originals are removed from your library.
3. Restart/rescan Navidrome's library so it drops the missing files.
4. Review `quarantine/` on disk. Delete it by hand when you're happy —
   until then, nothing is permanently lost.

## Option B: desktop scanner (no Navidrome needed)

```powershell
cd scanner
go run . --dir D:\Music --report duplicates.json
# review the listing, then:
go run . --dir D:\Music --remove
```

`--remove` moves duplicates into `D:\Music\.quarantine\…` (renaming on
collision, never overwriting) so you can review before deleting.

## Safety notes

- Exact-duplicate detection only: same size **and** same SHA-256.
- The keeper is always the alphabetically-first path in a group.
- Removal always means *move to quarantine*, never unlink-only.
- Back up your library (or rely on quarantine) before first use.

## Limitations

- `.ndp` builds require TinyGo + a Navidrome checkout (see above);
  the plugin source here is complete but not pre-compiled.
- The Navidrome plugin runs scans as background tasks with a
  30-minute default cap (`Plugins.MaxTaskDuration`); very large
  libraries may need that raised.
- FLAC only, by design. The same engine works for any file type if you
  change the `.flac` filter in `CollectFLAC`.
