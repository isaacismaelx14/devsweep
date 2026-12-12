// Package fsys is the read-only filesystem adapter.
package fsys

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

// OS implements scan.FileSystem on the real disk. os.ReadDir and os.Lstat never follow symlinks.
type OS struct{}

func (OS) ReadDir(dir string) ([]fs.DirEntry, error) { return os.ReadDir(dir) }
func (OS) Lstat(path string) (fs.FileInfo, error)    { return os.Lstat(path) }
func (OS) RealPath(path string) (string, error)      { return filepath.EvalSymlinks(path) }

type inode struct {
	dev int32
	ino uint64
}

// Sizer implements scan.Sizer. It remembers every inode it has counted, so hardlinks
// (pnpm) and repeated paths are only counted once across a whole scan.
type Sizer struct {
	seen map[inode]struct{}
}

// NewSizer returns a Sizer with an empty inode set.
func NewSizer() *Sizer { return &Sizer{seen: make(map[inode]struct{})} }

// Measure returns the unique allocated bytes under path, skipping excluded subtrees.
func (s *Sizer) Measure(path string, exclude []string) (cleanup.Usage, []error) {
	skip := make(map[string]struct{}, len(exclude))
	for _, e := range exclude {
		skip[filepath.Clean(e)] = struct{}{}
	}
	var u cleanup.Usage
	var errs []error
	fi, err := os.Lstat(path)
	if err != nil {
		return u, []error{err}
	}
	s.walk(path, fi, skip, &u, &errs)
	return u, errs
}

func (s *Sizer) walk(path string, fi fs.FileInfo, skip map[string]struct{}, u *cleanup.Usage, errs *[]error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	if fi.Mode().IsRegular() && st.Nlink > 1 {
		u.HardlinkedFiles++
	}
	key := inode{dev: st.Dev, ino: st.Ino}
	if _, dup := s.seen[key]; dup {
		return
	}
	s.seen[key] = struct{}{}
	u.Bytes += st.Blocks * 512
	if !fi.IsDir() {
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		*errs = append(*errs, err)
		return
	}
	for _, e := range entries {
		child := filepath.Join(path, e.Name())
		if _, excluded := skip[child]; excluded {
			continue
		}
		info, err := e.Info()
		if err != nil {
			*errs = append(*errs, err)
			continue
		}
		s.walk(child, info, skip, u, errs)
	}
}
