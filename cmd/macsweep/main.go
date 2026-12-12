// macsweep finds what is filling a Mac's disk and cleans what is safe to clean.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/BenitoPedro13/macsweep/internal/clean"
	"github.com/BenitoPedro13/macsweep/internal/config"
	"github.com/BenitoPedro13/macsweep/internal/fsize"
	"github.com/BenitoPedro13/macsweep/internal/rules"
	"github.com/BenitoPedro13/macsweep/internal/safety"
	"github.com/BenitoPedro13/macsweep/internal/schedule"
	"github.com/BenitoPedro13/macsweep/internal/web"
)

// version is set at release time with -ldflags "-X main.version=v0.1.0".
var version = "dev"

const usage = `macsweep: descubra o que ocupa seu disco e limpe o que é seguro.

Uso:
  macsweep                      resumo do disco
  macsweep serve [--port N]     abre a interface no navegador
  macsweep scan [regra...]      mede todas as regras (ou só as indicadas)
  macsweep clean regra... [--yes]
                                limpa as regras indicadas (sem --yes só mostra o plano)
  macsweep tree [caminho]       tamanho de cada item de uma pasta
  macsweep rules                lista as regras
  macsweep auto                 roda as regras automáticas (usado pelo agendamento)
  macsweep schedule install [--weekday 0-6] [--hour 0-23]
  macsweep schedule uninstall | status
  macsweep config               cria/mostra o arquivo de configuração
  macsweep version              versão instalada

Flags comuns: --json (scan, clean)
`

