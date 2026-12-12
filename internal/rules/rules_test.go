package rules

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BenitoPedro13/macsweep/internal/config"
)

func TestOlderVersions(t *testing.T) {
	got := olderVersions([]string{
		"/c/chromium-1234", "/c/chromium-1259", "/c/chromium-1255",
		"/c/chromium_headless_shell-1259", "/c/chromium_headless_shell-1200",
		"/c/webkit-2405", "/c/.links",
	})
	slices.Sort(got)
	want := []string{"/c/chromium-1234", "/c/chromium-1255", "/c/chromium_headless_shell-1200"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestSemverLess(t *testing.T) {
	if !semverLess("v24.9.0", "v24.19.0") || semverLess("v24.22.2", "v24.22.0") {
		t.Fatal("semver comparison is wrong")
	}
}

func TestParseDockerSize(t *testing.T) {
	cases := map[string]int64{"1.5GB": 1_500_000_000, "800MB (60%)": 800_000_000, "12kB": 12_000, "0B": 0, "": 0}
	for in, want := range cases {
		if got := parseDockerSize(in); got != want {
			t.Errorf("parseDockerSize(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestNvmKeepsDefaultAlias(t *testing.T) {
	home := t.TempDir()
	e := &Env{Home: home}
	os.MkdirAll(e.H(".nvm/alias"), 0o755)
	os.WriteFile(e.H(".nvm/alias/default"), []byte("24\n"), 0o644)
	var paths []string
	for _, v := range []string{"v24.19.0", "v24.22.2", "v22.1.0"} {
		paths = append(paths, filepath.Join(home, ".nvm/versions/node", v))
	}
	keep := nvmKeep(context.Background(), e, paths)
	if !keep["v24.22.2"] || keep["v24.19.0"] {
		t.Fatalf("unexpected keep set %v", keep)
	}
}

func TestFindInProjectsSkipsNestedAndSource(t *testing.T) {
	home := t.TempDir()
	for _, d := range []string{
		"Documents/a/node_modules/x/node_modules/y",
		"Documents/a/src",
		"Documents/b/.next/cache",
		"Documents/b/.git/objects",
	} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	e := &Env{Home: home, Cfg: config.Defaults()}
	got := e.findInProjects(context.Background(), map[string]bool{"node_modules": true, ".next": true})
	for i := range got {
		got[i], _ = filepath.Rel(home, got[i])
	}
	slices.Sort(got)
	want := []string{"Documents/a/node_modules", "Documents/b/.next"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
