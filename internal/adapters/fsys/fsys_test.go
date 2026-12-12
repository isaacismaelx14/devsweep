package fsys

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/isaacismaelx14/devsweep/internal/scan"
)

var (
	_ scan.FileSystem = OS{}
	_ scan.Sizer      = (*Sizer)(nil)
)

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func allocated(t *testing.T, paths ...string) int64 {
	t.Helper()
	var total int64
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		total += fi.Sys().(*syscall.Stat_t).Blocks * 512
	}
	return total
}

func TestMeasureSumsAllocatedBlocks(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.bin"), 10_000)
	write(t, filepath.Join(root, "sub", "b.bin"), 50_000)

	got, errs := NewSizer().Measure(root, nil)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	want := allocated(t, root, filepath.Join(root, "a.bin"), filepath.Join(root, "sub"), filepath.Join(root, "sub", "b.bin"))
	if got.Bytes != want {
		t.Fatalf("bytes = %d, want %d", got.Bytes, want)
	}
}

func TestHardlinksCountedOnceAcrossCandidates(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	write(t, filepath.Join(a, "big"), 200_000)
	if err := os.MkdirAll(b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(a, "big"), filepath.Join(b, "big")); err != nil {
		t.Fatal(err)
	}
	s := NewSizer()
	ua, _ := s.Measure(a, nil)
	ub, _ := s.Measure(b, nil)

	if ua.Bytes < 200_000 {
		t.Fatalf("first candidate should own the shared file, got %d", ua.Bytes)
	}
	if ub.Bytes != allocated(t, b) {
		t.Fatalf("second candidate should count only its dir inode, got %d", ub.Bytes)
	}
	if ua.HardlinkedFiles != 1 || ub.HardlinkedFiles != 1 {
		t.Fatalf("hardlinked files = %d/%d, want 1/1", ua.HardlinkedFiles, ub.HardlinkedFiles)
	}
}

func TestMeasureSkipsExcludedPaths(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "keep.bin"), 4096)
	write(t, filepath.Join(root, "node_modules", "x.bin"), 500_000)

	got, _ := NewSizer().Measure(root, []string{filepath.Join(root, "node_modules")})
	if got.Bytes != allocated(t, root, filepath.Join(root, "keep.bin")) {
		t.Fatalf("excluded subtree was counted: %d", got.Bytes)
	}
}

func TestMeasureDoesNotFollowSymlinks(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "huge.bin"), 1_000_000)
	root := t.TempDir()
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	got, _ := NewSizer().Measure(root, nil)
	if got.Bytes != allocated(t, root, link) {
		t.Fatalf("symlink target was counted: %d", got.Bytes)
	}
}

func TestMeasureReportsPermissionErrorsAndContinues(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	root := t.TempDir()
	write(t, filepath.Join(root, "ok.bin"), 4096)
	locked := filepath.Join(root, "locked")
	write(t, filepath.Join(locked, "secret.bin"), 4096)
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	got, errs := NewSizer().Measure(root, nil)
	if len(errs) != 1 || !errors.Is(errs[0], fs.ErrPermission) {
		t.Fatalf("errs = %v, want one permission error", errs)
	}
	if got.Bytes < allocated(t, filepath.Join(root, "ok.bin")) {
		t.Fatalf("readable files should still be counted, got %d", got.Bytes)
	}
}

func TestOSReadDirDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	entries, err := OS{}.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, err = %v", entries, err)
	}
	if entries[0].Type()&fs.ModeSymlink == 0 {
		t.Fatal("symlink entry must be reported as a symlink, not a dir")
	}
}
