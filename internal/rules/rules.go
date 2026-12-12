// Package rules knows where macOS and dev tools hide disk usage, how much each
// spot takes, and how to clean it.
package rules

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BenitoPedro13/macsweep/internal/fsize"
	"github.com/BenitoPedro13/macsweep/internal/safety"
	"github.com/BenitoPedro13/macsweep/internal/trash"
)

type Risk string

const (
	Safe   Risk = "safe"   // regenerated automatically, nothing of yours is lost
	Review Risk = "review" // probably unused, but look before deleting
	Info   Risk = "info"   // shown to explain the space, never cleaned here
)

type Action string

const (
	Delete  Action = "delete"  // permanent delete of the selected targets
	Trash   Action = "trash"   // move the selected targets to the Trash
	Command Action = "command" // run the tool's own cleanup command
	Each    Action = "each"    // run Command once per selected target, with its Path as the last argument
	None    Action = "none"
)

type Target struct {
	Path     string    `json:"path,omitempty"`
	Label    string    `json:"label"`
	Detail   string    `json:"detail,omitempty"`
	Modified time.Time `json:"modified,omitzero"`
	fsize.Usage
}

type Rule struct {
	ID          string   `json:"id"`
	Group       string   `json:"group"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Risk        Risk     `json:"risk"`
	Action      Action   `json:"action"`
	Command     []string `json:"command,omitempty"`
	find        func(ctx context.Context, e *Env) ([]Target, error)
}

type Result struct {
	Rule        *Rule    `json:"rule"`
	Auto        bool     `json:"auto"`
	Targets     []Target `json:"targets"`
	Bytes       int64    `json:"bytes"`
	Reclaimable int64    `json:"reclaimable"`
	// Some of the reclaimable amount can only be known by running the cleanup.
	ReclaimableUnknown bool   `json:"reclaimableUnknown,omitempty"`
	Unavailable        string `json:"unavailable,omitempty"`
	Notice             string `json:"notice,omitempty"` // shown, but does not block cleaning
	Error              string `json:"error,omitempty"`
	Took               string `json:"took"`
}

func (r *Rule) Scan(ctx context.Context, e *Env) Result {
	start := time.Now()
	targets, err := r.find(ctx, e)
	res := Result{Rule: r, Targets: targets, Took: time.Since(start).Round(time.Millisecond).String()}
	if res.Targets == nil {
		res.Targets = []Target{}
	}
	for _, id := range e.Cfg.AutoRules {
		res.Auto = res.Auto || id == r.ID
	}
	var u unavailable
	var n notice
	switch {
	case errors.As(err, &u):
		res.Unavailable = u.Error()
	case errors.As(err, &n):
		res.Notice = n.Error()
	case err != nil:
		res.Error = err.Error()
	}
	for _, t := range res.Targets {
		res.Bytes += t.Bytes
		if t.Reclaimable == Unknown {
			res.ReclaimableUnknown = true
			continue
		}
		res.Reclaimable += t.Reclaimable
	}
	return res
}

func ByID(id string) *Rule {
	for _, r := range All {
		if r.ID == id {
			return r
		}
	}
	return nil
}

var All = []*Rule{
	// ── Docker ───────────────────────────────────────────────────────────
	{
		ID: "docker-build-cache", Group: "Docker", Name: "Cache de build do Docker", Risk: Safe, Action: Command,
		Command:     []string{"docker", "builder", "prune", "-af"},
		Description: "Camadas intermediárias de `docker build`. São recriadas no próximo build (que fica um pouco mais lento uma vez).",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			rows, err := dockerDF(ctx)
			if err != nil {
				return nil, err
			}
			return []Target{dockerTarget(rows["Build Cache"], "Build cache")}, nil
		},
	},
	{
		ID: "docker-containers", Group: "Docker", Name: "Containers Docker parados", Risk: Review, Action: Command,
		Command:     []string{"docker", "container", "prune", "-f"},
		Description: "Containers que não estão rodando. Dados gravados dentro deles (fora de volumes) se perdem; volumes nomeados, onde ficam bancos de dados, continuam intactos.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			rows, err := dockerDF(ctx)
			if err != nil {
				return nil, err
			}
			return []Target{dockerTarget(rows["Containers"], "Containers")}, nil
		},
	},
	{
		ID: "docker-volumes", Group: "Docker", Name: "Volumes Docker sem container", Risk: Review, Action: Each,
		Command: []string{"docker", "volume", "rm"},
		Description: "Volumes que nenhum container usa. Os anônimos (nome em hash) costumam ser descartáveis. Os nomeados guardam dados de um projeto, " +
			"geralmente o banco de dados: apague só os que você reconhece e não precisa mais. Não há como desfazer.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			if _, err := dockerDF(ctx); err != nil {
				return nil, err
			}
			return dockerVolumes(ctx)
		},
	},
	{
		ID: "docker-images", Group: "Docker", Name: "Imagens Docker sem uso", Risk: Review, Action: Command,
		Command:     []string{"docker", "image", "prune", "-af"},
		Description: "Imagens que nenhum container (nem parado) usa. Serão baixadas de novo se um projeto precisar. Containers e volumes não são tocados.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			rows, err := dockerDF(ctx)
			if err != nil {
				return nil, err
			}
			return []Target{dockerTarget(rows["Images"], "Imagens")}, nil
		},
	},
	{
		ID: "docker-disk", Group: "Docker", Name: "Disco virtual do Docker (Docker.raw)", Risk: Info, Action: None,
		Description: "Todo o Docker vive dentro deste arquivo. Ele só devolve ao macOS o espaço que não usa mais enquanto o Docker Desktop está aberto: " +
			"abrir o app (e esperar alguns minutos depois de uma limpeza) já costuma encolhê-lo bastante. Para reduzir o limite máximo, use Docker Desktop › Settings › Resources.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			raw := e.H("Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw")
			if !exists(raw) {
				return nil, nil
			}
			t := Target{Label: "Docker.raw", Path: raw, Usage: fsize.Measure(ctx, raw), Modified: modTime(raw)}
			t.Reclaimable = 0
			out := []Target{t}
			rows, err := dockerDF(ctx)
			if err != nil {
				return out, notice("O Docker Desktop está fechado, e é ele quem devolve ao macOS o espaço livre dentro deste arquivo. Abra-o para encolher o Docker.raw e liberar as outras regras de Docker.")
			}
			// Volumes live inside Docker.raw: shown for context, not added to the total.
			v := dockerTarget(rows["Local Volumes"], "Volumes, dentro do Docker.raw (veja a regra de volumes)")
			v.Bytes, v.Reclaimable = 0, 0
			return append(out, v), nil
		},
	},

	// ── Package managers ─────────────────────────────────────────────────
	{
		ID: "pnpm-store", Group: "Gerenciadores de pacotes", Name: "Store do pnpm (pacotes órfãos)", Risk: Safe, Action: Command,
		Command:     []string{"pnpm", "store", "prune"},
		Description: "O pnpm guarda todo pacote já instalado. `pnpm store prune` remove só os que nenhum projeto referencia mais. \"Recuperável\" estima isso.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			p, err := run(ctx, 15*time.Second, "pnpm", "store", "path")
			if err != nil || p == "" {
				return nil, unavailable("pnpm não encontrado")
			}
			return unknownReclaim(e.measureAll(ctx, []string{filepath.Dir(p)}, nil),
				"no macOS o pnpm copia pacotes como clones APFS: quanto o prune libera só se sabe depois de rodar"), nil
		},
	},
	{
		ID: "pnpm-cache", Group: "Gerenciadores de pacotes", Name: "Cache de metadados do pnpm", Risk: Safe, Action: Delete,
		Description: "Metadados de registry e pacotes de `pnpm dlx`. Recriado sob demanda.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			return e.measureAll(ctx, existing(e.H("Library/Caches/pnpm")), nil), nil
		},
	},
	{
		ID: "npm-cache", Group: "Gerenciadores de pacotes", Name: "Cache do npm / npx", Risk: Safe, Action: Delete,
		Description: "Cache de downloads do npm e pacotes temporários do npx. Mesmo usando pnpm, ferramentas e `npx` enchem isso aqui.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			return e.measureAll(ctx, existing(e.H(".npm/_cacache"), e.H(".npm/_npx"), e.H(".npm/_logs"), e.H(".npm/_prebuilds")), nil), nil
		},
	},
	{
		ID: "homebrew", Group: "Gerenciadores de pacotes", Name: "Downloads antigos do Homebrew", Risk: Safe, Action: Command,
		Command:     []string{"brew", "cleanup", "--prune=all", "-s"},
		Description: "Instaladores baixados e versões antigas de fórmulas. Nada instalado é removido.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			p, err := run(ctx, 15*time.Second, "brew", "--cache")
			if err != nil {
				return nil, unavailable("Homebrew não encontrado")
			}
			return e.measureAll(ctx, existing(p), nil), nil
		},
	},
	{
		ID: "go-build-cache", Group: "Gerenciadores de pacotes", Name: "Cache de build do Go", Risk: Safe, Action: Command,
		Command:     []string{"go", "clean", "-cache"},
		Description: "Objetos compilados. O próximo `go build` recompila.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			p, err := run(ctx, 10*time.Second, "go", "env", "GOCACHE")
			if err != nil {
				return nil, unavailable("Go não encontrado")
			}
			return e.measureAll(ctx, existing(p), nil), nil
		},
	},
	{
		ID: "go-mod-cache", Group: "Gerenciadores de pacotes", Name: "Módulos baixados do Go", Risk: Review, Action: Command,
		Command:     []string{"go", "clean", "-modcache"},
		Description: "Dependências Go baixadas. Serão baixadas de novo no próximo build (precisa de internet).",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			p, err := run(ctx, 10*time.Second, "go", "env", "GOMODCACHE")
			if err != nil {
				return nil, unavailable("Go não encontrado")
			}
			return e.measureAll(ctx, existing(p), nil), nil
		},
	},
	{
		ID: "nvm-old", Group: "Gerenciadores de pacotes", Name: "Versões antigas do Node (nvm)", Risk: Review, Action: Delete,
		Description: "Versões instaladas pelo nvm que não são a padrão nem a ativa. Reinstale com `nvm install <versão>` se precisar.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			dir := e.H(".nvm/versions/node")
			paths, err := children(dir)
			if err != nil {
				return nil, nil
			}
			keep := nvmKeep(ctx, e, paths)
			var old []string
			for _, p := range paths {
				if !keep[filepath.Base(p)] {
					old = append(old, p)
				}
			}
			return e.measureAll(ctx, old, nil), nil
		},
	},
	{
		ID: "dot-cache", Group: "Gerenciadores de pacotes", Name: "Pasta ~/.cache", Risk: Review, Action: Delete,
		Description: "Cache genérico de ferramentas de linha de comando (modelos do Hugging Face, puppeteer, pre-commit…). Veja item por item.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			return e.childTargets(ctx, e.H(".cache"))
		},
	},

	// ── App caches ───────────────────────────────────────────────────────
	{
		ID: "user-caches", Group: "Caches de apps", Name: "Caches de aplicativos (~/Library/Caches)", Risk: Safe, Action: Delete,
		Description: "Cada app guarda cache aqui (Chrome, Spotify, Vercel CLI…). Feche o app antes; ele recria o que precisar.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			return e.childTargets(ctx, e.H("Library/Caches"), "pnpm", "ms-playwright", "Homebrew", "go-build")
		},
	},
	{
		ID: "playwright-old", Group: "Caches de apps", Name: "Navegadores antigos do Playwright", Risk: Safe, Action: Delete,
		Description: "Cada versão do Playwright baixa seus próprios navegadores e nunca apaga os anteriores. Mantém a versão mais nova de cada.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			paths, err := children(e.H("Library/Caches/ms-playwright"))
			if err != nil {
				return nil, nil
			}
			return e.measureAll(ctx, olderVersions(paths), nil), nil
		},
	},
	{
		ID: "electron-caches", Group: "Caches de apps", Name: "Caches de apps Electron / Chrome", Risk: Safe, Action: Delete,
		Description: "Pastas Cache, Code Cache, GPUCache e similares dentro de Application Support (Discord, Cursor, Slack, Chrome…). Feche o app antes.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			root := e.H("Library/Application Support")
			base := strings.Count(root, "/")
			var found []string
			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil || !d.IsDir() || ctx.Err() != nil {
					return nil
				}
				if electronCacheNames[d.Name()] {
					found = append(found, p)
					return fs.SkipDir
				}
				if strings.Count(p, "/")-base >= 5 {
					return fs.SkipDir
				}
				return nil
			})
			return e.measureAll(ctx, found, nil), nil
		},
	},
	{
		ID: "user-logs", Group: "Caches de apps", Name: "Logs de aplicativos", Risk: Safe, Action: Delete,
		Description: "Arquivos de log em ~/Library/Logs. Só servem para depurar problemas antigos.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			return e.childTargets(ctx, e.H("Library/Logs"), "macsweep")
		},
	},

	// ── Projects ─────────────────────────────────────────────────────────
	{
		ID: "node-modules-stale", Group: "Projetos", Name: "node_modules de projetos parados", Risk: Review, Action: Delete,
		Description: "Dependências de projetos sem alterações há tempo. Volta com `pnpm install`. Os arquivos .env e o código do projeto não são tocados: só a pasta node_modules. " +
			"Com pnpm o espaço liberado é menor que o tamanho mostrado, porque os arquivos são compartilhados com a store (clones APFS ou hard links).",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			var stale []string
			days := map[string]int{}
			for _, p := range e.findInProjects(ctx, map[string]bool{"node_modules": true}) {
				d := daysSince(projectLastTouched(filepath.Dir(p)))
				if d >= e.Cfg.StaleDays {
					stale = append(stale, p)
					days[p] = d
				}
			}
			return e.measureAll(ctx, stale, func(p string) string {
				return fmt.Sprintf("projeto sem alterações há %d dias", days[p])
			}), nil
		},
	},
	{
		ID: "build-artifacts", Group: "Projetos", Name: "Pastas de build (.next, .turbo, target…)", Risk: Review, Action: Delete,
		Description: "Saída de build e caches de frameworks. São recriadas no próximo `dev`/`build`.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			names := map[string]bool{".next": true, ".turbo": true, ".parcel-cache": true, ".svelte-kit": true, ".nuxt": true, ".angular": true, "target": true}
			return e.measureAll(ctx, e.findInProjects(ctx, names), func(p string) string {
				return fmt.Sprintf("projeto alterado há %d dias", daysSince(projectLastTouched(filepath.Dir(p))))
			}), nil
		},
	},

	// ── Xcode / iOS ──────────────────────────────────────────────────────
	{
		ID: "xcode-derived-data", Group: "Xcode e iOS", Name: "DerivedData do Xcode", Risk: Safe, Action: Delete,
		Description: "Builds intermediários do Xcode. Recriados no próximo build.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			return e.childTargets(ctx, e.H("Library/Developer/Xcode/DerivedData"))
		},
	},
	{
		ID: "simulators-unavailable", Group: "Xcode e iOS", Name: "Simuladores iOS indisponíveis", Risk: Safe, Action: Command,
		Command:     []string{"xcrun", "simctl", "delete", "unavailable"},
		Description: "Simuladores de versões de iOS que não estão mais instaladas. O tamanho mostrado é o de todos os simuladores; só os indisponíveis são apagados.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			dir := e.H("Library/Developer/CoreSimulator/Devices")
			if !exists(dir) {
				return nil, nil
			}
			return unknownReclaim(e.measureAll(ctx, []string{dir}, nil),
				"tamanho de todos os simuladores; só os indisponíveis são apagados"), nil
		},
	},
	{
		ID: "ios-device-support", Group: "Xcode e iOS", Name: "Símbolos de dispositivos (iOS DeviceSupport)", Risk: Review, Action: Delete,
		Description: "Baixados cada vez que um iPhone/Watch é conectado ao Xcode. Versões antigas raramente são úteis.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			var out []Target
			for _, d := range []string{"iOS DeviceSupport", "watchOS DeviceSupport", "tvOS DeviceSupport"} {
				t, _ := e.childTargets(ctx, e.H("Library/Developer/Xcode", d))
				out = append(out, t...)
			}
			return out, nil
		},
	},
	{
		ID: "ios-backups", Group: "Xcode e iOS", Name: "Backups de iPhone/iPad", Risk: Review, Action: Trash,
		Description: "Backups locais feitos pelo Finder. Vão para o Lixo (dá para recuperar) e só liberam espaço quando você esvaziar o Lixo.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			return e.childTargets(ctx, e.H("Library/Application Support/MobileSync/Backup"))
		},
	},

	// ── Your files ───────────────────────────────────────────────────────
	{
		ID: "downloads-old", Group: "Seus arquivos", Name: "Downloads antigos e grandes", Risk: Review, Action: Trash,
		Description: "Itens da pasta Downloads não modificados há meses. Vão para o Lixo.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			paths, err := children(e.H("Downloads"))
			if err != nil {
				return nil, permissionHint(err)
			}
			cut := time.Now().AddDate(0, 0, -e.Cfg.DownloadsDays)
			var old []string
			for _, p := range paths {
				if modTime(p).Before(cut) {
					old = append(old, p)
				}
			}
			min := int64(e.Cfg.DownloadsMinMB) << 20
			var out []Target
			for _, t := range e.measureAll(ctx, old, func(p string) string {
				return fmt.Sprintf("modificado há %d dias", daysSince(modTime(p)))
			}) {
				if t.Bytes >= min {
					out = append(out, t)
				}
			}
			return out, nil
		},
	},
	{
		ID: "large-files", Group: "Seus arquivos", Name: "Arquivos muito grandes", Risk: Review, Action: Trash,
		Description: "Qualquer arquivo acima do limite configurado (vídeos, ISOs, dumps, máquinas virtuais…). Vão para o Lixo.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			min := int64(e.Cfg.LargeFileMB) << 20
			skip := map[string]bool{
				e.H("Library/Containers"): true, e.H("Library/pnpm"): true, e.H(".Trash"): true,
				e.H("Library/Mobile Documents"): true, e.H("Library/Group Containers"): true,
				e.H("Library/Caches"): true, e.H(".npm"): true,
			}
			var found []string
			_ = filepath.WalkDir(e.Home, func(p string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return fs.SkipAll
				}
				if err != nil {
					return nil
				}
				if d.IsDir() {
					if skip[p] || d.Name() == "node_modules" || d.Name() == ".git" {
						return fs.SkipDir
					}
					return nil
				}
				if d.Type().IsRegular() {
					if fi, err := d.Info(); err == nil && fi.Size() >= min {
						found = append(found, p)
					}
				}
				return nil
			})
			return e.measureAll(ctx, found, func(p string) string {
				return fmt.Sprintf("modificado há %d dias", daysSince(modTime(p)))
			}), nil
		},
	},
	{
		ID: "trash", Group: "Seus arquivos", Name: "Lixo", Risk: Review, Action: Delete,
		Description: "Itens no Lixo ainda ocupam espaço até ele ser esvaziado. Apagar daqui é definitivo.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			if HasFullDiskAccess(e.Home) {
				return e.childTargets(ctx, e.H(".Trash"))
			}
			ts := e.measureAll(ctx, trash.Tracked(e.Home), func(string) string { return "enviado pelo macsweep" })
			return ts, notice("Sem Acesso Total ao Disco o macOS esconde o conteúdo do Lixo: aqui aparecem só os itens que o macsweep mandou para lá. " +
				"Para ver tudo, libere o acesso (aviso no topo da página) ou esvazie pelo Finder.")
		},
	},

	// ── Informational ────────────────────────────────────────────────────
	{
		ID: "snapshots", Group: "Sistema (só informação)", Name: "Snapshots locais do APFS", Risk: Info, Action: None,
		Description: "Boa parte do \"Dados do Sistema\" costuma ser isto. Snapshots com.apple.os.update são de atualizações do macOS: o sistema os remove quando a atualização termina (reiniciar ajuda). " +
			"Snapshots do Time Machine são apagados automaticamente quando falta espaço. O tamanho deles não é exposto pelo macOS.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			out, err := run(ctx, 15*time.Second, "tmutil", "listlocalsnapshots", "/")
			if err != nil && out == "" {
				return nil, unavailable("não foi possível listar os snapshots")
			}
			var ts []Target
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "Snapshots for") {
					continue
				}
				kind := "Time Machine"
				if strings.HasPrefix(line, "com.apple.os.update") {
					kind = "atualização do macOS: some depois de concluir/reiniciar"
				}
				ts = append(ts, Target{Label: line, Detail: kind})
			}
			return ts, nil
		},
	},
	{
		ID: "dev-tool-dirs", Group: "Ferramentas", Name: "Pastas de ferramentas de IA e toolchains", Risk: Review, Action: Trash,
		Description: "Sessões, histórico, extensões e toolchains de CLIs (Codex, Cursor, Gemini, Rust…). Se você não usa mais a ferramenta, mande a pasta para o Lixo; " +
			"se usa, ela perde login e histórico. Vão para o Lixo (dá para desfazer) e liberam espaço quando você esvaziar o Lixo. " +
			"A ~/.claude fica de fora: guarda a configuração e a memória do Claude Code.",
		find: func(ctx context.Context, e *Env) ([]Target, error) {
			var ps []string
			for _, d := range safety.TrashOnlyRel {
				ps = append(ps, e.H(d))
			}
			return e.measureAll(ctx, existing(ps...), func(p string) string { return toolDetail(e.Home, p) }), nil
		},
	},
}

var electronCacheNames = map[string]bool{
	"Cache": true, "Code Cache": true, "GPUCache": true, "CachedData": true, "DawnCache": true,
	"DawnGraphiteCache": true, "DawnWebGPUCache": true, "GrShaderCache": true, "ShaderCache": true,
	"CacheStorage": true, "CachedExtensionVSIXs": true, "component_crx_cache": true,
}

func existing(paths ...string) []string {
	var out []string
	for _, p := range paths {
		if p != "" && exists(p) {
			out = append(out, p)
		}
	}
	return out
}

var versionSuffix = regexp.MustCompile(`^(.*)-(\d+)$`)

// olderVersions returns every "name-1234" path except the highest number per name.
func olderVersions(paths []string) []string {
	type v struct {
		path string
		n    int
	}
	groups := map[string][]v{}
	for _, p := range paths {
		m := versionSuffix.FindStringSubmatch(filepath.Base(p))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		groups[m[1]] = append(groups[m[1]], v{p, n})
	}
	var out []string
	for _, g := range groups {
		sort.Slice(g, func(i, j int) bool { return g[i].n > g[j].n })
		for _, x := range g[1:] {
			out = append(out, x.path)
		}
	}
	return out
}

// nvmKeep returns the version folder names that must stay: nvm's default
// alias and the node currently on PATH.
func nvmKeep(ctx context.Context, e *Env, paths []string) map[string]bool {
	keep := map[string]bool{}
	if cur, err := run(ctx, 5*time.Second, "node", "--version"); err == nil {
		keep[cur] = true
	}
	alias, _ := os.ReadFile(e.H(".nvm/alias/default"))
	a := strings.TrimSpace(string(alias))
	if a == "" {
		return keep
	}
	if !strings.HasPrefix(a, "v") {
		a = "v" + a
	}
	best := ""
	for _, p := range paths {
		name := filepath.Base(p)
		if name == a || strings.HasPrefix(name, a+".") {
			if best == "" || semverLess(best, name) {
				best = name
			}
		}
	}
	if best != "" {
		keep[best] = true
	}
	return keep
}

func semverLess(a, b string) bool {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}
