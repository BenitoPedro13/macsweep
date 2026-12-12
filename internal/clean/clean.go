// Package clean executes a rule's action on the targets a scan found, after
// every path passes the safety guard. Every run is appended to an audit log.
package clean

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BenitoPedro13/macsweep/internal/fsize"
	"github.com/BenitoPedro13/macsweep/internal/rules"
	"github.com/BenitoPedro13/macsweep/internal/safety"
	"github.com/BenitoPedro13/macsweep/internal/trash"
)

type Outcome struct {
	Label     string `json:"label"`
	Path      string `json:"path,omitempty"`
	Estimated int64  `json:"estimated"`
	Done      bool   `json:"done"`
	Refused   string `json:"refused,omitempty"` // blocked by the safety guard
	Error     string `json:"error,omitempty"`
	Output    string `json:"output,omitempty"`
}

type Report struct {
	Rule      string    `json:"rule"`
	Action    string    `json:"action"`
	DryRun    bool      `json:"dryRun"`
	At        time.Time `json:"at"`
	Outcomes  []Outcome `json:"outcomes"`
	Estimated int64     `json:"estimated"`
	FreedDisk int64     `json:"freedDisk"` // change in free space on the volume
}

// safeArg limits per-item command arguments to plain names (Docker volume
// names, for instance), so a target can never smuggle in a flag.
var safeArg = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// Run cleans the selected targets of a scan result. selected == nil means all,
// except for per-item command rules, which always need an explicit selection.
func Run(ctx context.Context, home string, guard *safety.Guard, res rules.Result, selected []string, dryRun bool) (Report, error) {
	r := res.Rule
	rep := Report{Rule: r.ID, Action: string(r.Action), DryRun: dryRun, At: time.Now()}
	if r.Action == rules.None {
		return rep, errors.New("esta regra é só informativa")
	}
	if res.Unavailable != "" {
		return rep, errors.New(res.Unavailable)
	}
	_, before, _ := fsize.Free(home)

	if r.Action == rules.Command {
		o := Outcome{Label: strings.Join(r.Command, " "), Estimated: res.Reclaimable}
		if !dryRun {
			o.Output, o.Error = runCmd(ctx, r.Command)
			o.Done = o.Error == ""
		}
		rep.Outcomes = append(rep.Outcomes, o)
		rep.Estimated = o.Estimated
	} else {
		byPath := map[string]rules.Target{}
		for _, t := range res.Targets {
			byPath[t.Path] = t
		}
		if selected == nil && r.Action == rules.Each {
			return rep, errors.New("escolha os itens um por um na interface (macsweep serve): esta regra nunca roda em tudo de uma vez")
		}
		if selected == nil {
			for _, t := range res.Targets {
				selected = append(selected, t.Path)
			}
		}
		for _, p := range selected {
			t, ok := byPath[p]
			o := Outcome{Label: t.Label, Path: p, Estimated: t.Reclaimable}
			switch {
			case !ok:
				o.Label, o.Refused = p, "não faz parte da última varredura desta regra"
			case r.Action == rules.Each:
				if !safeArg.MatchString(p) {
					o.Refused = "nome inválido"
				} else if !dryRun {
					cmd := append(append([]string{}, r.Command...), p)
					o.Output, o.Error = runCmd(ctx, cmd)
					o.Done = o.Error == ""
				}
			default:
				if err := guard.Check(p, r.Action == rules.Trash); err != nil {
					o.Refused = err.Error()
				} else if !dryRun {
					var err error
					if r.Action == rules.Trash {
						err = trash.Move(home, p)
					} else {
						err = os.RemoveAll(p)
					}
					o.Done = err == nil
					if err != nil {
						o.Error = err.Error()
					}
				}
			}
			if o.Refused == "" {
				rep.Estimated += o.Estimated
			}
			rep.Outcomes = append(rep.Outcomes, o)
		}
	}

	if !dryRun {
		_, after, _ := fsize.Free(home)
		rep.FreedDisk = after - before
		Audit(home, rep)
	}
	return rep, nil
}

func runCmd(ctx context.Context, cmd []string) (output, errMsg string) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(cctx, cmd[0], cmd[1:]...).CombinedOutput()
	if err != nil {
		errMsg = err.Error()
	}
	return tail(string(out), 2000), errMsg
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

// LogDir holds the audit log and the scheduled job's output.
func LogDir(home string) string { return trash.LogDir(home) }

// Audit appends a report to the audit log.
func Audit(home string, rep Report) {
	dir := LogDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "actions.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	line, _ := json.Marshal(rep)
	f.Write(append(line, '\n'))
}
