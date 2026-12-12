package gitrepo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/scan"
	"github.com/isaacismaelx14/devsweep/internal/testgit"
)

var _ scan.Git = Repo{}

func newRepo() Repo { return Repo{BaseEnv: testgit.Env()} }

func setup(t *testing.T) (root, main, wt string) {
	t.Helper()
	root = testgit.TempDir(t)
	main = filepath.Join(root, "main")
	wt = filepath.Join(root, "wts", "feature")
	testgit.InitRepo(t, main)
	testgit.AddWorktree(t, main, wt, "feature")
	return root, main, wt
}

func mtime(t *testing.T, path string) time.Time {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.ModTime()
}

func TestReadLinkOfLinkedWorktree(t *testing.T) {
	_, main, wt := setup(t)
	link, err := newRepo().ReadLink(wt)
	if err != nil {
		t.Fatal(err)
	}
	want := scan.WorktreeLink{
		GitFile:      filepath.Join(wt, ".git"),
		GitDir:       filepath.Join(main, ".git", "worktrees", "feature"),
		GitDirExists: true,
		Linked:       true,
	}
	if link != want {
		t.Fatalf("link = %+v, want %+v", link, want)
	}
}

func TestReadLinkResolvesRelativeGitDir(t *testing.T) {
	dir := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(dir, "wt", ".git"), "gitdir: ../meta/x\n")
	link, err := newRepo().ReadLink(filepath.Join(dir, "wt"))
	if err != nil {
		t.Fatal(err)
	}
	if link.GitDir != filepath.Join(dir, "meta", "x") || link.GitDirExists {
		t.Fatalf("link = %+v", link)
	}
}

func TestReadLinkRejectsMalformedFile(t *testing.T) {
	dir := testgit.TempDir(t)
	testgit.WriteFile(t, filepath.Join(dir, ".git"), "garbage\n")
	if _, err := newRepo().ReadLink(dir); err == nil {
		t.Fatal("expected error for malformed .git file")
	}
}

