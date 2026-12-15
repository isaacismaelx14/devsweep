package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type fakeSource struct {
	release   Release
	latestErr error
	files     map[string][]byte
	latestN   int
	downloads []string
	// block makes Latest wait for the context, to prove the timeout applies.
	block bool
}

func (f *fakeSource) Latest(ctx context.Context) (Release, error) {
	f.latestN++
	if f.block {
		<-ctx.Done()
		return Release{}, ctx.Err()
	}
	return f.release, f.latestErr
}

func (f *fakeSource) Download(_ context.Context, url string, _ int64) ([]byte, error) {
	f.downloads = append(f.downloads, url)
	b, ok := f.files[url]
	if !ok {
		return nil, fmt.Errorf("404 %s", url)
	}
	return b, nil
}

type fakeReplacer struct {
	path string
	data []byte
	err  error
}

func (f *fakeReplacer) Replace(path string, data []byte) error {
	if f.err != nil {
		return f.err
	}
	f.path, f.data = path, data
	return nil
}

type memCache struct {
	entry CacheEntry
	ok    bool
	saved int
}

func (m *memCache) Load() (CacheEntry, bool) { return m.entry, m.ok }
func (m *memCache) Save(e CacheEntry) error  { m.entry, m.ok = e, true; m.saved++; return nil }

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// releaseFixture builds a release 0.6.0 with a real tarball and matching checksums.
func releaseFixture(t *testing.T, binary string) (*fakeSource, []byte) {
	t.Helper()
	tgz := tarball(t, entry{name: "devsweep", body: binary})
	name := AssetName("0.6.0", "arm64")
	checks := []byte(sum(tgz) + "  " + name + "\n" + digestB + "  " + AssetName("0.6.0", "amd64") + "\n")
	src := &fakeSource{
		release: Release{Tag: "v0.6.0", Version: "0.6.0", Assets: map[string]string{
			name:          "https://dl/" + name,
			ChecksumsName: "https://dl/" + ChecksumsName,
		}},
		files: map[string][]byte{"https://dl/" + name: tgz, "https://dl/" + ChecksumsName: checks},
	}
	return src, tgz
}

func newService(src Source, rep Replacer, cache Cache) Service {
	return Service{
		Current: "0.5.0", Exe: "/Users/u/.local/bin/devsweep", Resolved: "/Users/u/.local/bin/devsweep",
		Arch: "arm64", Source: src, Replacer: rep, Cache: cache, Now: func() time.Time { return now },
	}
}

func TestCheck(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	st, err := newService(src, &fakeReplacer{}, &memCache{}).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Available || st.Latest != "0.6.0" || st.Current != "0.5.0" {
		t.Errorf("status = %+v", st)
	}

	s := newService(src, &fakeReplacer{}, &memCache{})
	s.Current = "0.6.0"
	st, _ = s.Check(context.Background())
	if st.Available {
		t.Errorf("same version should not be available: %+v", st)
	}
	s.Current = "0.7.0"
	st, _ = s.Check(context.Background())
	if st.Available {
		t.Errorf("newer local build should not be available: %+v", st)
	}
}

func TestCheckForDevBuildReportsLatest(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	s := newService(src, &fakeReplacer{}, &memCache{})
	s.Current = "dev"
	st, err := s.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Latest != "0.6.0" || st.Available {
		t.Errorf("dev build: %+v (latest must be reported, never offered as an update)", st)
	}
}

func TestCheckIgnoresReleasesWithoutAssets(t *testing.T) {
	tests := []struct {
		name   string
		remove string
	}{
		{"no platform tarball", AssetName("0.6.0", "arm64")},
		{"no checksums", ChecksumsName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, _ := releaseFixture(t, "NEW")
			delete(src.release.Assets, tt.remove)
			st, err := newService(src, &fakeReplacer{}, &memCache{}).Check(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if st.Available || !st.Pending || st.Latest != "0.6.0" {
				t.Errorf("status = %+v, want a pending release that is not offered", st)
			}
		})
	}
}

func TestCheckNoRelease(t *testing.T) {
	src := &fakeSource{latestErr: ErrNoRelease}
	_, err := newService(src, &fakeReplacer{}, &memCache{}).Check(context.Background())
	if !errors.Is(err, ErrNoRelease) {
		t.Errorf("got %v, want ErrNoRelease", err)
	}
}

