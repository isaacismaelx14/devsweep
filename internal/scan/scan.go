// Package scan is the use case: walk the roots, gather facts through ports,
// classify every candidate with the domain rules and return a Plan. It never
// modifies anything on disk.
package scan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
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
	// Jobs bounds concurrent I/O work (git status, sizing). 0 means automatic.
	Jobs int
	// NvmDir is $NVM_DIR. Empty disables nvm_node candidates.
	NvmDir string
	// NodeRefFiles and NodeRefDirs are searched for mentions of Node install paths;
	// nil means cleanup.NodeReferenceFiles(Home).
	NodeRefFiles, NodeRefDirs []string
}

// PhaseTiming is the wall time spent in one phase of a scan (diagnostics only).
type PhaseTiming struct {
	Name     string
	Duration time.Duration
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
	// Timings is diagnostic and not part of the JSON contract.
	Timings []PhaseTiming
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
	// Pnpm discovers pnpm runners; nil means none are known.
	Pnpm PnpmRunners
	// Node finds the node on PATH; nil means unknown.
	Node NodeLocator
}

func newRunner(s Service, o Options) *runner {
	r := &runner{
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
	r.pool = newPool(r.jobs())
	return r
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
	case cleanup.KindPnpmStore:
		// Pins come from every repo under the roots, so the roots are walked again.
		for _, root := range r.resolveRoots() {
			r.absorb(r.walkDir(root, nil))
		}
		r.classifyPnpmStores(<-r.discoverPnpm())
	case cleanup.KindNvmNode:
		r.nvms = r.listNvmVersions()
		for _, root := range r.resolveRoots() {
			r.absorb(r.walkDir(root, nil))
		}
		r.listProcesses()
		r.classifyPnpmStores(<-r.discoverPnpm())
		r.classifyNvmNodes()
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

func (r *runner) phase(name string, fn func()) {
	start := time.Now()
	fn()
	r.plan.Timings = append(r.plan.Timings, PhaseTiming{Name: name, Duration: time.Since(start)})
}

// Run performs a read-only scan.
func (s Service) Run(o Options) Plan {
	r := newRunner(s, o)
	discovered := r.discoverPnpm()
	var caches []cleanup.CacheSpec
	r.phase("walk", func() {
		caches = r.existingCaches()
		r.nvms = r.listNvmVersions()
		for _, root := range r.resolveRoots() {
			r.absorb(r.walkDir(root, nil))
		}
	})
	// Collecting sizes does not depend on verdicts, so it overlaps lsof and git; only the
	// attribution order does, and that is applied afterwards.
	reqs, keys := r.sizeRequests(caches)
	collected := make(chan SizeCollection, 1)
	go func() { collected <- r.svc.NewSizer().Collect(reqs, r.jobs()) }()
	r.phase("lsof", r.listProcesses)
	r.phase("git", func() {
		r.readMainRepos()
		r.classifyWorktrees()
		r.classifyMissingRegistrations()
		r.classifyNodeModules()
		r.classifyCaches(caches)
	})
	r.phase("pnpm", func() { r.classifyPnpmStores(<-discovered) })
	r.phase("nvm", r.classifyNvmNodes)
	r.phase("sizing", func() { r.attribute(<-collected, keys) })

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
	pins      []int
	nodePins  []nodePin
	engines   []string
	nvms      []string
	pending   []*pending

	procs      []cleanup.Process
	procsKnown bool

	pool *pool
}

// pool bounds concurrency for the walk and git phases.
type pool struct{ sem chan struct{} }

func newPool(jobs int) *pool { return &pool{sem: make(chan struct{}, max(jobs-1, 0))} }

// goOrInline runs fn on a goroutine tracked by wg when a slot is free, otherwise inline.
// Running inline when saturated bounds concurrency without any risk of deadlock.
func (p *pool) goOrInline(wg *sync.WaitGroup, fn func()) {
	select {
	case p.sem <- struct{}{}:
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-p.sem }()
			fn()
		}()
	default:
		fn()
	}
}

func (r *runner) addErr(path string, err error) {
	r.plan.Errors = append(r.plan.Errors, scanErr(path, err))
}

