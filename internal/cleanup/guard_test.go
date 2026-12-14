package cleanup

import (
	"strings"
	"testing"
)

func guardEnv() GuardEnv {
	return GuardEnv{Roots: []string{"/Users/u/Development", "/Users/u/work"}, Home: "/Users/u"}
}

func dirTarget(kind Kind, path string) Target {
	return Target{Kind: kind, Path: path, Exists: true, IsDir: true}
}

func worktreeTarget(path string) Target {
	t := dirTarget(KindWorktree, path)
	t.LinkedWorktree, t.BackLinkOK, t.MainRepo = true, true, "/Users/u/Development/app"
	return t
}

func TestCheckRemovable(t *testing.T) {
	tests := []struct {
		name   string
		target Target
		env    func(*GuardEnv)
		refuse string // empty means allowed
	}{
		{name: "node_modules under a root", target: dirTarget(KindNodeModules, "/Users/u/Development/app/node_modules")},
		{name: "node_modules under second root", target: dirTarget(KindNodeModules, "/Users/u/work/x/node_modules")},
		{name: "linked worktree under a root", target: worktreeTarget("/Users/u/Development/app-wt")},
		{name: "known cache", target: dirTarget(KindCache, "/Users/u/.cache/uv")},
		{name: "double dots inside a name are fine", target: dirTarget(KindNodeModules, "/Users/u/Development/a..b/node_modules")},

		{name: "empty path", target: dirTarget(KindNodeModules, ""), refuse: "absolute"},
		{name: "relative path", target: dirTarget(KindNodeModules, "app/node_modules"), refuse: "absolute"},
		{name: "dot dot segment", target: dirTarget(KindNodeModules, "/Users/u/Development/app/../node_modules"), refuse: "clean"},
		{name: "unclean double slash", target: dirTarget(KindNodeModules, "/Users/u/Development//app/node_modules"), refuse: "clean"},
		{name: "filesystem root", target: dirTarget(KindNodeModules, "/"), refuse: "protected"},
		{name: "home dir", target: dirTarget(KindCache, "/Users/u"), refuse: "protected"},
		{name: "a scan root itself", target: worktreeTarget("/Users/u/Development"), refuse: "protected"},
		{name: "missing path", target: Target{Kind: KindNodeModules, Path: "/Users/u/Development/a/node_modules"}, refuse: "no longer exists"},
		{name: "symlink", target: Target{Kind: KindNodeModules, Path: "/Users/u/Development/a/node_modules", Exists: true, IsSymlink: true}, refuse: "symlink"},
		{name: "regular file", target: Target{Kind: KindNodeModules, Path: "/Users/u/Development/a/node_modules", Exists: true}, refuse: "not a directory"},
		{name: "symlink in a parent", target: func() Target {
			t := dirTarget(KindNodeModules, "/Users/u/Development/a/node_modules")
			t.SymlinkInParents = true
			return t
		}(), refuse: "symlink"},
		{name: "outside every root", target: dirTarget(KindNodeModules, "/Users/u/Desktop/node_modules"), refuse: "outside"},
		{name: "sibling with root prefix", target: dirTarget(KindNodeModules, "/Users/u/Development2/node_modules"), refuse: "outside"},
		{name: "no roots in plan", target: dirTarget(KindNodeModules, "/Users/u/Development/a/node_modules"),
			env: func(e *GuardEnv) { e.Roots = nil }, refuse: "outside"},
		{name: "node_modules basename mismatch", target: dirTarget(KindNodeModules, "/Users/u/Development/app/src"), refuse: "node_modules"},
		{name: "node_modules lookalike basename", target: dirTarget(KindNodeModules, "/Users/u/Development/app/node_modules_old"), refuse: "node_modules"},
		{name: "worktree no longer linked", target: func() Target {
			t := worktreeTarget("/Users/u/Development/app-wt")
			t.LinkedWorktree = false
			return t
		}(), refuse: "linked worktree"},
		{name: "worktree back link mismatch", target: func() Target {
			t := worktreeTarget("/Users/u/Development/app-wt")
			t.BackLinkOK = false
			return t
		}(), refuse: "points back"},
		{name: "worktree without main repo", target: func() Target {
			t := worktreeTarget("/Users/u/Development/app-wt")
			t.MainRepo = ""
			return t
		}(), refuse: "main repo"},
		{name: "cache path not in known list", target: dirTarget(KindCache, "/Users/u/.npm"), refuse: "known cache"},
		{name: "cache under a root but unknown", target: dirTarget(KindCache, "/Users/u/Development/cache"), refuse: "known cache"},
		{name: "cache for another home", target: dirTarget(KindCache, "/Users/other/.cache/uv"), refuse: "known cache"},
		{name: "cache without home", target: dirTarget(KindCache, "/Users/u/.cache/uv"),
			env: func(e *GuardEnv) { e.Home = "" }, refuse: "home"},
		{name: "unknown kind", target: dirTarget(Kind("docker"), "/Users/u/Development/x"), refuse: "kind"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := guardEnv()
			if tt.env != nil {
				tt.env(&env)
			}
			err := CheckRemovable(tt.target, env)
			if tt.refuse == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("allowed, want refusal mentioning %q", tt.refuse)
			}
			if !strings.Contains(err.Error(), tt.refuse) {
				t.Errorf("refusal %q does not mention %q", err, tt.refuse)
			}
		})
	}
}

func TestGuardPnpmStore(t *testing.T) {
	env := GuardEnv{Roots: []string{"/r"}, Home: "/h"}
	ok := Target{Kind: KindPnpmStore, Path: "/h/Library/pnpm/store/v10", Exists: true, IsDir: true}
	if err := CheckRemovable(ok, env); err != nil {
		t.Fatalf("store version dir outside roots must pass: %v", err)
	}
	bad := ok
	bad.Path = "/h/Library/pnpm/store"
	if err := CheckRemovable(bad, env); err == nil {
		t.Fatal("the store root is not a version dir")
	}
	link := ok
	link.IsSymlink = true
	if err := CheckRemovable(link, env); err == nil {
		t.Fatal("symlinked store must be refused")
	}
}
