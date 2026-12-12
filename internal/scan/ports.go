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
}

// Sizer measures unique allocated bytes. One Sizer is used per scan so that each
// (device, inode) pair is counted once across all candidates.
type Sizer interface {
	Measure(path string, exclude []string) (cleanup.Usage, []error)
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
