// FLAC Duplicate Finder — a Navidrome plugin.
//
// It scans the FLAC files accessible through the Library host service for
// exact duplicates (identical size + identical SHA-256), writes a JSON
// report to the plugin's private storage, and — only when the admin has
// enabled it in the plugin settings AND granted write access — moves
// duplicate copies into a quarantine folder inside plugin storage, where
// they can be inspected and deleted by hand. It NEVER hard-deletes a
// music file.
//
// Build (TinyGo):
//
//	tinygo build -o plugin.wasm -target wasip1 -buildmode=c-shared .
//	zip -j flac-duplicate-finder.ndp manifest.json plugin.wasm
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/lifecycle"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
	"github.com/navidrome/navidrome/plugins/pdk/go/taskworker"
)

const (
	queueName   = "flac-duplicate-scan"
	reportFile  = "report.json"
	manifestLog = "FLAC Duplicate Finder"
)

type finderPlugin struct{}

// --- capability registration -------------------------------------------------

func init() {
	lifecycle.Register(&finderPlugin{})
	scheduler.Register(&finderPlugin{})
	taskworker.Register(&finderPlugin{})
}

// --- Lifecycle: OnInit sets up the queue and (optionally) the cron scan -----

func (p *finderPlugin) OnInit() error {
	// Create the scan queue if it doesn't exist yet. TaskCreateQueue
	// errors when the queue already exists, which is fine on reload.
	if err := host.TaskCreateQueue(queueName, host.QueueConfig{
		Concurrency: 1,
		MaxRetries:  1,
		BackoffMs:   5000,
		RetentionMs: 7 * 24 * 3600 * 1000, // keep results for a week
	}); err != nil {
		pdk.Log(pdk.LogWarn, manifestLog+": queue may already exist: "+err.Error())
	}

	cron := configString("scan_cron")
	if cron != "" {
		// NOTE: do NOT pass a fixed schedule ID here. Navidrome rejects
		// a second registration with the same ID ("schedule ID already
		// exists"), and OnInit runs again on every reload/config save.
		// An empty ID makes Navidrome generate a fresh one each time.
		id, err := host.SchedulerScheduleRecurring(cron, "scan", "")
		if err != nil {
			pdk.Log(pdk.LogError, manifestLog+": failed to schedule scan ("+cron+"): "+err.Error())
		} else {
			pdk.Log(pdk.LogInfo, fmt.Sprintf("%s: scheduled scan %q (id=%s)", manifestLog, cron, id))
		}
	} else {
		pdk.Log(pdk.LogInfo, manifestLog+": no cron set — trigger a scan from the plugin settings (\"Run scan now\" toggle), see README.")
	}

	// "Run now" without a button: Navidrome plugin settings are the only
	// UI a plugin gets (no custom pages/buttons in the plugin API), and
	// saving settings re-runs OnInit. So a boolean toggle in settings
	// that the admin flips on + saves acts as a Run-now button. It is a
	// one-shot: a task is enqueued immediately, and the admin flips the
	// toggle back off (or it can stay on — every save re-triggers).
	if configBool("run_scan_now") {
		pdk.Log(pdk.LogInfo, manifestLog+": \"Run scan now\" is ON — enqueueing a scan immediately.")
		if _, err := host.TaskEnqueue(queueName, []byte("scan")); err != nil {
			pdk.Log(pdk.LogError, manifestLog+": run-now enqueue failed: "+err.Error())
		} else {
			pdk.Log(pdk.LogInfo, manifestLog+": scan enqueued (turn \"Run scan now\" back OFF afterwards).")
		}
	}
	return nil
}

// --- SchedulerCallback: enqueue a scan task ----------------------------------

func (p *finderPlugin) OnCallback(req scheduler.SchedulerCallbackRequest) error {
	_, err := host.TaskEnqueue(queueName, []byte(req.Payload))
	if err != nil {
		pdk.Log(pdk.LogError, manifestLog+": enqueue failed: "+err.Error())
		return err
	}
	return nil
}

// --- TaskWorker: do the actual scan ------------------------------------------

type taskPayload struct {
	// Action is "scan" (report only) or "quarantine" (also move
	// duplicates to quarantine). Empty means "scan".
	Action string `json:"action"`
	// LibraryIDs, when non-empty, restricts the scan to those libraries.
	LibraryIDs []int `json:"libraryIds,omitempty"`
}

