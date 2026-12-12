// Package scan is the use case: walk the roots, gather facts through ports,
// classify every candidate with the domain rules and return a Plan. It never
// modifies anything on disk.
package scan

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

// SchemaVersion is the version of the Plan contract.
const SchemaVersion = 1

// ErrorKind classifies a non-fatal scan error.
type ErrorKind string

const (
	ErrPermission ErrorKind = "permission"
	ErrNotFound   ErrorKind = "not_found"
	ErrOther      ErrorKind = "other"
)

// ScanError is a path that could not be read; the scan continued without it.
type ScanError struct {
	Path    string
	Kind    ErrorKind
	Message string
}

// Options configures one scan.
type Options struct {
	Roots  []string
	Home   string
	Policy cleanup.Policy
	Now    time.Time
}

// Plan is the result of a scan.
type Plan struct {
	SchemaVersion int
	GeneratedAt   time.Time
	Roots         []string
	Policy        cleanup.Policy
	Candidates    []cleanup.Candidate
	Totals        cleanup.Totals
	Errors        []ScanError
}

// HasPermissionErrors reports whether any path was denied by the OS.
func (p Plan) HasPermissionErrors() bool {
	for _, e := range p.Errors {
		if e.Kind == ErrPermission {
			return true
		}
	}
	return false
}

// Service wires the ports used by a scan.
type Service struct {
	FS       FileSystem
	Git      Git
	Procs    ProcessLister
	NewSizer func() Sizer
}

func newRunner(s Service, o Options) *runner {
	return &runner{
		svc:     s,
		opts:    o,
		skip:    map[string]struct{}{},
		claimed: map[string]struct{}{},
		plan: Plan{
			SchemaVersion: SchemaVersion,
			GeneratedAt:   o.Now,
			Policy:        o.Policy,
			Roots:         []string{},
			Candidates:    []cleanup.Candidate{},
			Errors:        []ScanError{},
		},
	}
}

// Classify re-classifies a single path from scratch with the same rules and pipeline
// as Run, without walking or measuring. Bytes is left at zero. It returns an error
// when the path is not something Run would report under o.Roots / o.Home.
func (s Service) Classify(o Options, kind cleanup.Kind, path string) (cleanup.Candidate, error) {
	path = filepath.Clean(path)
	r := newRunner(s, o)
	switch kind {
	case cleanup.KindCache:
		var spec *cleanup.CacheSpec
		for _, c := range r.existingCaches() {
			if c.Path == path {
				spec = &c
			}
		}
		if spec == nil {
			return cleanup.Candidate{}, fmt.Errorf("%s is not an existing known cache", path)
		}
		r.classifyCaches([]cleanup.CacheSpec{*spec})
	case cleanup.KindWorktree:
		if _, err := r.rootOf(path); err != nil {
			return cleanup.Candidate{}, err
		}
		fi, err := s.FS.Lstat(filepath.Join(path, ".git"))
		if err != nil {
			return cleanup.Candidate{}, err
		}
		if own := r.enterRepo(path, fs.FileInfoToDirEntry(fi), nil); own == nil || own.kind != cleanup.OwnerWorktree {
			return cleanup.Candidate{}, fmt.Errorf("%s is not a linked worktree", path)
		}
		r.listProcesses()
		r.classifyWorktrees()
	case cleanup.KindNodeModules:
		if filepath.Base(path) != "node_modules" {
			return cleanup.Candidate{}, fmt.Errorf("%s is not a node_modules directory", path)
		}
		root, err := r.rootOf(path)
		if err != nil {
			return cleanup.Candidate{}, err
		}
		fi, err := s.FS.Lstat(path)
		if err != nil {
			return cleanup.Candidate{}, err
		}
		if !fi.IsDir() {
			return cleanup.Candidate{}, fmt.Errorf("%s is not a directory", path)
		}
		r.nms = []*nodeModules{{path: path, owner: r.ownerOf(filepath.Dir(path), root)}}
		r.listProcesses()
		r.readMainRepos()
		r.classifyWorktrees()
		r.classifyNodeModules()
	default:
		return cleanup.Candidate{}, fmt.Errorf("unknown kind %q", kind)
	}
	for _, p := range r.pending {
		if p.cand.Kind == kind && p.cand.Path == path {
			c := p.cand
			c.ID = cleanup.NewID(kind, path)
			return c, nil
		}
	}
	return cleanup.Candidate{}, fmt.Errorf("%s was not classified", path)
}

// rootOf returns the root strictly containing path.
func (r *runner) rootOf(path string) (string, error) {
	for _, root := range r.opts.Roots {
		root = filepath.Clean(root)
		if path != root && within(path, root) {
			return root, nil
		}
	}
	return "", fmt.Errorf("%s is outside the scan roots", path)
}

