package update

import "testing"

func TestDetectInstall(t *testing.T) {
	tests := []struct {
		name     string
		exe      string
		resolved string
		want     InstallKind
	}{
		{"standalone in local bin", "/Users/u/.local/bin/devsweep", "/Users/u/.local/bin/devsweep", Standalone},
		{"go install", "/Users/u/go/bin/devsweep", "/Users/u/go/bin/devsweep", Standalone},
		{"inside the app bundle", "/Applications/Devsweep.app/Contents/Helpers/devsweep", "/Applications/Devsweep.app/Contents/Helpers/devsweep", AppBundle},
		{"app bundle in a user folder", "/Users/u/Apps/Devsweep.app/Contents/Helpers/devsweep", "/Users/u/Apps/Devsweep.app/Contents/Helpers/devsweep", AppBundle},
		{"homebrew formula via symlink", "/opt/homebrew/bin/devsweep", "/opt/homebrew/Cellar/devsweep/0.6.0/bin/devsweep", HomebrewFormula},
		{"homebrew formula intel", "/usr/local/bin/devsweep", "/usr/local/Cellar/devsweep/0.6.0/bin/devsweep", HomebrewFormula},
		{"homebrew formula invoked by cellar path", "/opt/homebrew/Cellar/devsweep/0.6.0/bin/devsweep", "/opt/homebrew/Cellar/devsweep/0.6.0/bin/devsweep", HomebrewFormula},
		{"cask binary link into the app", "/opt/homebrew/bin/devsweep", "/Applications/Devsweep.app/Contents/Helpers/devsweep", HomebrewCask},
		{"symlink from home into the app is a cask-style link", "/Users/u/.local/bin/devsweep", "/Applications/Devsweep.app/Contents/Helpers/devsweep", LinkedToApp},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DetectInstall(tt.exe, tt.resolved); got != tt.want {
				t.Errorf("DetectInstall(%q, %q) = %v, want %v", tt.exe, tt.resolved, got, tt.want)
			}
		})
	}
}

func TestInstallKindHint(t *testing.T) {
	tests := []struct {
		kind InstallKind
		want string
	}{
		{Standalone, "devsweep update"},
		{HomebrewFormula, "brew upgrade devsweep"},
		{HomebrewCask, "brew upgrade --cask devsweep-app"},
		{LinkedToApp, ""},
		{AppBundle, ""},
	}
	for _, tt := range tests {
		if got := tt.kind.Command(); got != tt.want {
			t.Errorf("%v.Command() = %q, want %q", tt.kind, got, tt.want)
		}
	}
}