func scanErr(path string, err error) ScanError {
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
	return ScanError{Path: path, Kind: kind, Message: err.Error()}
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

// found is what a subtree walk discovered, in sequential walk order.
type found struct {
	mains     []*mainRepo
	worktrees []*worktree
	nms       []*nodeModules
	pins      []int
	nodePins  []nodePin
	engines   []string
	errs      []ScanError
}

// nodePin is a .nvmrc or .node-version file and the spec it contains.
type nodePin struct{ file, spec string }

func (f *found) merge(o *found) {
	f.pins = append(f.pins, o.pins...)
	f.nodePins = append(f.nodePins, o.nodePins...)
	f.engines = append(f.engines, o.engines...)
	f.mains = append(f.mains, o.mains...)
	f.worktrees = append(f.worktrees, o.worktrees...)
	f.nms = append(f.nms, o.nms...)
	f.errs = append(f.errs, o.errs...)
}

func (r *runner) absorb(f *found) {
	r.pins = append(r.pins, f.pins...)
	r.nodePins = append(r.nodePins, f.nodePins...)
	r.engines = append(r.engines, f.engines...)
	r.mains = append(r.mains, f.mains...)
	r.worktrees = append(r.worktrees, f.worktrees...)
	r.nms = append(r.nms, f.nms...)
	r.plan.Errors = append(r.plan.Errors, f.errs...)
}

// walkDir descends dir without following symlinks. Repo roots switch the owner of any
// node_modules found below; a node_modules dir is recorded and never descended.
// Subdirectories are walked concurrently, but results are merged in directory-entry
// order, so the outcome is identical to a sequential walk.
func (r *runner) walkDir(dir string, own *owner) *found {
	res := &found{}
	entries, err := r.svc.FS.ReadDir(dir)
	if err != nil {
		res.errs = append(res.errs, scanErr(dir, err))
		return res
	}
	for _, e := range entries {
		if (e.Name() == ".nvmrc" || e.Name() == ".node-version") && e.Type().IsRegular() {
			file := filepath.Join(dir, e.Name())
			if b, err := r.svc.FS.ReadFile(file); err == nil {
				res.nodePins = append(res.nodePins, nodePin{file: file, spec: string(b)})
			} else {
				res.errs = append(res.errs, scanErr(file, err))
			}
		}
	}
	for _, e := range entries {
		if e.Name() == ".git" {
			own = r.detectRepo(dir, e, own, res)
			break
		}
	}
	var slots []*found
	var wg sync.WaitGroup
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
			slots = append(slots, &found{nms: []*nodeModules{{path: path, owner: o}}})
			continue
		}
		slot, o := &found{}, own
		slots = append(slots, slot)
		r.pool.goOrInline(&wg, func() { *slot = *r.walkDir(path, o) })
	}
	wg.Wait()
	for _, slot := range slots {
		res.merge(slot)
	}
	return res
}

// detectRepo records the repo rooted at dir (if any) into res and returns the owner for
// everything below dir. It has no other side effects, so walks can run concurrently.
func (r *runner) detectRepo(dir string, gitEntry fs.DirEntry, own *owner, res *found) *owner {
	if gitEntry.IsDir() || gitEntry.Type().IsRegular() {
		pm, engines := r.readPackageJSON(dir)
		if major, ok := cleanup.PnpmMajor(pm); ok {
			res.pins = append(res.pins, major)
		}
		if engines != "" {
			res.engines = append(res.engines, engines)
		}
	}
	if gitEntry.IsDir() {
		m := &mainRepo{path: dir, gitDir: filepath.Join(dir, ".git")}
		res.mains = append(res.mains, m)
		return &owner{path: dir, kind: cleanup.OwnerRepo, main: m}
	}
	if !gitEntry.Type().IsRegular() {
		return own
	}
	link, err := r.svc.Git.ReadLink(dir)
	if err != nil {
		res.errs = append(res.errs, scanErr(filepath.Join(dir, ".git"), err))
		return own
	}
	if link.GitDirExists && !link.Linked {
		// A submodule: its own repository, not a linked worktree.
		m := &mainRepo{path: dir, gitDir: link.GitDir}
		res.mains = append(res.mains, m)
		return &owner{path: dir, kind: cleanup.OwnerRepo, main: m}
	}
	wt := &worktree{path: dir, link: link}
	res.worktrees = append(res.worktrees, wt)
	return &owner{path: dir, kind: cleanup.OwnerWorktree, wt: wt}
}