// ownerOf finds the nearest repo root at or above dir, but not above root: the same
// owner the walk would have assigned.
func (r *runner) ownerOf(dir, root string) *owner {
	for d := dir; ; d = filepath.Dir(d) {
		if fi, err := r.svc.FS.Lstat(filepath.Join(d, ".git")); err == nil {
			if own := r.enterRepo(d, fs.FileInfoToDirEntry(fi), nil); own != nil {
				return own
			}
		}
		if d == root || d == filepath.Dir(d) {
			break
		}
	}
	return &owner{path: dir, kind: cleanup.OwnerPlain}
}

// Run performs a read-only scan.
func (s Service) Run(o Options) Plan {
	r := newRunner(s, o)
	caches := r.existingCaches()
	for _, root := range r.resolveRoots() {
		r.walk(root, nil)
	}
	r.listProcesses()
	r.readMainRepos()
	r.classifyWorktrees()
	r.classifyMissingRegistrations()
	r.classifyNodeModules()
	r.classifyCaches(caches)
	r.measure()

	cands := make([]cleanup.Candidate, 0, len(r.pending))
	for _, p := range r.pending {
		p.cand.ID = cleanup.NewID(p.cand.Kind, p.cand.Path)
		cands = append(cands, p.cand)
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].Path != cands[j].Path {
			return cands[i].Path < cands[j].Path
		}
		return cands[i].Kind < cands[j].Kind
	})
	r.plan.Candidates = cands
	r.plan.Totals = cleanup.Summarize(cands)
	return r.plan
}

type mainRepo struct {
	path   string
	gitDir string
	md     Metadata
	status GitStatus
	regs   []Registration
}

type worktree struct {
	path   string
	link   WorktreeLink
	facts  cleanup.WorktreeFacts
	status GitStatus
}

type owner struct {
	path string
	kind cleanup.OwnerKind
	main *mainRepo
	wt   *worktree
}

type nodeModules struct {
	path  string
	owner *owner
}

type pending struct {
	cand    cleanup.Candidate
	measure bool
}

type runner struct {
	svc     Service
	opts    Options
	plan    Plan
	skip    map[string]struct{}
	claimed map[string]struct{}

	mains     []*mainRepo
	worktrees []*worktree
	nms       []*nodeModules
	pending   []*pending

	procs      []cleanup.Process
	procsKnown bool
}

func (r *runner) addErr(path string, err error) {
	kind := ErrOther
	switch {
	case errors.Is(err, fs.ErrPermission):
		kind = ErrPermission
	case errors.Is(err, fs.ErrNotExist):
		kind = ErrNotFound
	}
	var pe *fs.PathError
	if errors.As(err, &pe) && pe.Path != "" {
		path = pe.Path
	}
	r.plan.Errors = append(r.plan.Errors, ScanError{Path: path, Kind: kind, Message: err.Error()})
}

// resolveRoots resolves symlinks in the roots themselves and drops roots nested in others.
func (r *runner) resolveRoots() []string {
	var roots []string
	for _, root := range r.opts.Roots {
		real, err := r.svc.FS.RealPath(root)
		if err != nil {
			r.addErr(root, err)
			continue
		}
		roots = append(roots, real)
	}
	sort.Strings(roots)
	var out []string
	for _, root := range roots {
		if len(out) > 0 && within(root, out[len(out)-1]) {
			continue
		}
		out = append(out, root)
	}
	r.plan.Roots = append(r.plan.Roots, out...)
	return out
}

func (r *runner) existingCaches() []cleanup.CacheSpec {
	if r.opts.Home == "" {
		return nil
	}
	var found []cleanup.CacheSpec
	for _, c := range cleanup.KnownCaches(r.opts.Home) {
		r.skip[c.Path] = struct{}{}
		fi, err := r.svc.FS.Lstat(c.Path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				r.addErr(c.Path, err)
			}
			continue
		}
		if fi.IsDir() {
			found = append(found, c)
		}
	}
	return found
}

func (r *runner) skipDir(path, name string) bool {
	if name == ".git" || name == ".Trash" || name == ".Trashes" {
		return true
	}
	if name == "Library" && r.opts.Home != "" && filepath.Dir(path) == filepath.Clean(r.opts.Home) {
		return true
	}
	_, isCache := r.skip[path]
	return isCache
}

// walk descends dir without following symlinks. Repo roots switch the owner of any
// node_modules found below; a node_modules dir is recorded and never descended.
func (r *runner) walk(dir string, own *owner) {
	entries, err := r.svc.FS.ReadDir(dir)
	if err != nil {
		r.addErr(dir, err)
		return
	}
	for _, e := range entries {
		if e.Name() == ".git" {
			own = r.enterRepo(dir, e, own)
			break
		}
	}
	for _, e := range entries {
		if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		name, path := e.Name(), filepath.Join(dir, e.Name())
		if r.skipDir(path, name) {
			continue
		}
		if name == "node_modules" {
			o := own
			if o == nil {
				o = &owner{path: dir, kind: cleanup.OwnerPlain}
			}
			r.nms = append(r.nms, &nodeModules{path: path, owner: o})
			continue
		}
		r.walk(path, own)
	}
}

