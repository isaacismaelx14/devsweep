package version

import "testing"

func TestDefaultIsDev(t *testing.T) {
	if Version != "dev" {
		t.Errorf("Version = %q, want %q unless injected with -ldflags -X", Version, "dev")
	}
}
