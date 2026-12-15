package updates

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/update"
)

func TestFileCacheRoundTrip(t *testing.T) {
	c := FileCache{Path: filepath.Join(t.TempDir(), "Caches", "devsweep", "update-check.json")}
	if _, ok := c.Load(); ok {
		t.Fatal("empty cache should not load")
	}
	want := update.CacheEntry{CheckedAt: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), Latest: "0.6.0"}
	if err := c.Save(want); err != nil {
		t.Fatal(err)
	}
	got, ok := c.Load()
	if !ok || !got.CheckedAt.Equal(want.CheckedAt) || got.Latest != want.Latest {
		t.Errorf("Load = %+v, %v", got, ok)
	}
}

func TestFileCacheIgnoresGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-check.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := (FileCache{Path: path}).Load(); ok {
		t.Error("a corrupt cache must load as missing")
	}
}

func TestCachePath(t *testing.T) {
	if got := CachePath("/Users/u"); got != "/Users/u/Library/Caches/devsweep/update-check.json" {
		t.Errorf("CachePath = %q", got)
	}
}
