package scan

import (
	"io/fs"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

// FileSystem is read-only access to the disk. Implementations must not follow symlinks
// in ReadDir/Lstat.
type FileSystem interface {
	ReadDir(dir string) ([]fs.DirEntry, error)
	Lstat(path string) (fs.FileInfo, error)
	// RealPath resolves symlinks in an existing path.
	RealPath(path string) (string, error)
	// ReadFile reads a small regular file and never follows a symlink at path.
	ReadFile(path string) ([]byte, error)
	// AccessTime returns path's atime without following a symlink at path.
	AccessTime(path string) (time.Time, error)
}

// NodeLocator finds the node the user's shell runs.
type NodeLocator interface {
	// ActiveNode returns the symlink-resolved path of the node on PATH, or "" when
	// there is none.
	ActiveNode() (string, error)
}

// SizeRequest is one tree to measure; Exclude lists subtrees to skip.
type SizeRequest struct {
	Path    string
	Exclude []string
}

// SizeResult is the unique size of one request. Errs are sorted.
type SizeResult struct {
	Usage cleanup.Usage
	Errs  []error
}

// Sizer measures unique allocated bytes in two steps, so the expensive walk can start
// before verdicts (and therefore attribution priority) are known.
type Sizer interface {
	// Collect walks every request with at most jobs concurrent walkers.
	Collect(reqs []SizeRequest, jobs int) SizeCollection
}

// SizeCollection attributes collected inodes. Each (device, inode) pair is counted
// once, for the first request in priority order that contains it, whatever the
// concurrency used to collect. Results are indexed like the requests.
type SizeCollection interface {
	Attribute(priority []int) []SizeResult
}

// WorktreeLink is what a directory's `.git` file says.
type WorktreeLink struct {
	// GitFile is the absolute path of the `.git` file itself.
	GitFile string
	// GitDir is the absolute metadata dir declared by `gitdir: ...`.
	GitDir       string
	GitDirExists bool
	// Linked is true when GitDir has a commondir file (a linked worktree, not a submodule).
	Linked bool
}

// Metadata is read from a git metadata dir without running git.
type Metadata struct {
	GitDir    string
	CommonDir string
	// BackLink is the content of <gitdir>/gitdir: the `.git` file path git believes owns it.
	BackLink   string
	Locked     bool
	LockReason string
	// Activity comes from logs/HEAD (fallback HEAD) mtime, never from the index.
	Activity cleanup.Activity
}

// Registration is one entry of <common-dir>/worktrees/*.
type Registration struct {
	MetaDir string
	// GitFile is the content of <MetaDir>/gitdir.
	GitFile string
}

// GitStatus is the result of a read-only `git status`.
type GitStatus struct {
	Dirty        int
	NewestChange time.Time
}

// Git reads repository metadata and status.
type Git interface {
	ReadLink(worktreeDir string) (WorktreeLink, error)
	ReadMetadata(gitDir string) (Metadata, error)
	Registrations(commonDir string) ([]Registration, error)
	// Status must not write to the repository (no index refresh).
	Status(workTree, gitDir string) (GitStatus, error)
}

// ProcessLister returns running processes and their working directories.
type ProcessLister interface {
	List() ([]cleanup.Process, error)
}

// PnpmRunners finds installed pnpm executables that run offline and asks each, from
// the home directory, which store it uses.
type PnpmRunners interface {
	// Discover returns the runners whose store path is known, sorted, plus the errors
	// of runners that could not report one.
	Discover(home string) ([]cleanup.PnpmRunner, []error)
	// StorePath asks one runner for its store path again.
	StorePath(r cleanup.PnpmRunner, home string) (string, error)
}