func main() {
	extendPath()
	home, _ := os.UserHomeDir()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "aviso: config inválida (%v), usando padrões\n", err)
	}
	env := &rules.Env{Home: home, Cfg: cfg}
	guard := safety.New(home, cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	args := os.Args[1:]
	cmd := "status"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "status":
		status(env)
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		port := fs.Int("port", cfg.Port, "porta local")
		noOpen := fs.Bool("no-open", false, "não abrir o navegador")
		fs.Parse(args)
		srv := web.New(env, guard, *port)
		fmt.Println("macsweep rodando em", srv.URL(), "(Ctrl+C para sair)")
		if !*noOpen {
			go func() { time.Sleep(300 * time.Millisecond); exec.Command("open", srv.URL()).Run() }()
		}
		die(srv.ListenAndServe())
	case "scan":
		fs := flag.NewFlagSet("scan", flag.ExitOnError)
		asJSON := fs.Bool("json", false, "saída JSON")
		fs.Parse(args)
		results := scanRules(ctx, env, selectRules(fs.Args()), !*asJSON)
		if *asJSON {
			printJSON(results)
			return
		}
		printScan(results)
	case "clean":
		fs := flag.NewFlagSet("clean", flag.ExitOnError)
		yes := fs.Bool("yes", false, "executar de verdade")
		asJSON := fs.Bool("json", false, "saída JSON")
		fs.Parse(reorder(args))
		if fs.NArg() == 0 {
			die(fmt.Errorf("diga quais regras limpar (veja `macsweep rules`)"))
		}
		cleanRules(ctx, env, guard, selectRules(fs.Args()), !*yes, *asJSON)
	case "tree":
		p := home
		if len(args) > 0 {
			p, _ = filepath.Abs(args[0])
		}
		tree(ctx, p)
	case "rules":
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tRISCO\tAÇÃO\tAUTO\tNOME")
		for _, r := range rules.All {
			fmt.Fprintf(w, "%s\t%s\t%s\t%v\t%s\n", r.ID, r.Risk, r.Action, contains(cfg.AutoRules, r.ID), r.Name)
		}
		w.Flush()
	case "auto":
		auto(ctx, env, guard)
	case "schedule":
		scheduleCmd(home, args)
	case "config":
		p, err := config.WriteDefaults()
		die(err)
		fmt.Println("Arquivo de configuração:", p)
		printJSON(cfg)
	case "version", "--version", "-v":
		fmt.Println("macsweep", buildVersion())
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

// launchd starts jobs with a minimal PATH; add the usual tool locations so
// pnpm, brew, docker and go are found.
func extendPath() {
	home, _ := os.UserHomeDir()
	extra := []string{
		"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, "Library/pnpm"),
		filepath.Join(home, "Library/pnpm/bin"), filepath.Join(home, "go/bin"),
		"/Applications/Docker.app/Contents/Resources/bin",
	}
	if d, err := os.ReadFile(filepath.Join(home, ".nvm/alias/default")); err == nil {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm/versions/node", "v"+strings.TrimPrefix(strings.TrimSpace(string(d)), "v")+"*", "bin"))
		if len(matches) > 0 {
			sort.Strings(matches)
			extra = append(extra, matches[len(matches)-1])
		}
	}
	os.Setenv("PATH", os.Getenv("PATH")+":"+strings.Join(extra, ":"))
}

func selectRules(ids []string) []*rules.Rule {
	if len(ids) == 0 {
		return rules.All
	}
	var out []*rules.Rule
	for _, id := range ids {
		r := rules.ByID(id)
		if r == nil {
			die(fmt.Errorf("regra desconhecida: %s (veja `macsweep rules`)", id))
		}
		out = append(out, r)
	}
	return out
}

// reorder lets flags come after positional args: `clean npm-cache --yes`.
func reorder(args []string) []string {
	var flags, rest []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(flags, rest...)
}

func scanRules(ctx context.Context, env *rules.Env, rs []*rules.Rule, progress bool) []rules.Result {
	out := make([]rules.Result, len(rs))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for i, r := range rs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = r.Scan(ctx, env)
			if progress {
				mu.Lock()
				done++
				fmt.Fprintf(os.Stderr, "\r  escaneando %d/%d…", done, len(rs))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if progress {
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
	return out
}

func printScan(results []rules.Result) {
	sort.SliceStable(results, func(i, j int) bool { return results[i].Bytes > results[j].Bytes })
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(w, "TAMANHO\tRECUPERÁVEL\t RISCO\t REGRA\t ")
	var safe int64
	for _, r := range results {
		note := ""
		switch {
		case r.Unavailable != "":
			note = "(" + r.Unavailable + ")"
		case r.Error != "":
			note = "(erro: " + r.Error + ")"
		}
		recl := human(r.Reclaimable)
		if r.ReclaimableUnknown {
			recl = "?"
			if r.Reclaimable > 0 {
				recl = human(r.Reclaimable) + " + ?"
			}
		}
		if r.Rule.Risk == rules.Info {
			recl = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t %s\t %s\t %s\n", human(r.Bytes), recl, r.Rule.Risk, r.Rule.ID, note)
		if r.Rule.Risk == rules.Safe && r.Unavailable == "" {
			safe += r.Reclaimable
		}
	}
	w.Flush()
	fmt.Printf("\nSeguro para limpar agora: ~%s (+ o que o pnpm store prune liberar). Use `macsweep serve` para revisar item a item.\n", human(safe))
}

func cleanRules(ctx context.Context, env *rules.Env, guard *safety.Guard, rs []*rules.Rule, dryRun, asJSON bool) {
	var reports []clean.Report
	for _, res := range scanRules(ctx, env, rs, !asJSON) {
		rep, err := clean.Run(ctx, env.Home, guard, res, nil, dryRun)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", res.Rule.ID, err)
			continue
		}
		reports = append(reports, rep)
		if asJSON {
			continue
		}
		fmt.Printf("\n%s (%s, ~%s)\n", res.Rule.Name, res.Rule.Action, human(rep.Estimated))
		for _, o := range rep.Outcomes {
			mark := "  · "
			switch {
			case o.Refused != "":
				mark = "  ✗ recusado: " + o.Refused + " — "
			case o.Error != "":
				mark = "  ✗ erro: " + o.Error + " — "
			case o.Done:
				mark = "  ✓ "
			}
			fmt.Printf("%s%s  (%s)\n", mark, o.Label, human(o.Estimated))
		}
		if !dryRun {
			fmt.Printf("  liberado no disco: %s\n", human(max(rep.FreedDisk, 0)))
		}
	}
	if asJSON {
		printJSON(reports)
	} else if dryRun {
		fmt.Println("\nNada foi apagado. Rode de novo com --yes para executar.")
	}
}

func auto(ctx context.Context, env *rules.Env, guard *safety.Guard) {
	fmt.Println("==", time.Now().Format(time.RFC3339))
	_, before, _ := fsize.Free(env.Home)
	var rs []*rules.Rule
	for _, id := range env.Cfg.AutoRules {
		r := rules.ByID(id)
		switch {
		case r == nil:
			fmt.Println("regra desconhecida na config:", id)
		case r.Risk != rules.Safe:
			fmt.Println("ignorada (a limpeza automática só roda regras seguras):", id)
		default:
			rs = append(rs, r)
		}
	}
	for _, res := range scanRules(ctx, env, rs, false) {
		if res.Unavailable != "" || len(res.Targets) == 0 || (res.Reclaimable == 0 && !res.ReclaimableUnknown) {
			fmt.Printf("%-24s pulada %s\n", res.Rule.ID, res.Unavailable)
			continue
		}
		rep, err := clean.Run(ctx, env.Home, guard, res, nil, false)
		if err != nil {
			fmt.Printf("%-24s erro: %v\n", res.Rule.ID, err)
			continue
		}
		fmt.Printf("%-24s ~%s\n", res.Rule.ID, human(rep.Estimated))
	}
	_, after, _ := fsize.Free(env.Home)
	msg := fmt.Sprintf("Liberou %s. Livre agora: %s.", human(max(after-before, 0)), human(after))
	if after < int64(env.Cfg.LowDiskGB)*1e9 {
		msg += " Disco ainda quase cheio: abra `macsweep serve` para revisar."
	}
	fmt.Println(msg)
	notify(msg)
}

func notify(msg string) {
	exec.Command("osascript",
		"-e", "on run argv",
		"-e", `display notification (item 1 of argv) with title "macsweep"`,
		"-e", "end run", msg).Run()
}

func scheduleCmd(home string, args []string) {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("schedule install", flag.ExitOnError)
		weekday := fs.Int("weekday", 0, "dia da semana (0 = domingo)")
		hour := fs.Int("hour", 11, "hora")
		fs.Parse(args[1:])
		bin, err := os.Executable()
		die(err)
		bin, _ = filepath.EvalSymlinks(bin)
		if strings.Contains(bin, "go-build") {
			die(fmt.Errorf("instale o binário antes (`go install ./cmd/macsweep`): o agendamento não pode apontar para um `go run` temporário"))
		}
		p, err := schedule.Install(home, bin, clean.LogDir(home), *weekday, *hour)
		die(err)
		fmt.Printf("Agendado: toda semana (dia %d) às %dh.\n  agente: %s\n  log:    %s\n", *weekday, *hour, p, filepath.Join(clean.LogDir(home), "auto.log"))
	case "uninstall":
		die(schedule.Uninstall(home))
		fmt.Println("Agendamento removido.")
	default:
		fmt.Println("Agendamento:", schedule.Status(home))
	}
}

func status(env *rules.Env) {
	total, free, err := fsize.Free(env.Home)
	die(err)
	used := total - free
	fmt.Printf("Disco: %s usados de %s · %s livres (%.0f%% cheio)\n", human(used), human(total), human(free), float64(used)/float64(total)*100)
	if free < int64(env.Cfg.LowDiskGB)*1e9 {
		fmt.Println("⚠  Pouco espaço livre.")
	}
	fmt.Println("Agendamento:", schedule.Status(env.Home))
	fmt.Println("\n`macsweep scan` para medir tudo, `macsweep serve` para a interface.")
}

func tree(ctx context.Context, p string) {
	kids, err := fsize.Children(ctx, p)
	die(err)
	sort.Slice(kids, func(i, j int) bool { return kids[i].Bytes > kids[j].Bytes })
	var total, errs int64
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	for i, k := range kids {
		total += k.Bytes
		errs += k.Errors
		if i < 40 && k.Bytes > 0 {
			name := k.Name
			if k.IsDir {
				name += "/"
			}
			fmt.Fprintf(w, "%10s\t%s\n", human(k.Bytes), name)
		}
	}
	w.Flush()
	fmt.Printf("%10s\ttotal de %s\n", human(total), p)
	if errs > 0 {
		fmt.Printf("(%d itens sem permissão de leitura)\n", errs)
	}
}

// buildVersion prefers the -ldflags version, then the module version that
// `go install …@vX` records in the binary.
func buildVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

func human(n int64) string {
	if n < 0 {
		return "-" + human(-n)
	}
	f := float64(n)
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if f < 1000 {
			if u == "B" {
				return fmt.Sprintf("%.0f %s", f, u)
			}
			return fmt.Sprintf("%.1f %s", f, u)
		}
		f /= 1000
	}
	return fmt.Sprintf("%.1f TB", f)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}
