package cleanup

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Target is what is known about a path right before removing it.
type Target struct {
	Kind      Kind
	Path      string
	Exists    bool
	IsDir     bool
	IsSymlink bool
	// SymlinkInParents is true when the path's parent does not resolve to itself.
	SymlinkInParents bool
	// LinkedWorktree: the .git file resolves to existing linked-worktree metadata.
	LinkedWorktree bool
	// BackLinkOK: that metadata's gitdir file points back at this path.
	BackLinkOK bool
	MainRepo   string
}

// GuardEnv is the context a removal must stay within.
type GuardEnv struct {
	Roots []string
	Home  string
	// NvmDir is $NVM_DIR; nvm_node targets must be direct children of its versions/node.
	NvmDir string
}

// CheckRemovable is the last line of defence before anything is removed. It returns
// an error describing why the target must not be touched, or nil.
func CheckRemovable(t Target, env GuardEnv) error {
	p := t.Path
	if !filepath.IsAbs(p) {
		return errors.New("path is not absolute")
	}
	if filepath.Clean(p) != p || hasDotDot(p) {
		return errors.New("path is not clean (contains .. or redundant separators)")
	}
	if p == "/" || p == filepath.Clean(env.Home) {
		return errors.New("refusing protected path (filesystem root or home)")
	}
	for _, r := range env.Roots {
		if p == filepath.Clean(r) {
			return errors.New("refusing protected path (a scan root itself)")
		}
	}
	switch t.Kind {
	case KindWorktree, KindNodeModules, KindCache, KindPnpmStore, KindNvmNode:
	default:
		return fmt.Errorf("unknown kind %q", t.Kind)
	}
	switch {
	case !t.Exists:
		return errors.New("path no longer exists")
	case t.IsSymlink:
		return errors.New("path is a symlink")
	case !t.IsDir:
		return errors.New("path is not a directory")
	case t.SymlinkInParents:
		return errors.New("a parent directory is a symlink")
	}

	if t.Kind == KindNvmNode {
		if env.NvmDir == "" {
			return errors.New("NVM_DIR unknown; cannot verify the version path")
		}
		if filepath.Dir(p) != filepath.Join(filepath.Clean(env.NvmDir), "versions", "node") {
			return errors.New("not a direct child of $NVM_DIR/versions/node")
		}
		if !IsNvmVersionDir(filepath.Base(p)) {
			return errors.New("basename is not an nvm version (vX.Y.Z)")
		}
		return nil
	}
	if t.Kind == KindPnpmStore {
		// Stores live outside the scan roots; apply separately verifies that a pnpm
		// reports this exact path as its store before pruning.
		if !IsStoreVersionDir(filepath.Base(p)) {
			return errors.New("basename is not a pnpm store version (vN)")
		}
		return nil
	}
	if t.Kind == KindCache {
		if env.Home == "" {
			return errors.New("home directory unknown; cannot verify cache path")
		}
		for _, c := range KnownCaches(env.Home) {
			if c.Path == p {
				return nil
			}
		}
		return errors.New("not a known cache path under the current home")
	}

	if !underAnyRoot(p, env.Roots) {
		return errors.New("path is outside the plan's roots")
	}
	switch t.Kind {
	case KindNodeModules:
		if filepath.Base(p) != "node_modules" {
			return errors.New("basename is not node_modules")
		}
	case KindWorktree:
		switch {
		case !t.LinkedWorktree:
			return errors.New("no longer a linked worktree")
		case !t.BackLinkOK:
			return errors.New("worktree metadata no longer points back at this path")
		case t.MainRepo == "":
			return errors.New("main repo unknown")
		}
	}
	return nil
}

func hasDotDot(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func underAnyRoot(p string, roots []string) bool {
	for _, r := range roots {
		r = filepath.Clean(r)
		if strings.HasPrefix(p, strings.TrimSuffix(r, "/")+"/") {
			return true
		}
	}
	return false
}
