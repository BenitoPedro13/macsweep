package rules

import (
	"bufio"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BenitoPedro13/macsweep/internal/config"
	"github.com/BenitoPedro13/macsweep/internal/fsize"
)

const minBytes = 1 << 20 // targets under 1 MB are not worth listing

type Env struct {
	Home string
	Cfg  config.Config
}

func (e *Env) H(parts ...string) string {
	return filepath.Join(append([]string{e.Home}, parts...)...)
}

func (e *Env) rel(p string) string {
	if r, err := filepath.Rel(e.Home, p); err == nil && !strings.HasPrefix(r, "..") {
		return "~/" + r
	}
	return p
}

func (e *Env) roots() []string {
	var out []string
	for _, r := range e.Cfg.ProjectRoots {
		if !filepath.IsAbs(r) {
			r = e.H(r)
		}
		if exists(r) {
			out = append(out, r)
		}
	}
	return out
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func modTime(p string) time.Time {
	fi, err := os.Lstat(p)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// run executes a command with a timeout and returns trimmed stdout.
func run(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

// measureAll measures paths in parallel, drops tiny or missing ones and sorts
// the result biggest first. label/detail may be nil.
func (e *Env) measureAll(ctx context.Context, paths []string, detail func(string) string) []Target {
	out := make([]Target, len(paths))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			t := Target{Path: p, Label: e.rel(p), Usage: fsize.Measure(ctx, p), Modified: modTime(p)}
			if detail != nil {
				t.Detail = detail(p)
			}
			out[i] = t
		}()
	}
	wg.Wait()
	kept := out[:0]
	for _, t := range out {
		if t.Bytes >= minBytes {
			kept = append(kept, t)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Bytes > kept[j].Bytes })
	return kept
}

// children lists the direct children of dir, minus excluded names.
func children(dir string, exclude ...string) ([]string, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{".DS_Store": true}
	for _, x := range exclude {
		skip[x] = true
	}
	var out []string
	for _, d := range des {
		if !skip[d.Name()] {
			out = append(out, filepath.Join(dir, d.Name()))
		}
	}
	return out, nil
}

func (e *Env) childTargets(ctx context.Context, dir string, exclude ...string) ([]Target, error) {
	if !exists(dir) {
		return nil, nil
	}
	paths, err := children(dir, exclude...)
	if err != nil {
		return nil, permissionHint(err)
	}
	return e.measureAll(ctx, paths, nil), nil
}

func permissionHint(err error) error {
	if os.IsPermission(err) {
		return unavailable("sem permissão de leitura: dê \"Acesso Total ao Disco\" ao app do terminal em Ajustes do Sistema › Privacidade e Segurança")
	}
	return err
}

type unavailable string

func (u unavailable) Error() string { return string(u) }

func daysSince(t time.Time) int { return int(time.Since(t).Hours() / 24) }

// projectLastTouched is the newest modification among a project's own
// top-level files (dependency and build folders ignored).
func projectLastTouched(dir string) time.Time {
	latest := modTime(dir)
	des, _ := os.ReadDir(dir)
	for _, d := range des {
		if regenerableNames[d.Name()] {
			continue
		}
		if fi, err := d.Info(); err == nil && fi.ModTime().After(latest) {
			latest = fi.ModTime()
		}
	}
	return latest
}

var regenerableNames = map[string]bool{
	"node_modules": true, ".next": true, ".turbo": true, ".parcel-cache": true,
	".svelte-kit": true, ".nuxt": true, ".angular": true, "target": true,
}

// findInProjects walks the project roots looking for folders with one of the
// given names. It never descends into a match, .git or other heavy folders.
func (e *Env) findInProjects(ctx context.Context, names map[string]bool) []string {
	var found []string
	for _, root := range e.roots() {
		base := strings.Count(root, string(filepath.Separator))
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if err != nil || !d.IsDir() {
				return nil
			}
			name := d.Name()
			if names[name] {
				if name != "target" || exists(filepath.Join(filepath.Dir(p), "Cargo.toml")) {
					found = append(found, p)
					return fs.SkipDir
				}
			}
			if regenerableNames[name] || name == ".git" || name == "Library" || name == ".pnpm-store" {
				return fs.SkipDir
			}
			if strings.Count(p, string(filepath.Separator))-base >= 6 {
				return fs.SkipDir
			}
			return nil
		})
	}
	return found
}

// dockerRow is one line of `docker system df --format '{{json .}}'`.
type dockerRow struct {
	Type        string
	TotalCount  string
	Active      string
	Size        string
	Reclaimable string
}

