package cleanup

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

var installed = []string{"v20.19.4", "v20.20.1", "v22.13.1", "v22.22.1", "v22.23.1", "v24.14.0", "v24.14.1", "v24.22.1", "v25.8.0"}

var aliases = NvmAliases{
	"default":     ".",
	"lts/*":       "lts/jod",
	"lts/jod":     "v22.23.1",
	"lts/lithium": "v26.13.0",
	"work":        "lts/*",
	"loop":        "loop",
}

func TestIsNvmVersionDir(t *testing.T) {
	for name, want := range map[string]bool{"v20.19.4": true, "v25.8.0": true, "20.19.4": false, "v20.19": false, "v20.19.4-rc": false, "system": false} {
		if got := IsNvmVersionDir(name); got != want {
			t.Errorf("IsNvmVersionDir(%q) = %v", name, got)
		}
	}
}

func TestResolveNvmSpec(t *testing.T) {
	for spec, want := range map[string]string{
		"v20.19.4":     "v20.19.4",
		"20.19.4\n":    "v20.19.4",
		" 24.14 ":      "v24.14.1",
		"24":           "v24.22.1",
		"v22":          "v22.23.1",
		"node":         "v25.8.0",
		"stable":       "v25.8.0",
		"lts/*":        "v22.23.1",
		"lts/jod":      "v22.23.1",
		"work":         "v22.23.1",
		"24.22.2":      "",
		"18":           "",
		"lts/lithium":  "",
		"":             "",
		".":            "",
		"system":       "",
		"loop":         "",
		"lts/hydrogen": "",
		">=20":         "",
	} {
		got, ok := ResolveNvmSpec(spec, installed, aliases)
		if got != want || ok != (want != "") {
			t.Errorf("ResolveNvmSpec(%q) = %q, %v; want %q", spec, got, ok, want)
		}
	}
}

func TestSatisfiesNodeRange(t *testing.T) {
	cases := []struct {
		version, rng string
		want, ok     bool
	}{
		{"v24.22.1", "24.x", true, true},
		{"v22.23.1", "24.x", false, true},
		{"v20.19.4", ">=22", false, true},
		{"v22.13.1", ">=22", true, true},
		{"v20.19.4", ">= 20", true, true},
		{"v20.19.4", "^20.19.0 || >=22.12.0", true, true},
		{"v22.11.0", "^20.19.0 || >=22.12.0", false, true},
		{"v22.13.1", "^20.19.0 || >=22.12.0", true, true},
		{"v20.20.1", "~20.19", false, true},
		{"v20.19.4", "~20.19", true, true},
		{"v24.14.1", ">=18 <25", true, true},
		{"v25.8.0", ">=18 <25", false, true},
		{"v25.8.0", "*", true, true},
		{"v25.8.0", "20 - 22", false, false},
		{"v25.8.0", "latest", false, false},
	}
	for _, c := range cases {
		got, ok := SatisfiesNodeRange(c.version, c.rng)
		if got != c.want || ok != c.ok {
			t.Errorf("SatisfiesNodeRange(%q, %q) = %v, %v; want %v, %v", c.version, c.rng, got, ok, c.want, c.ok)
		}
	}
}

func TestNodeReferenceFiles(t *testing.T) {
	files, dirs := NodeReferenceFiles("/h")
	wantFiles := []string{"/h/.zshrc", "/h/.zprofile", "/h/.bashrc", "/h/.profile", "/h/.claude.json", "/h/Library/Application Support/Claude/claude_desktop_config.json"}
	wantDirs := []string{"/h/Library/LaunchAgents", "/Library/LaunchAgents", "/Library/LaunchDaemons"}
	if !reflect.DeepEqual(files, wantFiles) || !reflect.DeepEqual(dirs, wantDirs) {
		t.Fatalf("files %q dirs %q", files, dirs)
	}
}

func TestMentionsNodeVersion(t *testing.T) {
	for text, want := range map[string]bool{
		"<string>/Users/u/.nvm/versions/node/v20.19.4/bin/node</string>": true,
		`"command": "/Users/u/.nvm/versions/node/v20.19.4"`:              true,
		"export PATH=$NVM_DIR/versions/node/v20.19.4/bin:$PATH":          true,
		"/Users/u/.nvm/versions/node/v20.19.40/bin/node":                 false,
		"/Users/u/.nvm/versions/node/v20.19.4.1/bin/node":                false,
		"node v20.19.4 is fine":                                          false,
	} {
		if got := MentionsNodeVersion(text, "v20.19.4"); got != want {
			t.Errorf("MentionsNodeVersion(%q) = %v", text, got)
		}
	}
}

