package nodeenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/isaacismaelx14/devsweep/internal/scan"
)

var _ scan.NodeLocator = Locator{}

func TestActiveNodeResolvesSymlinks(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	real := filepath.Join(dir, ".nvm", "versions", "node", "v25.8.0", "bin", "node")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "node")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	got, err := Locator{LookPath: func(string) (string, error) { return link, nil }}.ActiveNode()
	if err != nil || got != real {
		t.Fatalf("got %q, %v; want %q", got, err, real)
	}
}

func TestNoNodeOnPath(t *testing.T) {
	got, err := Locator{LookPath: func(string) (string, error) { return "", exec.ErrNotFound }}.ActiveNode()
	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}