// enterRepo is detectRepo for single-path classification: it records into the runner.
func (r *runner) enterRepo(dir string, gitEntry fs.DirEntry, own *owner) *owner {
	res := &found{}
	own = r.detectRepo(dir, gitEntry, own, res)
	r.absorb(res)
	return own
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
	errs := make([][]ScanError, len(r.mains))
	var wg sync.WaitGroup
	for i, m := range r.mains {
		r.pool.goOrInline(&wg, func() {
			md, err := r.svc.Git.ReadMetadata(m.gitDir)
			if err != nil {
				errs[i] = append(errs[i], scanErr(m.gitDir, err))
				return
			}
			m.md = md
			regs, err := r.svc.Git.Registrations(m.gitDir)
			if err != nil {
				errs[i] = append(errs[i], scanErr(m.gitDir, err))
			}
			m.regs = regs
		})
	}
	wg.Wait()
	for _, e := range errs {
		r.plan.Errors = append(r.plan.Errors, e...)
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

// classifyWorktrees gathers facts for every worktree concurrently, then records claims
// and candidates sequentially in walk order.
func (r *runner) classifyWorktrees() {
	claims := make([][]string, len(r.worktrees))
	var wg sync.WaitGroup
	for i, wt := range r.worktrees {
		r.pool.goOrInline(&wg, func() { claims[i] = r.worktreeFacts(wt) })
	}
	wg.Wait()
	for i, wt := range r.worktrees {
		for _, c := range claims[i] {
			r.claimed[c] = struct{}{}
		}
		r.add(cleanup.KindWorktree, wt.path, cleanup.ClassifyWorktree(wt.facts, r.opts.Policy, r.opts.Now), true)
	}
}

// worktreeFacts reads metadata (and therefore idle time) before running status: status
// must never be what makes a worktree look recently touched. It only writes to wt and
// returns the canonical metadata dirs it claims.
func (r *runner) worktreeFacts(wt *worktree) (claims []string) {
	f := cleanup.WorktreeFacts{Path: wt.path, GitDir: wt.link.GitDir, Procs: r.procFacts(wt.path)}
	if wt.link.GitDirExists {
		claims = append(claims, r.canon(wt.link.GitDir))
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
			claims = append(claims, r.canon(reg.MetaDir))
			f.MainRepo, f.RecoveredGitDir = m.path, reg.MetaDir
			if md, err := r.svc.Git.ReadMetadata(reg.MetaDir); err == nil {
				applyMetadata(&f, md)
				wt.status, f.Status = r.status(wt.path, reg.MetaDir)
			}
		}
	}
	wt.facts = f
	return claims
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
	// Read-only status of owning repos, only to learn when uncommitted files were last
	// edited. Each repo once, concurrently.
	var repos []*mainRepo
	idx := map[*mainRepo]int{}
	for _, nm := range r.nms {
		if m := nm.owner.main; nm.owner.kind == cleanup.OwnerRepo {
			if _, ok := idx[m]; !ok {
				idx[m] = len(repos)
				repos = append(repos, m)
			}
		}
	}
	statuses := make([]GitStatus, len(repos))
	var wg sync.WaitGroup
	for i, m := range repos {
		r.pool.goOrInline(&wg, func() { statuses[i], _ = r.svc.Git.Status(m.path, m.gitDir) })
	}
	wg.Wait()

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
			f.NewestChange = statuses[idx[o.main]].NewestChange
		}
		r.add(cleanup.KindNodeModules, nm.path, cleanup.ClassifyNodeModules(f, r.opts.Policy, r.opts.Now), true)
	}
}

func (r *runner) classifyCaches(caches []cleanup.CacheSpec) {
	for _, c := range caches {
		r.add(cleanup.KindCache, c.Path, cleanup.ClassifyCache(c), true)
	}
}

