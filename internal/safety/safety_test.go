package safety

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BenitoPedro13/macsweep/internal/config"
)

// fakeHome builds a throwaway home directory with the given files.
func fakeHome(t *testing.T, files ...string) (string, *Guard) {
	t.Helper()
	home := t.TempDir()
	home, _ = filepath.EvalSymlinks(home)
	for _, f := range files {
		p := filepath.Join(home, f)
		if strings.HasSuffix(f, "/") {
			os.MkdirAll(p, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	return home, New(home, config.Defaults())
}

func TestCheck(t *testing.T) {
	home, g := fakeHome(t,
		"Library/Caches/com.app/blob",
		"Library/Caches/leaky/.env",
		"Library/Caches/keys/server.pem",
		"Library/Caches/repo/.git/HEAD",
		"Documents/client/.env.local",
		"Documents/client/node_modules/pkg/index.js",
		"Documents/client/node_modules/pkg/.env",
		"Documents/client/.next/cache/x",
		"Documents/client/src/app.ts",
		"Documents/rust/target/debug/bin",
		"Documents/rust/Cargo.toml",
		"Library/Caches/tool/lib/node_modules/npm/.npmrc",
		".nvm/versions/node/v1/etc/npmrc",
		".nvm/versions/node/v2/lib/node_modules/npm/.npmrc",
		"Documents/other/target/x",
		".ssh/id_ed25519",
		".config/gh/hosts.yml",
		"Library/Keychains/login.keychain-db",
		"Downloads/big.iso",
		".Trash/old-project/.env",
		".jcode/sessions/a.json",
		".claude/settings.json",
	)
	link := filepath.Join(home, "Library/Caches/link")
	os.Symlink(filepath.Join(home, ".ssh"), link)

	cases := []struct {
		path  string
		trash bool
		ok    bool
	}{
		{"Library/Caches/com.app", false, true},
		{"Library/Caches/tool", false, true},    // .npmrc only inside a package
		{".nvm/versions/node/v1", false, false}, // global npmrc may hold a token
		{".nvm/versions/node/v2", false, true},
		{"Library/Caches/leaky", false, false},         // contains .env
		{"Library/Caches/keys", false, false},          // contains .pem
		{"Library/Caches/repo", false, false},          // contains .git
		{"Library/Caches/link", false, false},          // symlink
		{"Library/Caches", false, false},               // container itself
		{"Library", false, false},                      // container
		{"Documents/client/node_modules", false, true}, // regenerable
		{"Documents/client/.next", false, true},        // regenerable
		{"Documents/client/src", false, false},         // source code
		{"Documents/client", false, false},             // whole project
		{"Documents/client/.env.local", false, false},  // the secret itself
		{"Documents/rust/target", false, true},         // has Cargo.toml
		{"Documents/other/target", false, false},       // no Cargo.toml
		{".ssh", false, false},
		{".ssh/id_ed25519", true, false},
		{".config/gh", false, false},
		{"Library/Keychains", true, false},
		{"Downloads/big.iso", true, true},
		{"Downloads", true, false},
		{".Trash/old-project", false, true}, // already trashed by the user
		{".jcode", true, true},              // retired tool: Trash only
		{".jcode", false, false},
		{".jcode/sessions", false, false},
		{".claude", true, false}, // always protected
	}
	for _, c := range cases {
		err := g.Check(filepath.Join(home, c.path), c.trash)
		if (err == nil) != c.ok {
			t.Errorf("Check(%s, trash=%v) = %v, want ok=%v", c.path, c.trash, err, c.ok)
		}
	}

	for _, p := range []string{"/etc", home, home + "/../x", "relative/path"} {
		if g.Check(p, true) == nil {
			t.Errorf("Check(%q) should refuse", p)
		}
	}
}

func TestExtraProtected(t *testing.T) {
	home := t.TempDir()
	home, _ = filepath.EvalSymlinks(home)
	os.MkdirAll(filepath.Join(home, "Library/Caches/keepme"), 0o755)
	cfg := config.Defaults()
	cfg.ExtraProtected = []string{"Library/Caches/keepme"}
	if New(home, cfg).Check(filepath.Join(home, "Library/Caches/keepme"), false) == nil {
		t.Fatal("extra protected path was allowed")
	}
}

func TestLooksSecret(t *testing.T) {
	yes := []string{".env", ".env.production", "prod.env", "id_rsa", "id_ed25519.pub", "cert.pem", "app.key", "credentials.json", "auth.json", ".npmrc", "service-account-prod.json"}
	no := []string{"index.js", "environment.ts", "keyboard.png", "README.md", "envelope.svg"}
	for _, n := range yes {
		if !LooksSecret(n, false) {
			t.Errorf("%s should look secret", n)
		}
	}
	for _, n := range no {
		if LooksSecret(n, false) {
			t.Errorf("%s should not look secret", n)
		}
	}
}
