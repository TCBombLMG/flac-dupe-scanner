package main

// Core duplicate-detection logic. Standard library only.
//
// Algorithm (classic 3-stage dedupe, cheapest first):
//  1. Group FLAC files by exact byte size. Different size -> never a
//     duplicate, skip immediately.      (almost free)
//  2. For same-size groups, hash a sample (head + middle + tail, 8 MiB
//     total). Different partial hash -> not a duplicate.   (cheap)
//  3. For remaining candidates, compute the full SHA-256.  (exact)
//
// Two files are only reported as duplicates when their full SHA-256
// matches, so this never flags two different recordings that merely
// share a title or tags — only byte-identical files.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileRecord is everything we know about one FLAC file.
type FileRecord struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	PartialHash string `json:"partialHash,omitempty"`
	FullHash    string `json:"fullHash,omitempty"`
}

// DuplicateGroup is a set of byte-identical files.
type DuplicateGroup struct {
	Hash        string       `json:"hash"` // full SHA-256 hex
	Size        int64        `json:"size"`
	Keeper      FileRecord   `json:"keeper"`
	Duplicates  []FileRecord `json:"duplicates"`
	WastedBytes int64        `json:"wastedBytes"`
}

// Report is the JSON document written after every scan.
type Report struct {
	GeneratedAt    int64            `json:"generatedAt"`
	Root           string           `json:"root"`
	FilesScanned   int              `json:"filesScanned"`
	Groups         []DuplicateGroup `json:"duplicateGroups"`
	TotalDuplicate int              `json:"totalDuplicateFiles"`
	WastedBytes    int64            `json:"wastedBytes"`
	Errors         []string         `json:"errors,omitempty"`
}

// partialHashBytes is how much of a file the stage-2 sample reads.
const partialHashBytes = 8 << 20 // 8 MiB: 4 MiB head + 2 MiB middle + 2 MiB tail

// PartialHash hashes head+middle+tail samples of a file.
func PartialHash(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if size <= partialHashBytes {
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	head := int64(4 << 20)
	mid := int64(2 << 20)
	tail := int64(2 << 20)
	for _, off := range [3]int64{0, (size-head-tail)/2 - mid/2, size - tail} {
		n := head
		switch off {
		case (size-head-tail)/2 - mid/2:
			n = mid
		case size - tail:
			n = tail
		}
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return "", err
		}
		if _, err := io.CopyN(h, f, n); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FullHash computes the SHA-256 of the whole file.
func FullHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FindDuplicates runs stages 1–3 over records and returns duplicate
// groups. hashes caches previously computed full hashes by path, so
// unchanged files don't need re-hashing; it is updated in place.
func FindDuplicates(records []FileRecord, hashes map[string]string) ([]DuplicateGroup, []string) {
	var errs []string

	// Stage 1: group by size.
	bySize := map[int64][]FileRecord{}
	for _, r := range records {
		bySize[r.Size] = append(bySize[r.Size], r)
	}

	var groups []DuplicateGroup
	for size, sameSize := range bySize {
		if len(sameSize) < 2 {
			continue
		}
		// Stage 2: partial hash.
		byPartial := map[string][]FileRecord{}
		for _, r := range sameSize {
			ph, err := PartialHash(r.Path, size)
			if err != nil {
				errs = append(errs, fmt.Sprintf("partial hash %s: %v", r.Path, err))
				continue
			}
			r.PartialHash = ph
			byPartial[ph] = append(byPartial[ph], r)
		}
		// Stage 3: full hash (from cache when possible).
		byFull := map[string][]FileRecord{}
		for _, cands := range byPartial {
			if len(cands) < 2 {
				continue
			}
			for _, r := range cands {
				h := hashes[r.Path]
				if h == "" {
					var err error
					h, err = FullHash(r.Path)
					if err != nil {
						errs = append(errs, fmt.Sprintf("full hash %s: %v", r.Path, err))
						continue
					}
					hashes[r.Path] = h
				}
				r.FullHash = h
				byFull[h] = append(byFull[h], r)
			}
		}
		for hash, files := range byFull {
			if len(files) < 2 {
				continue
			}
			sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
			g := DuplicateGroup{
				Hash:        hash,
				Size:        size,
				Keeper:      files[0],
				Duplicates:  files[1:],
				WastedBytes: size * int64(len(files)-1),
			}
			groups = append(groups, g)
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].WastedBytes > groups[j].WastedBytes })
	return groups, errs
}

// CollectFLAC walks root (recursively) and returns every .flac file.
func CollectFLAC(root string) ([]FileRecord, error) {
	var out []FileRecord
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries, keep scanning
		}
		if d.IsDir() {
			// Never descend into the quarantine folder.
			name := strings.ToLower(d.Name())
			if name == ".quarantine" || name == "quarantine" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".flac") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}
		out = append(out, FileRecord{Path: path, Size: info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// BuildReport assembles the final report document.
func BuildReport(root string, scanned int, groups []DuplicateGroup, errs []string, generatedAt int64) Report {
	rep := Report{
		GeneratedAt:  generatedAt,
		Root:         root,
		FilesScanned: scanned,
		Groups:       groups,
		Errors:       errs,
	}
	if rep.Groups == nil {
		rep.Groups = []DuplicateGroup{}
	}
	for _, g := range groups {
		rep.TotalDuplicate += len(g.Duplicates)
		rep.WastedBytes += g.WastedBytes
	}
	return rep
}

// MarshalReport renders a report as indented JSON.
func MarshalReport(rep Report) ([]byte, error) {
	return json.MarshalIndent(rep, "", "  ")
}
