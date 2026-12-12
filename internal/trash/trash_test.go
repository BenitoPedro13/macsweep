package trash

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMoveAndTracked(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".Trash"), 0o755)
	for _, d := range []string{"tool/sub", "other/tool"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	os.WriteFile(filepath.Join(home, "tool/sub/f"), []byte("x"), 0o644)

	if err := Move(home, filepath.Join(home, "tool")); err != nil {
		t.Fatal(err)
	}
	// Same base name: must not overwrite the first item.
	if err := Move(home, filepath.Join(home, "other/tool")); err != nil {
		t.Fatal(err)
	}
	got := Tracked(home)
	if len(got) != 2 || !slices.Contains(got, filepath.Join(home, ".Trash/tool")) {
		t.Fatalf("tracked = %v", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".Trash/tool/sub/f")); err != nil {
		t.Fatal("content was not moved intact")
	}

	// Items emptied from the Trash disappear from the record.
	os.RemoveAll(filepath.Join(home, ".Trash/tool"))
	if got := Tracked(home); len(got) != 1 {
		t.Fatalf("after emptying, tracked = %v", got)
	}
}