func TestUpdateReplacesExecutable(t *testing.T) {
	src, _ := releaseFixture(t, "NEW-BINARY")
	rep := &fakeReplacer{}
	out, err := newService(src, rep, &memCache{}).Update(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !out.Updated || out.From != "0.5.0" || out.To != "0.6.0" {
		t.Errorf("outcome = %+v", out)
	}
	if rep.path != "/Users/u/.local/bin/devsweep" || string(rep.data) != "NEW-BINARY" {
		t.Errorf("replaced %q with %q", rep.path, rep.data)
	}
}

func TestUpdateReplacesTheResolvedPath(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	rep := &fakeReplacer{}
	s := newService(src, rep, &memCache{})
	s.Exe, s.Resolved = "/Users/u/bin/devsweep", "/Users/u/tools/devsweep-real"
	if _, err := s.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rep.path != "/Users/u/tools/devsweep-real" {
		t.Errorf("replaced %q, want the symlink target", rep.path)
	}
}

func TestUpdateRefusesChecksumMismatch(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	src.files["https://dl/"+ChecksumsName] = []byte(digestA + "  " + AssetName("0.6.0", "arm64") + "\n")
	rep := &fakeReplacer{}
	_, err := newService(src, rep, &memCache{}).Update(context.Background())
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("got %v, want ErrChecksumMismatch", err)
	}
	if rep.data != nil {
		t.Error("the executable was replaced despite a checksum mismatch")
	}
}