// readPackageJSON reads a checkout's packageManager and engines.node fields.
func (r *runner) readPackageJSON(dir string) (packageManager, engines string) {
	b, err := r.svc.FS.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return "", ""
	}
	var pkg struct {
		PackageManager string `json:"packageManager"`
		Engines        struct {
			Node string `json:"node"`
		} `json:"engines"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return "", ""
	}
	return pkg.PackageManager, pkg.Engines.Node
}

type discovery struct {
	runners []cleanup.PnpmRunner
	errs    []error
}

// discoverPnpm runs runner discovery in the background; it spawns processes and is
// independent of the walk.
func (r *runner) discoverPnpm() <-chan discovery {
	ch := make(chan discovery, 1)
	if r.svc.Pnpm == nil || r.opts.Home == "" {
		ch <- discovery{}
		return ch
	}
	go func() {
		runners, errs := r.svc.Pnpm.Discover(r.opts.Home)
		ch <- discovery{runners, errs}
	}()
	return ch
}

// pnpmStoreRoot is the parent of the active pnpm's store, else the default location.
func (r *runner) pnpmStoreRoot(runners []cleanup.PnpmRunner) string {
	for _, rn := range runners {
		if rn.Active && rn.StorePath != "" {
			return filepath.Dir(rn.StorePath)
		}
	}
	return filepath.Join(r.opts.Home, "Library", "pnpm", "store")
}

// classifyPnpmStores emits one candidate per store version dir. Stores are never
// measured: what a prune frees cannot be known from disk usage.
func (r *runner) classifyPnpmStores(d discovery) {
	for _, err := range d.errs {
		r.addErr("pnpm", err)
	}
	if r.opts.Home == "" {
		return
	}
	root := r.pnpmStoreRoot(d.runners)
	entries, err := r.svc.FS.ReadDir(root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.addErr(root, err)
		}
		return
	}
	pins := cleanup.StorePins(d.runners, r.pins)
	for _, e := range entries {
		if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 || !cleanup.IsStoreVersionDir(e.Name()) {
			continue
		}
		path := filepath.Join(root, e.Name())
		f := cleanup.PnpmStoreFacts{Path: path, Runners: d.runners, LastWrite: r.lastWrite(path), PinnedBy: pins[path]}
		dec, runner := cleanup.ClassifyPnpmStore(f, r.opts.Now)
		r.add(cleanup.KindPnpmStore, path, dec, false)
		r.pending[len(r.pending)-1].cand.Runner = runner
	}
}

// lastWrite is the newest mtime of entries up to two levels inside dir. The dir's own
// mtime is ignored (it changes only when top-level entries are added); a new file in
// files/xx updates files/xx, which is two levels in.
func (r *runner) lastWrite(dir string) time.Time {
	var newest time.Time
	note := func(e fs.DirEntry) {
		if fi, err := e.Info(); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	top, err := r.svc.FS.ReadDir(dir)
	if err != nil {
		return time.Time{}
	}
	for _, e := range top {
		note(e)
		if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		inner, err := r.svc.FS.ReadDir(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		for _, c := range inner {
			note(c)
		}
	}
	return newest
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

// sizeRequests lists every tree to measure, known right after the walk: discovered
// worktrees, node_modules and measurable caches. Nested candidates are excluded from
// their parent so no byte is counted twice.
func (r *runner) sizeRequests(caches []cleanup.CacheSpec) ([]SizeRequest, []string) {
	var keys []string
	for _, wt := range r.worktrees {
		keys = append(keys, sizeKey(cleanup.KindWorktree, wt.path))
	}
	for _, nm := range r.nms {
		keys = append(keys, sizeKey(cleanup.KindNodeModules, nm.path))
	}
	for _, c := range caches {
		keys = append(keys, sizeKey(cleanup.KindCache, c.Path))
	}
	for _, v := range r.nvms {
		keys = append(keys, sizeKey(cleanup.KindNvmNode, r.nvmVersionPath(v)))
	}
	reqs := make([]SizeRequest, len(keys))
	for i, k := range keys {
		reqs[i].Path = keyPath(k)
		for j, other := range keys {
			if op := keyPath(other); j != i && op != reqs[i].Path && within(op, reqs[i].Path) {
				reqs[i].Exclude = append(reqs[i].Exclude, op)
			}
		}
	}
	return reqs, keys
}

func sizeKey(kind cleanup.Kind, path string) string { return string(kind) + "\x00" + path }

func keyPath(key string) string {
	_, path, _ := strings.Cut(key, "\x00")
	return path
}

// attribute applies sizes. Non-safe candidates come first in the priority so that
// inodes shared with them (hardlinks) are never counted as reclaimable.
func (r *runner) attribute(coll SizeCollection, keys []string) {
	byKey := make(map[string]*pending, len(r.pending))
	for _, p := range r.pending {
		if p.measure {
			byKey[sizeKey(p.cand.Kind, p.cand.Path)] = p
		}
	}
	type entry struct {
		idx int
		p   *pending
	}
	var order []entry
	for i, k := range keys {
		if p, ok := byKey[k]; ok {
			order = append(order, entry{i, p})
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		si, sj := order[i].p.cand.Verdict == cleanup.Safe, order[j].p.cand.Verdict == cleanup.Safe
		if si != sj {
			return !si
		}
		return order[i].p.cand.Path < order[j].p.cand.Path
	})
	priority := make([]int, len(order))
	for i, e := range order {
		priority[i] = e.idx
	}
	results := coll.Attribute(priority)
	for _, e := range order {
		res := results[e.idx]
		for _, err := range res.Errs {
			r.addErr(e.p.cand.Path, err)
		}
		e.p.cand.Bytes = res.Usage.Bytes
		e.p.cand.Evidence = append(e.p.cand.Evidence, cleanup.SizeEvidence(res.Usage)...)
	}
}

// jobs is the concurrency bound for I/O-heavy phases.
func (r *runner) jobs() int {
	if r.opts.Jobs > 0 {
		return r.opts.Jobs
	}
	return DefaultJobs()
}

// DefaultJobs is used when Options.Jobs is 0. The work is syscall-bound, so it
// oversubscribes the CPUs.
func DefaultJobs() int { return runtime.GOMAXPROCS(0) * 2 }

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}
