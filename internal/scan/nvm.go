package scan

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/isaacismaelx14/devsweep/internal/cleanup"
)

func (r *runner) nvmVersionsDir() string {
	return filepath.Join(filepath.Clean(r.opts.NvmDir), "versions", "node")
}

func (r *runner) nvmVersionPath(version string) string {
	return filepath.Join(r.nvmVersionsDir(), version)
}

// listNvmVersions lists installed version dirs (real dirs named vX.Y.Z) and keeps the
// nvm dir out of the discovery walk.
func (r *runner) listNvmVersions() []string {
	if r.opts.NvmDir == "" {
		return nil
	}
	r.skip[filepath.Clean(r.opts.NvmDir)] = struct{}{}
	entries, err := r.svc.FS.ReadDir(r.nvmVersionsDir())
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.addErr(r.nvmVersionsDir(), err)
		}
		return nil
	}
	var versions []string
	for _, e := range entries {
		if e.IsDir() && e.Type()&fs.ModeSymlink == 0 && cleanup.IsNvmVersionDir(e.Name()) {
			versions = append(versions, e.Name())
		}
	}
	return versions
}

// readNvmAliases reads $NVM_DIR/alias/<name> and $NVM_DIR/alias/lts/<name>.
func (r *runner) readNvmAliases() cleanup.NvmAliases {
	aliases := cleanup.NvmAliases{}
	read := func(dir, prefix string) {
		entries, err := r.svc.FS.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.Type().IsRegular() {
				continue
			}
			if b, err := r.svc.FS.ReadFile(filepath.Join(dir, e.Name())); err == nil {
				aliases[prefix+e.Name()] = strings.TrimSpace(string(b))
			}
		}
	}
	read(filepath.Join(r.opts.NvmDir, "alias"), "")
	read(filepath.Join(r.opts.NvmDir, "alias", "lts"), "lts/")
	return aliases
}

// referenceTexts reads the files that may mention Node install paths. Missing files are
// skipped; unreadable ones are reported.
func (r *runner) referenceTexts() map[string]string {
	files, dirs := r.opts.NodeRefFiles, r.opts.NodeRefDirs
	if files == nil && dirs == nil {
		files, dirs = cleanup.NodeReferenceFiles(r.opts.Home)
	}
	for _, d := range dirs {
		entries, err := r.svc.FS.ReadDir(d)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				r.addErr(d, err)
			}
			continue
		}
		for _, e := range entries {
			if e.Type().IsRegular() {
				files = append(files, filepath.Join(d, e.Name()))
			}
		}
	}
	texts := map[string]string{}
	for _, f := range files {
		b, err := r.svc.FS.ReadFile(f)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				r.addErr(f, err)
			}
			continue
		}
		texts[f] = string(b)
	}
	return texts
}

// classifyNvmNodes emits one candidate per installed version. It runs after pnpm stores
// are classified, so the runners devsweep would use are known.
func (r *runner) classifyNvmNodes() {
	if len(r.nvms) == 0 {
		return
	}
	aliases := r.readNvmAliases()
	var notes []string
	defaultTarget := ""
	if spec, ok := aliases["default"]; ok {
		if v, ok := cleanup.ResolveNvmSpec(spec, r.nvms, aliases); ok {
			defaultTarget = v
		} else {
			notes = append(notes, fmt.Sprintf("default alias %q does not resolve to an installed version", spec))
		}
	}

	pinsOf := map[string][]string{}
	var unresolved []string
	for _, p := range r.nodePins {
		spec := strings.TrimSpace(p.spec)
		if spec == "" {
			notes = append(notes, "empty pin file: "+p.file)
			continue
		}
		if v, ok := cleanup.ResolveNvmSpec(spec, r.nvms, aliases); ok {
			pinsOf[v] = append(pinsOf[v], p.file)
		} else {
			unresolved = append(unresolved, fmt.Sprintf("%s (%s)", p.file, spec))
		}
	}
	if len(unresolved) > 0 {
		sort.Strings(unresolved)
		notes = append(notes, "pin files that resolve to no installed version: "+strings.Join(unresolved, ", "))
	}

	active := ""
	if r.svc.Node != nil {
		var err error
		if active, err = r.svc.Node.ActiveNode(); err != nil {
			r.addErr("node", err)
		}
	}
	texts := r.referenceTexts()
	mentionFiles := make([]string, 0, len(texts))
	for f := range texts {
		mentionFiles = append(mentionFiles, f)
	}
	sort.Strings(mentionFiles)

	for _, v := range r.nvms {
		path := r.nvmVersionPath(v)
		f := cleanup.NvmNodeFacts{
			Path: path, Version: v,
			Active: active != "" && within(active, path),
			Pins:   pinsOf[v],
			Procs:  cleanup.ProcFacts{Known: r.procsKnown, Inside: cleanup.ProcessesExecutingInside(path, r.procs)},
			Notes:  notes,
		}
		if v == defaultTarget {
			f.Default = aliases["default"]
		}
		for _, file := range mentionFiles {
			if cleanup.MentionsNodeVersion(texts[file], v) {
				f.Mentions = append(f.Mentions, file)
			}
		}
		for _, p := range r.pending {
			if p.cand.Kind == cleanup.KindPnpmStore && p.cand.Runner != nil && within(p.cand.Runner.Exec, path) {
				f.PnpmStores = append(f.PnpmStores, p.cand.Path)
			}
		}
		f.Globals = r.nodeGlobals(path)
		for _, rng := range r.engines {
			if ok, parsed := cleanup.SatisfiesNodeRange(v, rng); parsed {
				f.EnginesTotal++
				if ok {
					f.EnginesSatisfied++
				}
			}
		}
		f.ATime, _ = r.svc.FS.AccessTime(filepath.Join(path, "bin", "node"))
		r.add(cleanup.KindNvmNode, path, cleanup.ClassifyNvmNode(f, r.opts.Now), true)
	}
}

// nodeGlobals lists globally installed packages besides npm and corepack.
func (r *runner) nodeGlobals(version string) []string {
	dir := filepath.Join(version, "lib", "node_modules")
	entries, err := r.svc.FS.ReadDir(dir)
	if err != nil {
		return nil
	}
	var globals []string
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == "npm" || name == "corepack" || strings.HasPrefix(name, "."):
		case strings.HasPrefix(name, "@"):
			scoped, _ := r.svc.FS.ReadDir(filepath.Join(dir, name))
			for _, s := range scoped {
				globals = append(globals, name+"/"+s.Name())
			}
		default:
			globals = append(globals, name)
		}
	}
	sort.Strings(globals)
	return globals
}