func TestUpdateRefusesMissingChecksumEntry(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	src.files["https://dl/"+ChecksumsName] = []byte(digestA + "  something-else.tar.gz\n")
	rep := &fakeReplacer{}
	if _, err := newService(src, rep, &memCache{}).Update(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	if rep.data != nil {
		t.Error("replaced without a checksum")
	}
}

func TestUpdateMissingAssets(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	delete(src.release.Assets, ChecksumsName)
	if _, err := newService(src, &fakeReplacer{}, &memCache{}).Update(context.Background()); err == nil {
		t.Error("expected an error without checksums.txt")
	}
	src, _ = releaseFixture(t, "NEW")
	s := newService(src, &fakeReplacer{}, &memCache{})
	s.Arch = "riscv64"
	if _, err := s.Update(context.Background()); err == nil {
		t.Error("expected an error for an unsupported architecture")
	}
}

func TestUpdateAlreadyCurrent(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	rep := &fakeReplacer{}
	s := newService(src, rep, &memCache{})
	s.Current = "0.6.0"
	out, err := s.Update(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if out.Updated || !out.UpToDate || len(src.downloads) != 0 || rep.data != nil {
		t.Errorf("outcome = %+v, downloads = %v", out, src.downloads)
	}
}

func TestUpdateManagedInstallsDoNotTouchTheNetwork(t *testing.T) {
	for _, tt := range []struct{ exe, resolved string }{
		{"/Applications/Devsweep.app/Contents/Helpers/devsweep", "/Applications/Devsweep.app/Contents/Helpers/devsweep"},
		{"/opt/homebrew/bin/devsweep", "/opt/homebrew/Cellar/devsweep/0.5.0/bin/devsweep"},
	} {
		src, _ := releaseFixture(t, "NEW")
		rep := &fakeReplacer{}
		s := newService(src, rep, &memCache{})
		s.Exe, s.Resolved = tt.exe, tt.resolved
		out, err := s.Update(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if out.Updated || out.Kind == Standalone {
			t.Errorf("%s: outcome = %+v", tt.exe, out)
		}
		if src.latestN != 0 || rep.data != nil {
			t.Errorf("%s: a managed install must not hit the network or replace itself", tt.exe)
		}
	}
}

func TestUpdateRefusesDevBuild(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	rep := &fakeReplacer{}
	s := newService(src, rep, &memCache{})
	s.Current = "dev"
	if _, err := s.Update(context.Background()); !errors.Is(err, ErrDevBuild) {
		t.Errorf("got %v, want ErrDevBuild", err)
	}
	if rep.data != nil {
		t.Error("replaced a development build")
	}
}

func TestUpdateReplaceFailureIsReported(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	rep := &fakeReplacer{err: errors.New("permission denied")}
	if _, err := newService(src, rep, &memCache{}).Update(context.Background()); err == nil {
		t.Error("expected the replace error")
	}
}

func TestNoticeAvailable(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	cache := &memCache{}
	got := newService(src, &fakeReplacer{}, cache).Notice(context.Background())
	if got == "" {
		t.Fatal("expected a notice")
	}
	for _, want := range []string{"0.6.0", "0.5.0", "devsweep update"} {
		if !strings.Contains(got, want) {
			t.Errorf("notice %q should mention %q", got, want)
		}
	}
	if cache.saved != 1 || !cache.entry.CheckedAt.Equal(now) || cache.entry.Latest != "0.6.0" {
		t.Errorf("cache = %+v (saved %d)", cache.entry, cache.saved)
	}
}

func TestNoticeWaitsForTheReleaseAssets(t *testing.T) {
	for _, remove := range []string{AssetName("0.6.0", "arm64"), ChecksumsName} {
		src, _ := releaseFixture(t, "NEW")
		delete(src.release.Assets, remove)
		cache := &memCache{}
		if got := newService(src, &fakeReplacer{}, cache).Notice(context.Background()); got != "" {
			t.Errorf("without %s the notice = %q, want none", remove, got)
		}
		if cache.entry.Latest != "" {
			t.Errorf("a release that is not ready must not be cached as the latest: %+v", cache.entry)
		}
	}
}

func TestNoticeMentionsBrewForHomebrew(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	s := newService(src, &fakeReplacer{}, &memCache{})
	s.Exe, s.Resolved = "/opt/homebrew/bin/devsweep", "/opt/homebrew/Cellar/devsweep/0.5.0/bin/devsweep"
	if got := s.Notice(context.Background()); !strings.Contains(got, "brew upgrade devsweep") {
		t.Errorf("notice = %q", got)
	}
}

func TestNoticeAtMostOncePerInterval(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	cache := &memCache{ok: true, entry: CacheEntry{CheckedAt: now.Add(-23 * time.Hour)}}
	if got := newService(src, &fakeReplacer{}, cache).Notice(context.Background()); got != "" {
		t.Errorf("notice within 24h = %q, want none", got)
	}
	if src.latestN != 0 {
		t.Error("checked the network within 24h of the last check")
	}

	cache.entry.CheckedAt = now.Add(-25 * time.Hour)
	if got := newService(src, &fakeReplacer{}, cache).Notice(context.Background()); got == "" {
		t.Error("expected a notice after 24h")
	}
}

func TestNoticeFromFreshCacheStillShowsANewerVersion(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	cache := &memCache{ok: true, entry: CacheEntry{CheckedAt: now.Add(-time.Hour), Latest: "0.6.0"}}
	got := newService(src, &fakeReplacer{}, cache).Notice(context.Background())
	if !strings.Contains(got, "0.6.0") {
		t.Errorf("notice = %q, want one for the cached 0.6.0", got)
	}
	if src.latestN != 0 || cache.saved != 0 {
		t.Errorf("a fresh cache must not cause a network check or a cache write (latest calls %d, saves %d)", src.latestN, cache.saved)
	}
}

func TestNoticeFromFreshCacheStaysQuietWhenCurrent(t *testing.T) {
	src, _ := releaseFixture(t, "NEW")
	for _, latest := range []string{"", "0.5.0", "0.4.0", "garbage"} {
		cache := &memCache{ok: true, entry: CacheEntry{CheckedAt: now.Add(-time.Hour), Latest: latest}}
		if got := newService(src, &fakeReplacer{}, cache).Notice(context.Background()); got != "" {
			t.Errorf("cached latest %q: notice = %q", latest, got)
		}
	}
}

func TestNoticeSilentCases(t *testing.T) {
	t.Run("dev build", func(t *testing.T) {
		src, _ := releaseFixture(t, "NEW")
		s := newService(src, &fakeReplacer{}, &memCache{})
		s.Current = "dev"
		if got := s.Notice(context.Background()); got != "" || src.latestN != 0 {
			t.Errorf("notice = %q, latest calls = %d", got, src.latestN)
		}
	})
	t.Run("app bundle", func(t *testing.T) {
		src, _ := releaseFixture(t, "NEW")
		s := newService(src, &fakeReplacer{}, &memCache{})
		s.Exe, s.Resolved = "/Applications/Devsweep.app/Contents/Helpers/devsweep", "/Applications/Devsweep.app/Contents/Helpers/devsweep"
		if got := s.Notice(context.Background()); got != "" || src.latestN != 0 {
			t.Errorf("notice = %q, latest calls = %d", got, src.latestN)
		}
	})
	t.Run("up to date", func(t *testing.T) {
		src, _ := releaseFixture(t, "NEW")
		s := newService(src, &fakeReplacer{}, &memCache{})
		s.Current = "0.6.0"
		if got := s.Notice(context.Background()); got != "" {
			t.Errorf("notice = %q", got)
		}
	})
	t.Run("network failure is silent and still rate limited", func(t *testing.T) {
		src := &fakeSource{latestErr: errors.New("offline")}
		cache := &memCache{}
		if got := newService(src, &fakeReplacer{}, cache).Notice(context.Background()); got != "" {
			t.Errorf("notice = %q", got)
		}
		if cache.saved != 1 {
			t.Error("a failed check must be recorded so an offline machine is not retried on every run")
		}
	})
	t.Run("no release", func(t *testing.T) {
		src := &fakeSource{latestErr: ErrNoRelease}
		if got := newService(src, &fakeReplacer{}, &memCache{}).Notice(context.Background()); got != "" {
			t.Errorf("notice = %q", got)
		}
	})
}

func TestNoticeTimesOut(t *testing.T) {
	src := &fakeSource{block: true}
	s := newService(src, &fakeReplacer{}, &memCache{})
	s.NoticeTimeout = 20 * time.Millisecond
	start := time.Now()
	if got := s.Notice(context.Background()); got != "" {
		t.Errorf("notice = %q", got)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the notice did not respect its timeout")
	}
}
