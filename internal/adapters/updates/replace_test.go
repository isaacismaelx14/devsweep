package updates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplaceSwapsTheFileAtomically(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "devsweep")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (Replacer{}).Replace(target, []byte("new")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new" {
		t.Errorf("content = %q", got)
	}
	info, _ := os.Stat(target)
	if info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestReplaceFailsWithoutTouchingTheTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "devsweep")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	err := (Replacer{}).Replace(target, []byte("new"))
	if err == nil {
		t.Skip("directory permissions are not enforced here (running as root?)")
	}
	for _, want := range []string{target, "reinstall", "permission"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old" {
		t.Errorf("target changed to %q after a failed replace", got)
	}
}