func (r *runner) enterRepo(dir string, gitEntry fs.DirEntry, own *owner) *owner {
	if gitEntry.IsDir() {
		m := &mainRepo{path: dir, gitDir: filepath.Join(dir, ".git")}
		r.mains = append(r.mains, m)
		return &owner{path: dir, kind: cleanup.OwnerRepo, main: m}
	}
	if !gitEntry.Type().IsRegular() {
		return own
	}
	link, err := r.svc.Git.ReadLink(dir)
	if err != nil {
		r.addErr(filepath.Join(dir, ".git"), err)
		return own
	}
	if link.GitDirExists && !link.Linked {
		// A submodule: its own repository, not a linked worktree.
		m := &mainRepo{path: dir, gitDir: link.GitDir}
		r.mains = append(r.mains, m)
		return &owner{path: dir, kind: cleanup.OwnerRepo, main: m}
	}
	wt := &worktree{path: dir, link: link}
	r.worktrees = append(r.worktrees, wt)
	return &owner{path: dir, kind: cleanup.OwnerWorktree, wt: wt}
}

func (r *runner) listProcesses() {
	procs, err := r.svc.Procs.List()
	if err != nil {
		r.addErr("", err)
		return
	}
	r.procs, r.procsKnown = procs, true
}

func (r *runner) procFacts(path string) cleanup.ProcFacts {
	return cleanup.ProcFacts{Known: r.procsKnown, Inside: cleanup.ProcessesInside(path, r.procs)}
}

func (r *runner) readMainRepos() {
	for _, m := range r.mains {
		md, err := r.svc.Git.ReadMetadata(m.gitDir)
		if err != nil {
			r.addErr(m.gitDir, err)
			continue
		}
		m.md = md
		regs, err := r.svc.Git.Registrations(m.gitDir)
		if err != nil {
			r.addErr(m.gitDir, err)
		}
		m.regs = regs
	}
}

