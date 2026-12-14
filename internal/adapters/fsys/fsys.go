// Package fsys is the read-only filesystem adapter.
package fsys

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
	"github.com/isaacismaelx14/devsweep/internal/scan"
)

// OS implements scan.FileSystem on the real disk. os.ReadDir and os.Lstat never follow symlinks.
type OS struct{}

func (OS) ReadDir(dir string) ([]fs.DirEntry, error) { return os.ReadDir(dir) }
func (OS) Lstat(path string) (fs.FileInfo, error)    { return os.Lstat(path) }
func (OS) RealPath(path string) (string, error)      { return filepath.EvalSymlinks(path) }

// maxReadFile bounds ReadFile; it is meant for metadata and config files.
const maxReadFile = 16 << 20

// AccessTime returns path's atime (lstat: never follows a symlink at path).
func (OS) AccessTime(path string) (time.Time, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return time.Time{}, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, &fs.PathError{Op: "atime", Path: path, Err: errors.New("no stat data")}
	}
	return time.Unix(st.Atimespec.Unix()), nil
}

// ReadFile reads a small regular file. O_NOFOLLOW refuses a symlink at path itself.
func (OS) ReadFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxReadFile {
		return nil, &fs.PathError{Op: "read", Path: path, Err: errors.New("not a small regular file")}
	}
	return io.ReadAll(io.LimitReader(f, maxReadFile))
}

type inode struct {
	dev int32
	ino uint64
}

// shared is an entry with nlink > 1: the only kind of inode two paths can share.
type shared struct {
	key    inode
	blocks int64
}

// Sizer implements scan.Sizer.
//
// Measuring happens in two passes so that concurrency cannot change the result:
//  1. Walk all requests in parallel. Entries with nlink == 1 (and directories, which
//     cannot be hardlinked on APFS) are unique, so their blocks are summed directly;
//     entries with nlink > 1 are recorded.
//  2. Attribute recorded inodes sequentially in the caller's priority order: an inode
//     counts only for the first request in that order that contains it.
type Sizer struct{}

// NewSizer returns a Sizer.
func NewSizer() *Sizer { return &Sizer{} }

type acc struct {
	mu        sync.Mutex
	exclude   map[string]struct{}
	unique    int64
	hardlinks int
	shared    []shared
	errs      []error
}

// MeasureAll collects and attributes in request order.
func (s *Sizer) MeasureAll(reqs []scan.SizeRequest, jobs int) []scan.SizeResult {
	order := make([]int, len(reqs))
	for i := range order {
		order[i] = i
	}
	return s.Collect(reqs, jobs).Attribute(order)
}

// Collect walks every request with at most jobs concurrent directory walkers.
func (s *Sizer) Collect(reqs []scan.SizeRequest, jobs int) scan.SizeCollection {
	if jobs < 1 {
		jobs = 1
	}
	w := &walker{sem: make(chan struct{}, jobs-1)}
	accs := make([]*acc, len(reqs))
	for i, r := range reqs {
		a := &acc{exclude: make(map[string]struct{}, len(r.Exclude))}
		for _, e := range r.Exclude {
			a.exclude[filepath.Clean(e)] = struct{}{}
		}
		accs[i] = a
		root := r.Path
		w.spawn(func() { w.root(a, root) })
	}
	w.wg.Wait()
	for _, a := range accs {
		sort.Slice(a.errs, func(x, y int) bool { return a.errs[x].Error() < a.errs[y].Error() })
	}
	return collection(accs)
}

type collection []*acc

// Attribute counts each shared inode for the first request in priority order.
func (c collection) Attribute(priority []int) []scan.SizeResult {
	seen := make(map[inode]struct{})
	out := make([]scan.SizeResult, len(c))
	for _, i := range priority {
		a := c[i]
		u := a.unique
		for _, sh := range a.shared {
			if _, dup := seen[sh.key]; dup {
				continue
			}
			seen[sh.key] = struct{}{}
			u += sh.blocks
		}
		out[i] = scan.SizeResult{
			Usage: cleanup.Usage{Bytes: u, HardlinkedFiles: a.hardlinks},
			Errs:  append([]error(nil), a.errs...),
		}
	}
	return out
}

type walker struct {
	sem chan struct{}
	wg  sync.WaitGroup
}

// spawn runs fn on a new goroutine if a worker slot is free, else inline. Running
// inline when saturated bounds concurrency without risking deadlock.
func (w *walker) spawn(fn func()) {
	select {
	case w.sem <- struct{}{}:
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			defer func() { <-w.sem }()
			fn()
		}()
	default:
		fn()
	}
}

func (w *walker) root(a *acc, path string) {
	fi, err := os.Lstat(path)
	if err != nil {
		a.mu.Lock()
		a.errs = append(a.errs, err)
		a.mu.Unlock()
		return
	}
	var local acc
	local.add(fi)
	a.merge(&local)
	if fi.IsDir() {
		w.dir(a, path)
	}
}

func (w *walker) dir(a *acc, path string) {
	entries, err := os.ReadDir(path)
	var local acc
	var subdirs []string
	if err != nil {
		local.errs = append(local.errs, err)
	}
	for _, e := range entries {
		child := filepath.Join(path, e.Name())
		if _, excluded := a.exclude[child]; excluded {
			continue
		}
		info, err := e.Info() // lstat: never follows symlinks
		if err != nil {
			local.errs = append(local.errs, err)
			continue
		}
		local.add(info)
		if info.IsDir() {
			subdirs = append(subdirs, child)
		}
	}
	a.merge(&local)
	for _, sd := range subdirs {
		w.spawn(func() { w.dir(a, sd) })
	}
}

func (l *acc) add(fi fs.FileInfo) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	blocks := st.Blocks * 512
	if fi.IsDir() || st.Nlink <= 1 {
		l.unique += blocks
		return
	}
	if fi.Mode().IsRegular() {
		l.hardlinks++
	}
	l.shared = append(l.shared, shared{key: inode{dev: st.Dev, ino: st.Ino}, blocks: blocks})
}

func (a *acc) merge(l *acc) {
	a.mu.Lock()
	a.unique += l.unique
	a.hardlinks += l.hardlinks
	a.shared = append(a.shared, l.shared...)
	a.errs = append(a.errs, l.errs...)
	a.mu.Unlock()
}