func dockerDF(ctx context.Context) (map[string]dockerRow, error) {
	if _, err := run(ctx, 6*time.Second, "docker", "info", "--format", "{{.ServerVersion}}"); err != nil {
		return nil, unavailable("o Docker Desktop não está aberto: abra-o para poder limpar")
	}
	out, err := run(ctx, 30*time.Second, "docker", "system", "df", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	rows := map[string]dockerRow{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		var r dockerRow
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			rows[r.Type] = r
		}
	}
	return rows, nil
}

// parseDockerSize turns "1.25GB" or "800MB (60%)" into bytes (decimal units).
func parseDockerSize(s string) int64 {
	s = strings.TrimSpace(strings.SplitN(s, " ", 2)[0])
	units := []struct {
		suf string
		mul float64
	}{{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"kB", 1e3}, {"KB", 1e3}, {"B", 1}}
	for _, u := range units {
		if strings.HasSuffix(s, u.suf) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(s, u.suf), 64)
			if err != nil {
				return 0
			}
			return int64(v * u.mul)
		}
	}
	return 0
}

func dockerTarget(r dockerRow, label string) Target {
	return Target{
		Label:  label,
		Detail: "total " + r.Size + " · recuperável " + r.Reclaimable + " · " + r.TotalCount + " itens, " + r.Active + " em uso",
		Usage:  fsize.Usage{Bytes: parseDockerSize(r.Size), Reclaimable: parseDockerSize(r.Reclaimable)},
	}
}

// Unknown marks a reclaimable amount that only the cleanup itself reveals:
// APFS clones share blocks across files, so measuring cannot see it.
const Unknown int64 = -1

func unknownReclaim(ts []Target, detail string) []Target {
	for i := range ts {
		ts[i].Reclaimable = Unknown
		ts[i].Detail = detail
	}
	return ts
}

type notice string

func (n notice) Error() string { return string(n) }

// HasFullDiskAccess probes folders macOS only shows to apps with Full Disk
// Access. The responsible app is the terminal that launched macsweep.
func HasFullDiskAccess(home string) bool {
	for _, p := range []string{".Trash", "Library/Safari", "Library/Mail"} {
		if _, err := os.ReadDir(filepath.Join(home, p)); err == nil {
			return true
		}
	}
	return false
}

// toolWhere says where the CLI or app owning a tool folder is installed, or
// "" if it cannot be found.
func toolWhere(home, dir string) string {
	name := strings.TrimPrefix(dir, ".")
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, app := range []string{"/Applications", filepath.Join(home, "Applications")} {
		a := filepath.Join(app, strings.ToUpper(name[:1])+name[1:]+".app")
		if exists(a) {
			return a
		}
	}
	return ""
}

func toolDetail(home, folder string) string {
	where := toolWhere(home, filepath.Base(folder))
	switch {
	case where == "":
		return "a ferramenta não parece mais instalada"
	case strings.HasPrefix(where, folder+"/"):
		return "instalada dentro desta pasta: mandar para o Lixo também a desinstala"
	default:
		return "ainda instalada em " + where + ": desinstale também se não usa mais"
	}
}

// dockerVolumes lists volumes no container references, one target each, with
// the volume name as Path (the argument to `docker volume rm`).
func dockerVolumes(ctx context.Context) ([]Target, error) {
	out, err := run(ctx, 2*time.Minute, "docker", "system", "df", "-v", "--format", "{{json .Volumes}}")
	if err != nil {
		return nil, err
	}
	var vols []struct {
		Name, Links, Size, Labels string
	}
	if err := json.Unmarshal([]byte(out), &vols); err != nil {
		return nil, err
	}
	var ts []Target
	for _, v := range vols {
		if v.Links != "0" {
			continue
		}
		size := parseDockerSize(v.Size)
		t := Target{Path: v.Name, Label: v.Name, Usage: fsize.Usage{Bytes: size, Reclaimable: size}}
		if strings.Contains(v.Labels, "com.docker.volume.anonymous") {
			t.Label = v.Name[:min(12, len(v.Name))] + "…"
			t.Detail = "anônimo: criado automaticamente por um container, normalmente descartável"
		} else {
			t.Detail = "nomeado: pode ter o banco de dados de um projeto"
			if p, _, ok := strings.Cut(v.Name, "_"); ok {
				t.Detail = "nomeado, do projeto \"" + p + "\": pode ter o banco de dados dele"
			}
		}
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].Bytes > ts[j].Bytes })
	return ts, nil
}