func TestSameBasenameWorktreesResolveToTheirOwnMetadata(t *testing.T) {
	root := testgit.TempDir(t)
	main := filepath.Join(root, "main")
	testgit.InitRepo(t, main)
	a := filepath.Join(root, "a", "feature")
	b := filepath.Join(root, "b", "feature")
	testgit.AddWorktree(t, main, a, "fa")
	testgit.AddWorktree(t, main, b, "fb")
	// Dirty only worktree a: if b were resolved by basename it would see a's changes.
	testgit.WriteFile(t, filepath.Join(a, "README"), "changed\n")

	r := newRepo()
	linkB, err := r.ReadLink(b)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(linkB.GitDir) != "feature1" {
		t.Fatalf("b metadata = %s, want .../feature1", linkB.GitDir)
	}
	md, err := r.ReadMetadata(linkB.GitDir)
	if err != nil {
		t.Fatal(err)
	}
	if md.BackLink != filepath.Join(b, ".git") {
		t.Fatalf("back link = %s, want %s", md.BackLink, filepath.Join(b, ".git"))
	}
	st, err := r.Status(b, linkB.GitDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Dirty != 0 {
		t.Fatalf("b dirty = %d, want 0", st.Dirty)
	}
	linkA, _ := r.ReadLink(a)
	stA, err := r.Status(a, linkA.GitDir)
	if err != nil || stA.Dirty != 1 {
		t.Fatalf("a dirty = %d (%v), want 1", stA.Dirty, err)
	}
}

func TestReadMetadata(t *testing.T) {
	_, main, wt := setup(t)
	testgit.Run(t, main, "worktree", "lock", "--reason", "on usb drive", wt)
	gitDir := filepath.Join(main, ".git", "worktrees", "feature")
	old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(gitDir, "logs", "HEAD"), old, old); err != nil {
		t.Fatal(err)
	}
	md, err := newRepo().ReadMetadata(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	if md.CommonDir != filepath.Join(main, ".git") {
		t.Errorf("common dir = %s", md.CommonDir)
	}
	if md.BackLink != filepath.Join(wt, ".git") {
		t.Errorf("back link = %s", md.BackLink)
	}
	if !md.Locked || md.LockReason != "on usb drive" {
		t.Errorf("locked = %v %q", md.Locked, md.LockReason)
	}
	if !md.Activity.At.Equal(old) || md.Activity.Source != "logs/HEAD" {
		t.Errorf("activity = %+v, want %v from logs/HEAD", md.Activity, old)
	}
}

func TestActivityIgnoresIndexMtime(t *testing.T) {
	_, main, _ := setup(t)
	gitDir := filepath.Join(main, ".git", "worktrees", "feature")
	old := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(gitDir, "logs", "HEAD"), old, old); err != nil {
		t.Fatal(err)
	}
	fresh := time.Now()
	if err := os.Chtimes(filepath.Join(gitDir, "index"), fresh, fresh); err != nil {
		t.Fatal(err)
	}
	md, err := newRepo().ReadMetadata(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	if !md.Activity.At.Equal(old) {
		t.Fatalf("activity = %v, want logs/HEAD mtime %v", md.Activity.At, old)
	}
}

func TestActivityFallsBackToHEAD(t *testing.T) {
	_, main, _ := setup(t)
	gitDir := filepath.Join(main, ".git", "worktrees", "feature")
	if err := os.RemoveAll(filepath.Join(gitDir, "logs")); err != nil {
		t.Fatal(err)
	}
	md, err := newRepo().ReadMetadata(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	if md.Activity.Source != "HEAD" || !md.Activity.At.Equal(mtime(t, filepath.Join(gitDir, "HEAD"))) {
		t.Fatalf("activity = %+v, want HEAD mtime", md.Activity)
	}
}

func TestRegistrations(t *testing.T) {
	root, main, wt := setup(t)
	other := filepath.Join(root, "other")
	testgit.AddWorktree(t, main, other, "other")
	regs, err := newRepo().Registrations(filepath.Join(main, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range regs {
		got[filepath.Base(r.MetaDir)] = r.GitFile
	}
	if got["feature"] != filepath.Join(wt, ".git") || got["other"] != filepath.Join(other, ".git") {
		t.Fatalf("registrations = %v", got)
	}
}

func TestRegistrationsWithoutWorktrees(t *testing.T) {
	dir := testgit.TempDir(t)
	testgit.InitRepo(t, dir)
	regs, err := newRepo().Registrations(filepath.Join(dir, ".git"))
	if err != nil || len(regs) != 0 {
		t.Fatalf("regs = %v, err = %v", regs, err)
	}
}

func TestStatusCountsChangesAndNewestEdit(t *testing.T) {
	_, main, wt := setup(t)
	gitDir := filepath.Join(main, ".git", "worktrees", "feature")
	r := newRepo()
	st, err := r.Status(wt, gitDir)
	if err != nil || st.Dirty != 0 || !st.NewestChange.IsZero() {
		t.Fatalf("clean status = %+v, %v", st, err)
	}
	testgit.WriteFile(t, filepath.Join(wt, "README"), "edited\n")
	testgit.WriteFile(t, filepath.Join(wt, "new dir", "file.txt"), "x")
	edit := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(wt, "README"), edit, edit); err != nil {
		t.Fatal(err)
	}
	older := edit.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(wt, "new dir"), older, older); err != nil {
		t.Fatal(err)
	}
	st, err = r.Status(wt, gitDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Dirty != 2 || !st.NewestChange.Equal(edit) {
		t.Fatalf("status = %+v, want 2 changes, newest %v", st, edit)
	}
}

func TestStatusDoesNotRewriteIndex(t *testing.T) {
	_, main, wt := setup(t)
	gitDir := filepath.Join(main, ".git", "worktrees", "feature")
	index := filepath.Join(gitDir, "index")
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(index, old, old); err != nil {
		t.Fatal(err)
	}
	// Same content, new mtime: a normal `git status` refreshes the stat cache and rewrites the index.
	touched := time.Now().Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(wt, "README"), touched, touched); err != nil {
		t.Fatal(err)
	}
	if _, err := newRepo().Status(wt, gitDir); err != nil {
		t.Fatal(err)
	}
	if got := mtime(t, index); !got.Equal(old) {
		t.Fatalf("index mtime changed to %v; Status must be read-only", got)
	}

	// Control: prove the setup would have caught the bug.
	cmd := exec.Command("git", "-C", wt, "status", "--porcelain")
	cmd.Env = testgit.Env()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if mtime(t, index).Equal(old) {
		t.Skip("this git version does not refresh the index on status; control inconclusive")
	}
}

func TestStatusFailsOnMissingGitDir(t *testing.T) {
	_, _, wt := setup(t)
	if _, err := newRepo().Status(wt, filepath.Join(wt, "nope")); err == nil {
		t.Fatal("expected error")
	}
}
