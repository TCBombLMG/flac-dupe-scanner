# FLAC Duplicate Scanner

A small standalone tool that scans a music folder for **exact duplicate
FLAC files** — files that are byte-for-byte identical — and can move the
extra copies into a quarantine folder for review. It never hard-deletes.

Point it at the folder your music server (Navidrome, Jellyfin, Plex, …)
serves your library from.

## How duplicates are detected

Three stages, cheapest first (`duplicates.go`):

1. **Size** — files of different sizes can never be duplicates.
2. **Partial hash** — sample hash (head/middle/tail) of same-size files.
3. **Full SHA-256** — only files still tied after stage 2 are hashed fully.

Two files are only reported when their full SHA-256 matches, so a
remaster next to the original (different audio/tags) is **not** flagged.
For each group the alphabetically-first path is the keeper; the rest are
duplicates.

## Build

Requires [Go](https://go.dev/dl/) (1.21+). Standard library only — no
other dependencies.

**Windows:**
```powershell
.\build.ps1
# produces flac-dedupe-scanner.exe
```

**Linux:**
```bash
go build -o flac-dedupe-scanner .
# or just use the runner script (builds automatically if needed):
./run.sh /path/to/music
```

## Usage

```powershell
# Windows — scan only (report):
.\flac-dedupe-scanner.exe --dir D:\Music --report duplicates.json

# Windows — scan and move duplicates into D:\Music\.quarantine\… :
.\flac-dedupe-scanner.exe --dir D:\Music --remove
```

```bash
# Linux — scan only:
./run.sh --dir /mnt/music --report duplicates.json

# Linux — scan and quarantine:
./run.sh /mnt/music --remove
```

Options:

| Flag | Default | Meaning |
|---|---|---|
| `--dir` | `.` | Folder to scan recursively for `.flac` files |
| `--remove` | off | Move duplicates into `<dir>/.quarantine/<relative path>` |
| `--report` | — | Also write the full JSON report to this file |

Example output:

```
Scanned 1234 FLAC files in D:\Music
Found 3 duplicate group(s), 5 duplicate file(s), 210.4 MiB reclaimable

KEEP     D:\Music\Artist\Album\track.flac  (42.1 MiB)
duplicate D:\Music\Backup\copy-of-track.flac
```

## Removing duplicates

`--remove` **moves** duplicates (never the keeper) into
`<music folder>/.quarantine/…`, preserving their relative paths. Nothing
is overwritten and nothing is hard-deleted: review the quarantine folder,
then delete it by hand when you're happy. Rescan your music server's
library afterwards so it drops the moved files.

## Safety notes

- Exact-duplicate detection only: same size **and** same full SHA-256.
- The keeper is always the alphabetically-first path in a group.
- Removal always means *move to quarantine*, never delete.
- Back up your library (or rely on quarantine) before first use.

## Tests

```bash
go test ./...
```

## Notes

- FLAC files only (`.flac`, case-insensitive). The same engine works for
  any file type if you change the `.flac` filter in `CollectFLAC`.
