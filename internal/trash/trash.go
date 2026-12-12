// Package trash moves items to ~/.Trash and remembers where they went.
//
// Without Full Disk Access macOS hides the listing of ~/.Trash, but an item
// whose exact path is known can still be measured and deleted. Recording every
// move is what lets macsweep empty its own items from the Trash anyway.
package trash

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LogDir holds the audit log, the trash record and the scheduled job's output.
func LogDir(home string) string { return filepath.Join(home, "Library", "Logs", "macsweep") }

func record(home string) string { return filepath.Join(LogDir(home), "trashed.jsonl") }

// Move renames p into ~/.Trash (adding a time suffix on name clashes).
func Move(home, p string) error {
	dst := filepath.Join(home, ".Trash", filepath.Base(p))
	if _, err := os.Lstat(dst); err == nil {
		ext := filepath.Ext(dst)
		dst = fmt.Sprintf("%s %s%s", strings.TrimSuffix(dst, ext), time.Now().Format("15.04.05"), ext)
	}
	if err := os.Rename(p, dst); err != nil {
		return err
	}
	if err := os.MkdirAll(LogDir(home), 0o755); err == nil {
		if f, err := os.OpenFile(record(home), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			line, _ := json.Marshal(map[string]any{"from": p, "to": dst, "at": time.Now()})
			f.Write(append(line, '\n'))
			f.Close()
		}
	}
	return nil
}

// Tracked lists the items macsweep moved to the Trash that are still there.
func Tracked(home string) []string {
	data, err := os.ReadFile(record(home))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		var rec struct{ To string }
		if json.Unmarshal([]byte(line), &rec) != nil || rec.To == "" || seen[rec.To] {
			continue
		}
		seen[rec.To] = true
		if _, err := os.Lstat(rec.To); err == nil {
			out = append(out, rec.To)
		}
	}
	return out
}