// canon resolves symlinks when the path exists so paths written by git compare equal.
func (r *runner) canon(p string) string {
	if real, err := r.svc.FS.RealPath(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

func (r *runner) mainOf(commonDir string) string { return MainRepoDir(commonDir) }

// MainRepoDir maps a common git dir to the main repository's directory.
func MainRepoDir(commonDir string) string {
	if commonDir == "" {
		return ""
	}
	if filepath.Base(commonDir) == ".git" {
		return filepath.Dir(commonDir)
	}
	return commonDir
}

// classifyWorktrees reads metadata (and therefore idle time) before running status:
// status must never be what makes a worktree look recently touched.
func (r *runner) classifyWorktrees() {
	for _, wt := range r.worktrees {
		f := cleanup.WorktreeFacts{Path: wt.path, GitDir: wt.link.GitDir, Procs: r.procFacts(wt.path)}
		if wt.link.GitDirExists {
			r.claimed[r.canon(wt.link.GitDir)] = struct{}{}
			md, err := r.svc.Git.ReadMetadata(wt.link.GitDir)
			if err != nil {
				f.Status.Err = "read metadata: " + err.Error()
			} else {
				applyMetadata(&f, md)
				f.MainRepo = r.mainOf(md.CommonDir)
				if r.canon(md.BackLink) != r.canon(wt.link.GitFile) {
					f.Link = cleanup.LinkBackLinkMismatch
					f.RegisteredPath = md.BackLink
				} else {
					wt.status, f.Status = r.status(wt.path, wt.link.GitDir)
				}
			}
		} else {
			f.Link = cleanup.LinkGitDirMissing
			if reg, m, ok := r.findRegistration(wt.link.GitFile); ok {
				r.claimed[r.canon(reg.MetaDir)] = struct{}{}
				f.MainRepo, f.RecoveredGitDir = m.path, reg.MetaDir
				if md, err := r.svc.Git.ReadMetadata(reg.MetaDir); err == nil {
					applyMetadata(&f, md)
					wt.status, f.Status = r.status(wt.path, reg.MetaDir)
				}
			}
		}
		wt.facts = f
		r.add(cleanup.KindWorktree, wt.path, cleanup.ClassifyWorktree(f, r.opts.Policy, r.opts.Now), true)
	}
}

func applyMetadata(f *cleanup.WorktreeFacts, md Metadata) {
	f.Activity = md.Activity
	f.Locked, f.LockReason = md.Locked, md.LockReason
}

func (r *runner) status(workTree, gitDir string) (GitStatus, cleanup.StatusFacts) {
	st, err := r.svc.Git.Status(workTree, gitDir)
	if err != nil {
		return st, cleanup.StatusFacts{Err: err.Error()}
	}
	return st, cleanup.StatusFacts{Known: true, Dirty: st.Dirty, NewestChange: st.NewestChange}
}

// findRegistration finds the one main repo whose metadata registers gitFile, matched by
// gitdir content (never by directory name). Ambiguous matches are not used.
func (r *runner) findRegistration(gitFile string) (Registration, *mainRepo, bool) {
	want := r.canon(gitFile)
	var reg Registration
	var main *mainRepo
	matches := 0
	for _, m := range r.mains {
		for _, g := range m.regs {
			if r.canon(g.GitFile) == want {
				reg, main = g, m
				matches++
			}
		}
	}
	return reg, main, matches == 1
}

func (r *runner) classifyMissingRegistrations() {
	for _, m := range r.mains {
		for _, reg := range m.regs {
			if _, ok := r.claimed[r.canon(reg.MetaDir)]; ok {
				continue
			}
			if _, err := r.svc.FS.Lstat(reg.GitFile); !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			f := cleanup.WorktreeFacts{
				Path:     filepath.Dir(reg.GitFile),
				MainRepo: m.path,
				GitDir:   reg.MetaDir,
				Link:     cleanup.LinkRegisteredPathMissing,
			}
			if md, err := r.svc.Git.ReadMetadata(reg.MetaDir); err == nil {
				applyMetadata(&f, md)
			}
			r.add(cleanup.KindWorktree, f.Path, cleanup.ClassifyWorktree(f, r.opts.Policy, r.opts.Now), false)
		}
	}
}

func (r *runner) classifyNodeModules() {
	repoStatus := map[*mainRepo]GitStatus{}
	for _, nm := range r.nms {
		o := nm.owner
		f := cleanup.NodeModulesFacts{Path: nm.path, Owner: o.path, OwnerKind: o.kind, Procs: r.procFacts(o.path)}
		if fi, err := r.svc.FS.Lstat(nm.path); err == nil {
			f.ModTime = fi.ModTime()
		}
		switch o.kind {
		case cleanup.OwnerWorktree:
			f.OwnerBroken = o.wt.facts.Link != cleanup.LinkOK
			f.OwnerLocked = o.wt.facts.Locked
			f.Activity = o.wt.facts.Activity
			f.NewestChange = o.wt.status.NewestChange
		case cleanup.OwnerRepo:
			f.Activity = o.main.md.Activity
			st, ok := repoStatus[o.main]
			if !ok {
				// Read-only status, only to learn when uncommitted files were last edited.
				st, _ = r.svc.Git.Status(o.main.path, o.main.gitDir)
				repoStatus[o.main] = st
			}
			f.NewestChange = st.NewestChange
		}
		r.add(cleanup.KindNodeModules, nm.path, cleanup.ClassifyNodeModules(f, r.opts.Policy, r.opts.Now), true)
	}
}

func (r *runner) classifyCaches(caches []cleanup.CacheSpec) {
	for _, c := range caches {
		r.add(cleanup.KindCache, c.Path, cleanup.ClassifyCache(c), true)
	}
}

func (r *runner) add(kind cleanup.Kind, path string, d cleanup.Decision, measure bool) {
	r.pending = append(r.pending, &pending{
		measure: measure,
		cand: cleanup.Candidate{
			Kind: kind, Path: path, Verdict: d.Verdict, Reason: d.Reason,
			Evidence: append([]string{}, d.Evidence...),
		},
	})
}

// measure sizes candidates with one shared Sizer. Non-safe candidates go first so that
// inodes shared with them (hardlinks) are never counted as reclaimable; nested
// candidates are excluded from their parent so no byte is counted twice.
func (r *runner) measure() {
	order := make([]*pending, 0, len(r.pending))
	for _, p := range r.pending {
		if p.measure {
			order = append(order, p)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		si, sj := order[i].cand.Verdict == cleanup.Safe, order[j].cand.Verdict == cleanup.Safe
		if si != sj {
			return !si
		}
		return order[i].cand.Path < order[j].cand.Path
	})
	sizer := r.svc.NewSizer()
	for _, p := range order {
		var exclude []string
		for _, other := range order {
			if other != p && within(other.cand.Path, p.cand.Path) && other.cand.Path != p.cand.Path {
				exclude = append(exclude, other.cand.Path)
			}
		}
		u, errs := sizer.Measure(p.cand.Path, exclude)
		for _, err := range errs {
			r.addErr(p.cand.Path, err)
		}
		p.cand.Bytes = u.Bytes
		p.cand.Evidence = append(p.cand.Evidence, cleanup.SizeEvidence(u)...)
	}
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}
