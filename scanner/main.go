// Command-line FLAC duplicate scanner.
//
// Uses the exact same detection core as the Navidrome plugin
// (../plugin/duplicates.go, copied here so each module builds on its
// own). Run it against the folder Navidrome serves your music from:
//
//	go run . --dir D:\Music [--remove] [--report duplicates.json]
//
// --remove moves duplicates (everything but the first copy, sorted by
// path) into <dir>/.quarantine/<relative path>. It never hard-deletes.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	dir := flag.String("dir", ".", "folder to scan recursively for .flac files")
	remove := flag.Bool("remove", false, "move duplicates into <dir>/.quarantine (never hard-deletes)")
	report := flag.String("report", "", "also write the JSON report to this file")
	flag.Parse()

	if err := run(*dir, *remove, *report); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(dir string, remove bool, reportPath string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder", abs)
	}

	records, err := CollectFLAC(abs)
	if err != nil {
		return err
	}
	// The CLI scanner opens files by their real path, so GuestPath
	// must be cleared (CollectFLAC sets it for the plugin sandbox).
	for i := range records {
		records[i].GuestPath = ""
	}

	hashCache := map[string]string{}
	groups, errs := FindDuplicates(records, hashCache)
	rep := BuildReport([]int{0}, len(records), groups, errs, time.Now().Unix())

	fmt.Printf("Scanned %d FLAC files in %s\n", len(records), abs)
	if len(groups) == 0 {
		fmt.Println("No exact duplicates found.")
	} else {
		fmt.Printf("Found %d duplicate group(s), %d duplicate file(s), %.1f MiB reclaimable\n\n",
			len(groups), rep.TotalDuplicate, float64(rep.WastedBytes)/(1024*1024))
		for _, g := range groups {
			fmt.Printf("KEEP     %s  (%.1f MiB)\n", g.Keeper.Path, float64(g.Size)/(1024*1024))
			for _, d := range g.Duplicates {
				fmt.Printf("duplicate %s\n", d.Path)
			}
			fmt.Println()
		}
	}

	if reportPath != "" {
		data, err := MarshalReport(rep)
		if err != nil {
			return err
		}
		if err := os.WriteFile(reportPath, data, 0o600); err != nil {
			return err
		}
		fmt.Println("Report written to", reportPath)
	}

	if remove {
		if len(groups) == 0 {
			return nil
		}
		fmt.Println("\nMoving duplicates to .quarantine (nothing is hard-deleted)...")
		moved := 0
		for _, g := range groups {
			for _, d := range g.Duplicates {
				rel, err := filepath.Rel(abs, d.Path)
				if err != nil {
					fmt.Fprintln(os.Stderr, "skip", d.Path, err)
					continue
				}
				dst := filepath.Join(abs, ".quarantine", rel)
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					fmt.Fprintln(os.Stderr, "quarantine", d.Path, err)
					continue
				}
				if err := moveFile(d.Path, dst); err != nil {
					fmt.Fprintln(os.Stderr, "quarantine", d.Path, err)
					continue
				}
				fmt.Println("moved:", d.Path, "->", dst)
				moved++
			}
		}
		fmt.Printf("\nQuarantined %d file(s). Review %s, then delete it by hand when happy.\n", moved, filepath.Join(abs, ".quarantine"))
	} else if rep.TotalDuplicate > 0 {
		fmt.Println("Re-run with --remove to move the duplicates above into .quarantine.")
	}
	return nil
}

// moveFile renames when possible, falls back to copy+remove across
// volumes. It refuses to overwrite an existing destination.
func moveFile(src, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		// Never clobber: find a free name.
		base := strings.TrimSuffix(dst, filepath.Ext(dst))
		for i := 1; ; i++ {
			cand := fmt.Sprintf("%s (%d)%s", base, i, filepath.Ext(dst))
			if _, err := os.Stat(cand); os.IsNotExist(err) {
				dst = cand
				break
			}
		}
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}
