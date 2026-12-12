// Package safety is the last gate before anything is removed. Every delete and
// every move to the Trash goes through Guard.Check, whatever rule asked for it.
//
// The rules are deliberately conservative: it is always better to refuse a
// deletion (the user can do it by hand) than to lose a client's .env file.
package safety

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BenitoPedro13/macsweep/internal/config"
)

// Paths (relative to home) that are never deleted, nor anything inside them,
// nor any folder that contains them.
var protectedRel = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".config", ".kube", ".docker", ".netrc",
	".npmrc", ".yarnrc", ".pgpass", ".password-store", ".local",
	// Claude Code keeps its configuration and memory here, and is likely the
	// tool running macsweep.
	".claude", ".agents", ".vscode",
	"Library/Keychains", "Library/Preferences", "Library/Mobile Documents",
	"Library/Mail", "Library/Messages", "Library/Group Containers", "Library/Containers",
	"Library/Cookies", "Library/Accounts", "Library/Safari", "Library/LaunchAgents",
	"Library/Logs/macsweep",
}

// Tool folders the user may retire, but only to the Trash: they can hold login
// tokens, so a permanent delete is never done in one step.
var TrashOnlyRel = []string{
	".jcode", ".codex", ".cursor", ".gemini", ".opencode", ".rustup", ".cargo", ".bun", ".ollama",
}

// Folders that may have things deleted inside them, but are never deleted themselves.
var containerRel = []string{
	"", "Documents", "Desktop", "Downloads", "Pictures", "Movies", "Music", "Applications",
	"Library", "Library/Caches", "Library/Application Support", "Library/Logs",
	"Library/Developer", "Library/Developer/Xcode", ".Trash", ".npm", ".cache", "go", ".nvm",
	".nvm/versions", ".nvm/versions/node",
}

// Inside project roots only these folder names may be permanently deleted:
// they are build output or installed dependencies that a command regenerates.
var regenerable = map[string]bool{
	"node_modules": true, ".next": true, ".turbo": true, ".parcel-cache": true,
	".svelte-kit": true, ".nuxt": true, ".angular": true, "target": true,
}

type Guard struct {
	home         string
	protected    []string
	containers   []string
	projectRoots []string
	trashOnly    []string
}

func New(home string, cfg config.Config) *Guard {
	g := &Guard{home: home}
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(home, p)
	}
	for _, p := range protectedRel {
		g.protected = append(g.protected, abs(p))
	}
	for _, p := range cfg.ExtraProtected {
		g.protected = append(g.protected, abs(p))
	}
	for _, p := range TrashOnlyRel {
		g.trashOnly = append(g.trashOnly, abs(p))
	}
	for _, p := range containerRel {
		g.containers = append(g.containers, abs(p))
	}
	for _, p := range cfg.ProjectRoots {
		g.projectRoots = append(g.projectRoots, abs(p))
		g.containers = append(g.containers, abs(p))
	}
	return g
}

// within reports whether path is parent itself or inside it.
func within(path, parent string) bool {
	return path == parent || strings.HasPrefix(path, parent+string(filepath.Separator))
}

// Check returns an error explaining why path must not be removed.
// trash=true means the item goes to the Trash (recoverable), false means a
// permanent delete, which also requires the folder to hold no secrets.
func (g *Guard) Check(path string, trash bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("caminho inválido: %q", path)
	}
	if !within(path, g.home) || path == g.home {
		return errors.New("fora da sua pasta pessoal")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return errors.New("é um link simbólico")
	}
	for _, p := range g.protected {
		if within(path, p) || within(p, path) {
			return fmt.Errorf("protegido (%s)", strings.TrimPrefix(p, g.home+"/"))
		}
	}
	for _, c := range g.containers {
		if within(c, path) {
			return errors.New("é uma pasta-raiz que contém outras coisas")
		}
	}
	if trash {
		return nil
	}
	for _, t := range g.trashOnly {
		if within(path, t) {
			return errors.New("pasta de ferramenta: só pode ir para o Lixo, não ser apagada direto")
		}
	}
	base := filepath.Base(path)
	for _, root := range g.projectRoots {
		if within(path, root) {
			if !regenerable[base] {
				return errors.New("dentro de uma pasta de projetos: só node_modules e pastas de build podem ser apagados")
			}
			if base == "target" {
				if _, err := os.Stat(filepath.Join(filepath.Dir(path), "Cargo.toml")); err != nil {
					return errors.New("pasta target sem Cargo.toml ao lado")
				}
			}
		}
	}
	// Packages inside node_modules are third-party code, never the user's
	// secrets, and scanning them is slow; everything else is scanned.
	// Items already in the Trash were put there by the user on purpose.
	if base == "node_modules" || within(path, filepath.Join(g.home, ".Trash")) {
		return nil
	}
	if found := findSecret(path); found != "" {
		return fmt.Errorf("contém um arquivo que parece segredo ou repositório: %s", strings.TrimPrefix(found, g.home+"/"))
	}
	return nil
}

// FindSecret returns the first secret-looking file or repository inside root
// (node_modules skipped), or "" if there is none.
func FindSecret(root string) string { return findSecret(root) }

func findSecret(root string) string {
	var found string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		// Installed packages are third-party code, not the user's secrets.
		if d.IsDir() && d.Name() == "node_modules" {
			return fs.SkipDir
		}
		if LooksSecret(d.Name(), d.IsDir()) {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// LooksSecret flags names that usually hold credentials or real work.
func LooksSecret(name string, isDir bool) bool {
	n := strings.ToLower(name)
	if isDir {
		return n == ".git" || n == ".ssh" || n == ".gnupg"
	}
	if n == ".env" || strings.HasPrefix(n, ".env.") || strings.HasSuffix(n, ".env") {
		return true
	}
	for _, s := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".ppk", ".kdbx", ".ovpn"} {
		if strings.HasSuffix(n, s) {
			return true
		}
	}
	for _, p := range []string{"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "service-account"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	switch n {
	case "credentials", "credentials.json", "secrets.json", "secrets.yaml", "secrets.yml",
		"auth.json", "token.json", "tokens.json",
		".netrc", ".npmrc", "npmrc", ".pgpass", ".htpasswd":
		return true
	}
	return false
}