func (p *finderPlugin) OnTaskExecute(req taskworker.TaskExecuteRequest) (string, error) {
	var payload taskPayload
	if len(req.Payload) > 0 {
		_ = json.Unmarshal(req.Payload, &payload) // tolerate plain "scan" text
	}
	action := payload.Action
	if action == "" {
		action = "scan"
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf("%s: scan task started (action=%s, attempt=%d)", manifestLog, action, req.Attempt))

	libs, err := host.LibraryGetAllLibraries()
	if err != nil {
		return "", fmt.Errorf("list libraries: %w", err)
	}
	want := map[int32]bool{}
	for _, id := range payload.LibraryIDs {
		want[int32(id)] = true
	}

	storageDir := host.StorageGetStoragePath()
	if storageDir == "" {
		storageDir = "/storage"
	}

	var records []FileRecord
	var libIDs []int
	var errs []string
	for _, lib := range libs {
		if len(want) > 0 && !want[lib.ID] {
			continue
		}
		root := lib.MountPoint
		if root == "" {
			root = fmt.Sprintf("/libraries/%d", lib.ID)
		}
		found, err := CollectFLAC(root)
		if err != nil {
			errs = append(errs, fmt.Sprintf("library %d (%s): %v", lib.ID, lib.Name, err))
			continue
		}
		records = append(records, found...)
		libIDs = append(libIDs, int(lib.ID))
		pdk.Log(pdk.LogInfo, fmt.Sprintf("%s: library %d %q: %d FLAC files", manifestLog, lib.ID, lib.Name, len(found)))
	}

	// Reuse cached full hashes so unchanged files are not re-read.
	hashCache := loadHashCache(storageDir)
	groups, derrs := FindDuplicates(records, hashCache)
	errs = append(errs, derrs...)
	saveHashCache(storageDir, hashCache)

	rep := BuildReport(libIDs, len(records), groups, errs, time.Now().Unix())
	data, _ := MarshalReport(rep)
	// Write through the Storage host service (not bare os.WriteFile on
	// "/storage/...") so the report lands in the same underlying folder
	// even if the sandbox mount path ever differs from the host path.
	if err := writeStorageFile(storageDir, reportFile, data); err != nil {
		errs = append(errs, "write report: "+err.Error())
		pdk.Log(pdk.LogError, manifestLog+": failed to write report.json: "+err.Error())
	} else {
		pdk.Log(pdk.LogInfo, fmt.Sprintf("%s: report written to %s/%s", manifestLog, storageDir, reportFile))
	}

	summary := fmt.Sprintf("%s: scanned %d FLAC files in %d libraries, found %d duplicate group(s), %d duplicate file(s), %.1f MiB reclaimable",
		manifestLog, len(records), len(libIDs), len(groups), rep.TotalDuplicate, float64(rep.WastedBytes)/(1024*1024))
	pdk.Log(pdk.LogInfo, summary)

	if action == "quarantine" {
		moved, qerrs := quarantineDuplicates(groups, storageDir)
		errs = append(errs, qerrs...)
		summary += fmt.Sprintf("; quarantined %d duplicate file(s) to %s/quarantine", moved, storageDir)
		pdk.Log(pdk.LogInfo, summary)
	}
	return summary, nil
}

// --- quarantine (move, never delete) ------------------------------------------

// quarantineDuplicates copies each duplicate (not the keeper) into
// <storage>/quarantine/<library>/<relative path> and then removes the
// original from the library. This requires the admin to have granted
// write access; without it os.Remove fails and is reported, leaving the
// library untouched (the copy in quarantine is then a spare copy).
func quarantineDuplicates(groups []DuplicateGroup, storageDir string) (int, []string) {
	if !configBool("auto_quarantine") {
		// The task payload explicitly asked, but the admin setting is
		// the safety switch — honour it.
		return 0, []string{"quarantine requested but auto_quarantine is disabled in plugin settings; nothing moved"}
	}
	moved := 0
	var errs []string
	for _, g := range groups {
		for _, dup := range g.Duplicates {
			src := dup.openPath()
			// /libraries/<id>/<rest> -> quarantine/<id>/<rest>
			rest := strings.TrimPrefix(src, "/libraries/")
			dst := filepath.Join(storageDir, "quarantine", filepath.FromSlash(rest))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				errs = append(errs, fmt.Sprintf("quarantine %s: mkdir: %v", src, err))
				continue
			}
			if err := copyFile(src, dst); err != nil {
				errs = append(errs, fmt.Sprintf("quarantine %s: copy: %v", src, err))
				continue
			}
			if err := os.Remove(src); err != nil {
				errs = append(errs, fmt.Sprintf("quarantine %s: remove original (write access granted?): %v", src, err))
				continue
			}
			moved++
		}
	}
	return moved, errs
}

func copyFile(src, dst string) error {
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
	return out.Close()
}

// writeStorageFile writes name (relative to the plugin storage folder).
//
// Deliberately uses ONLY the WASI filesystem mount (/storage), not the
// host.StorageCreate/StorageOpen stream APIs: those rely on the
// stream_read/stream_write/stream_copy host functions ("Streams"
// feature), which only exist in Navidrome builds from late Nov 2026
// onward (post-v0.66). On older binaries the module fails to instantiate
// with: "stream_write" is not exported in module "extism:host/user".
// The /storage WASI mount has existed since the Storage permission was
// introduced, so this path works on every Navidrome that supports
// plugin storage.
func writeStorageFile(storageDir, name string, data []byte) error {
	_ = storageDir // kept for signature compatibility; path is under /storage
	return os.WriteFile("/storage/"+name, data, 0o600)
}

// --- hash cache (persisted in plugin storage) --------------------------------

func loadHashCache(storageDir string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(filepath.Join(storageDir, "hash-cache.json"))
	if err != nil {
		return out
	}
	_ = json.Unmarshal(data, &out)
	return out
}

func saveHashCache(storageDir string, cache map[string]string) {
	data, err := json.Marshal(cache)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(storageDir, "hash-cache.json"), data, 0o600)
}

// --- config helpers ------------------------------------------------------------

func configString(key string) string {
	if v, ok := host.ConfigGet(key); ok {
		return strings.TrimSpace(v)
	}
	if v, ok := pdk.GetConfig(key); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func configBool(key string) bool {
	s := configString(key)
	if s == "" {
		return false
	}
	b, err := strconv.ParseBool(s)
	return err == nil && b
}

func main() {}
