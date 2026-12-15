package updates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/isaacismaelx14/devsweep/internal/update"
)

const latestJSON = `{
  "tag_name": "v0.6.0",
  "draft": false,
  "prerelease": false,
  "assets": [
    {"name": "devsweep_0.6.0_darwin_arm64.tar.gz", "browser_download_url": "https://github.com/x/y/releases/download/v0.6.0/devsweep_0.6.0_darwin_arm64.tar.gz"},
    {"name": "checksums.txt", "browser_download_url": "https://github.com/x/y/releases/download/v0.6.0/checksums.txt"}
  ]
}`

func newSource(srv *httptest.Server) *GitHub {
	return &GitHub{Repo: "owner/repo", APIBase: srv.URL, Client: srv.Client(), UserAgent: "devsweep/test"}
}

func TestLatest(t *testing.T) {
	var gotPath, gotUA, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotUA, gotAccept = r.URL.Path, r.Header.Get("User-Agent"), r.Header.Get("Accept")
		_, _ = w.Write([]byte(latestJSON))
	}))
	defer srv.Close()

	rel, err := newSource(srv).Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/repos/owner/repo/releases/latest" {
		t.Errorf("path = %q", gotPath)
	}
	if gotUA != "devsweep/test" || !strings.Contains(gotAccept, "github") {
		t.Errorf("headers: UA %q Accept %q", gotUA, gotAccept)
	}
	if rel.Tag != "v0.6.0" || rel.Version != "0.6.0" {
		t.Errorf("release = %+v", rel)
	}
	if len(rel.Assets) != 2 || !strings.HasSuffix(rel.Assets["checksums.txt"], "/checksums.txt") {
		t.Errorf("assets = %v", rel.Assets)
	}
}

func TestLatestNotFoundIsNoRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}))
	defer srv.Close()
	if _, err := newSource(srv).Latest(context.Background()); !errors.Is(err, update.ErrNoRelease) {
		t.Errorf("got %v, want ErrNoRelease", err)
	}
}

func TestLatestErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"server error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) }},
		{"rate limited", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "limit", 403) }},
		{"bad json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }},
		{"no tag", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"assets":[]}`)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			_, err := newSource(srv).Latest(context.Background())
			if err == nil || errors.Is(err, update.ErrNoRelease) {
				t.Errorf("got %v, want a real error", err)
			}
		})
	}
}

func TestDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/file", http.StatusFound)
		case "/file":
			_, _ = w.Write([]byte("0123456789"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := newSource(srv)

	got, err := src.Download(context.Background(), srv.URL+"/redirect", 100)
	if err != nil || string(got) != "0123456789" {
		t.Errorf("Download = %q, %v", got, err)
	}
	if _, err := src.Download(context.Background(), srv.URL+"/file", 5); err == nil {
		t.Error("expected an error when the body exceeds the limit")
	}
	if _, err := src.Download(context.Background(), srv.URL+"/missing", 100); err == nil {
		t.Error("expected an error for a 404")
	}
}

func TestDownloadHonorsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := newSource(srv).Download(ctx, srv.URL, 10); err == nil {
		t.Error("expected a timeout error")
	}
}