func TestClassifyNvmNode(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	base := NvmNodeFacts{
		Path: "/h/.nvm/versions/node/v22.13.1", Version: "v22.13.1",
		Procs:   ProcFacts{Known: true},
		Globals: []string{"eas-cli", "pnpm"}, EnginesSatisfied: 3, EnginesTotal: 5,
		ATime: now.Add(-40 * Day), Notes: []string{"default alias \".\" does not resolve to an installed version"},
	}
	safe := ClassifyNvmNode(base, now)
	if safe.Verdict != Safe {
		t.Fatalf("unused version = %+v", safe)
	}
	for _, e := range []string{"global packages that disappear with it: eas-cli, pnpm", "satisfies engines.node of 3 of 5", "weak signal", "default alias \".\""} {
		hasEvidence(t, safe.Evidence, e)
	}

	cases := []struct {
		name   string
		mutate func(*NvmNodeFacts)
		v      Verdict
		ev     string
	}{
		{"active", func(f *NvmNodeFacts) { f.Active = true }, Keep, "node on PATH"},
		{"default", func(f *NvmNodeFacts) { f.Default = "lts/*" }, Keep, "default alias (lts/*)"},
		{"pinned", func(f *NvmNodeFacts) { f.Pins = []string{"/r/a/.nvmrc", "/r/b/.node-version"} }, Keep, "pinned by 2 files: /r/a/.nvmrc, /r/b/.node-version"},
		{"running", func(f *NvmNodeFacts) {
			f.Procs.Inside = []Process{{PID: 7, Command: "node", Exe: "/h/.nvm/versions/node/v22.13.1/bin/node"}}
		}, Keep, "pid 7 (node)"},
		{"referenced", func(f *NvmNodeFacts) { f.Mentions = []string{"/h/Library/LaunchAgents/w.plist"} }, Keep, "referenced by /h/Library/LaunchAgents/w.plist"},
		{"pnpm runner", func(f *NvmNodeFacts) { f.PnpmStores = []string{"/h/Library/pnpm/store/v3"} }, Keep, "pnpm runner devsweep uses for /h/Library/pnpm/store/v3"},
		{"processes unknown", func(f *NvmNodeFacts) { f.Procs.Known = false }, NeedsReview, "lsof"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := base
			c.mutate(&f)
			d := ClassifyNvmNode(f, now)
			if d.Verdict != c.v {
				t.Fatalf("verdict = %s: %+v", d.Verdict, d)
			}
			hasEvidence(t, append([]string{d.Reason}, d.Evidence...), c.ev)
		})
	}

	all := base
	all.Active, all.Default, all.Pins = true, "24", []string{"/r/.nvmrc"}
	if d := ClassifyNvmNode(all, now); d.Verdict != Keep || !strings.Contains(d.Reason, "active") || !strings.Contains(d.Reason, "default alias") || !strings.Contains(d.Reason, "pinned") {
		t.Fatalf("every keep reason must be listed: %q", d.Reason)
	}
}

func TestProcessesExecutingInside(t *testing.T) {
	procs := []Process{
		{PID: 1, Exe: "/h/.nvm/versions/node/v20.19.4/bin/node", Cwd: "/x"},
		{PID: 2, Exe: "/h/.nvm/versions/node/v20.19.40/bin/node"},
		{PID: 3, Exe: "/opt/homebrew/bin/node", Cwd: "/h/.nvm/versions/node/v20.19.4"},
	}
	got := ProcessesExecutingInside("/h/.nvm/versions/node/v20.19.4", procs)
	if len(got) != 1 || got[0].PID != 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestGuardNvmNode(t *testing.T) {
	env := GuardEnv{Roots: []string{"/r"}, Home: "/h", NvmDir: "/h/.nvm"}
	ok := Target{Kind: KindNvmNode, Path: "/h/.nvm/versions/node/v20.19.4", Exists: true, IsDir: true}
	if err := CheckRemovable(ok, env); err != nil {
		t.Fatalf("version dir must pass: %v", err)
	}
	for name, mutate := range map[string]func(*Target, *GuardEnv){
		"not a version name":  func(t *Target, _ *GuardEnv) { t.Path = "/h/.nvm/versions/node/system" },
		"nested":              func(t *Target, _ *GuardEnv) { t.Path = "/h/.nvm/versions/node/v20.19.4/v1.2.3" },
		"other nvm dir":       func(t *Target, _ *GuardEnv) { t.Path = "/other/versions/node/v20.19.4" },
		"nvm dir unknown":     func(_ *Target, e *GuardEnv) { e.NvmDir = "" },
		"symlink":             func(t *Target, _ *GuardEnv) { t.IsSymlink = true },
		"versions dir itself": func(t *Target, _ *GuardEnv) { t.Path = "/h/.nvm/versions/node" },
	} {
		tg, e := ok, env
		mutate(&tg, &e)
		if err := CheckRemovable(tg, e); err == nil {
			t.Errorf("%s: guard must refuse %+v", name, tg)
		}
	}
}

func TestClassifyNvmNodeSummarizesManyProcesses(t *testing.T) {
	f := NvmNodeFacts{Path: "/n/v25.8.0", Version: "v25.8.0", Procs: ProcFacts{Known: true}}
	for i := range 8 {
		f.Procs.Inside = append(f.Procs.Inside, Process{PID: 100 + i, Command: "node", Exe: "/n/v25.8.0/bin/node"})
	}
	d := ClassifyNvmNode(f, time.Now())
	lines := 0
	for _, e := range d.Evidence {
		if strings.HasPrefix(e, "running:") {
			lines++
		}
	}
	if lines != 5 || !strings.Contains(d.Reason, "8 running processes") {
		t.Fatalf("running lines = %d, reason %q", lines, d.Reason)
	}
	hasEvidence(t, d.Evidence, "running: 4 more processes")
}
