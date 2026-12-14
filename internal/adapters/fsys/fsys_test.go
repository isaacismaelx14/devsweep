package fsys

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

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

func link(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(from, to); err != nil {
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

func measure(t *testing.T, jobs int, reqs ...scan.SizeRequest) []scan.SizeResult {
	t.Helper()
	res := NewSizer().MeasureAll(reqs, jobs)
	if len(res) != len(reqs) {
		t.Fatalf("got %d results for %d requests", len(res), len(reqs))
	}
	return res
}

func req(path string, exclude ...string) scan.SizeRequest {
	return scan.SizeRequest{Path: path, Exclude: exclude}
}

func TestMeasureSumsAllocatedBlocks(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.bin"), 10_000)
	write(t, filepath.Join(root, "sub", "b.bin"), 50_000)

	for _, jobs := range []int{1, 8} {
		got := measure(t, jobs, req(root))[0]
		if len(got.Errs) > 0 {
			t.Fatal(got.Errs)
		}
		want := allocated(t, root, filepath.Join(root, "a.bin"), filepath.Join(root, "sub"), filepath.Join(root, "sub", "b.bin"))
		if got.Usage.Bytes != want {
			t.Fatalf("jobs %d: bytes = %d, want %d", jobs, got.Usage.Bytes, want)
		}
	}
}

func TestSharedInodeGoesToEarlierRequest(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	write(t, filepath.Join(a, "big"), 200_000)
	link(t, filepath.Join(a, "big"), filepath.Join(b, "big"))

	for _, jobs := range []int{1, 8} {
		res := measure(t, jobs, req(b), req(a))
		if res[0].Usage.Bytes < 200_000 || res[1].Usage.Bytes != allocated(t, a) {
			t.Fatalf("jobs %d: first request must own the shared file: %+v", jobs, res)
		}
		if res[0].Usage.HardlinkedFiles != 1 || res[1].Usage.HardlinkedFiles != 1 {
			t.Fatalf("jobs %d: hardlinked counts = %+v", jobs, res)
		}
	}
}

func TestHardlinksWithinOneRequestCountOnce(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "x"), 100_000)
	link(t, filepath.Join(root, "x"), filepath.Join(root, "d", "y"))
	got := measure(t, 4, req(root))[0]
	if want := allocated(t, root, filepath.Join(root, "x"), filepath.Join(root, "d")); got.Usage.Bytes != want {
		t.Fatalf("bytes = %d, want %d", got.Usage.Bytes, want)
	}
}

// Many dirs and cross-request hardlinks: results must not depend on the worker count.
func TestResultsIndependentOfJobs(t *testing.T) {
	root := t.TempDir()
	var reqs []scan.SizeRequest
	for i := range 6 {
		dir := filepath.Join(root, fmt.Sprintf("c%d", i))
		for j := range 30 {
			write(t, filepath.Join(dir, fmt.Sprintf("d%d", j%7), fmt.Sprintf("f%d", j)), 1000*(j+1))
		}
		if i > 0 {
			link(t, filepath.Join(root, "c0", "d0", "f0"), filepath.Join(dir, "shared"))
			link(t, filepath.Join(root, fmt.Sprintf("c%d", i-1), "d1", "f1"), filepath.Join(dir, "chain"))
		}
		reqs = append(reqs, req(dir))
	}
	want := measure(t, 1, reqs...)
	for _, jobs := range []int{2, 8, 32} {
		for range 5 {
			if got := measure(t, jobs, reqs...); !reflect.DeepEqual(got, want) {
				t.Fatalf("jobs %d differs:\n got %+v\nwant %+v", jobs, got, want)
			}
		}
	}
}

func TestMeasureSkipsExcludedPaths(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "keep.bin"), 4096)
	write(t, filepath.Join(root, "node_modules", "x.bin"), 500_000)

	got := measure(t, 4, req(root, filepath.Join(root, "node_modules")))[0]
	if got.Usage.Bytes != allocated(t, root, filepath.Join(root, "keep.bin")) {
		t.Fatalf("excluded subtree was counted: %d", got.Usage.Bytes)
	}
}

func TestMeasureDoesNotFollowSymlinks(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "huge.bin"), 1_000_000)
	root := t.TempDir()
	l := filepath.Join(root, "link")
	if err := os.Symlink(outside, l); err != nil {
		t.Fatal(err)
	}
	got := measure(t, 4, req(root), req(l))
	if got[0].Usage.Bytes != allocated(t, root, l) {
		t.Fatalf("symlink target was counted: %d", got[0].Usage.Bytes)
	}
	if got[1].Usage.Bytes != 0 {
		t.Fatalf("a symlink request counts only the link, already owned by the first request: %d", got[1].Usage.Bytes)
	}
}

func TestMeasureReportsPermissionErrorsAndContinues(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	root := t.TempDir()
	write(t, filepath.Join(root, "ok.bin"), 4096)
	for _, name := range []string{"locked1", "locked2"} {
		locked := filepath.Join(root, name)
		write(t, filepath.Join(locked, "secret.bin"), 4096)
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	}

	got := measure(t, 8, req(root))[0]
	if len(got.Errs) != 2 || !errors.Is(got.Errs[0], fs.ErrPermission) {
		t.Fatalf("errs = %v, want two permission errors", got.Errs)
	}
	if got.Errs[0].Error() > got.Errs[1].Error() {
		t.Fatalf("errors must be sorted for deterministic output: %v", got.Errs)
	}
	if got.Usage.Bytes < allocated(t, filepath.Join(root, "ok.bin")) {
		t.Fatalf("readable files should still be counted, got %d", got.Usage.Bytes)
	}
}

func TestMissingRequestPathIsAnError(t *testing.T) {
	got := measure(t, 2, req(filepath.Join(t.TempDir(), "gone")))[0]
	if len(got.Errs) != 1 || !errors.Is(got.Errs[0], fs.ErrNotExist) || got.Usage.Bytes != 0 {
		t.Fatalf("result = %+v", got)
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

func TestAttributePriorityIsIndependentOfRequestOrder(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	write(t, filepath.Join(a, "big"), 200_000)
	link(t, filepath.Join(a, "big"), filepath.Join(b, "big"))

	coll := NewSizer().Collect([]scan.SizeRequest{req(a), req(b)}, 4)
	res := coll.Attribute([]int{1, 0})
	if res[1].Usage.Bytes < 200_000 || res[0].Usage.Bytes != allocated(t, a) {
		t.Fatalf("priority [b, a] must give b the shared inode: %+v", res)
	}
	again := coll.Attribute([]int{0, 1})
	if again[0].Usage.Bytes < 200_000 || again[1].Usage.Bytes != allocated(t, b) {
		t.Fatalf("attribution must be repeatable with another priority: %+v", again)
	}
}

func TestOSReadFileReadsOnlyRegularFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "package.json"), 10)
	if b, err := (OS{}).ReadFile(filepath.Join(dir, "package.json")); err != nil || len(b) != 10 {
		t.Fatalf("got %d bytes, %v", len(b), err)
	}
	if err := os.Symlink(filepath.Join(dir, "package.json"), filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := (OS{}).ReadFile(filepath.Join(dir, "link.json")); err == nil {
		t.Fatal("ReadFile must not follow symlinks")
	}
	if _, err := (OS{}).ReadFile(dir); err == nil {
		t.Fatal("ReadFile must refuse directories")
	}
}

func TestOSAccessTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node")
	write(t, path, 1)
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, when, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := (OS{}).AccessTime(path)
	if err != nil || !got.Equal(when) {
		t.Fatalf("atime = %v, %v; want %v", got, err, when)
	}
}
