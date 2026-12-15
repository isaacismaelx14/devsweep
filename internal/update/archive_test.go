package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

type entry struct {
	name string
	body string
	typ  byte
}

func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: typ}
		if typ == tar.TypeSymlink {
			hdr.Linkname = "/etc/passwd"
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractBinary(t *testing.T) {
	data := tarball(t, entry{name: "LICENSE", body: "mit"}, entry{name: "devsweep", body: "BINARY"})
	got, err := ExtractBinary(data, "devsweep", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "BINARY" {
		t.Errorf("got %q", got)
	}
}

func TestExtractBinaryAcceptsDotSlashPrefix(t *testing.T) {
	data := tarball(t, entry{name: "./devsweep", body: "BINARY"})
	if _, err := ExtractBinary(data, "devsweep", 1<<20); err != nil {
		t.Fatal(err)
	}
}

func TestExtractBinaryRejects(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"missing", tarball(t, entry{name: "LICENSE", body: "mit"})},
		{"nested path", tarball(t, entry{name: "dir/devsweep", body: "x"})},
		{"symlink", tarball(t, entry{name: "devsweep", typ: tar.TypeSymlink})},
		{"not gzip", []byte("plain text")},
		{"too large", tarball(t, entry{name: "devsweep", body: strings.Repeat("x", 64)})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limit := int64(1 << 20)
			if tt.name == "too large" {
				limit = 16
			}
			if _, err := ExtractBinary(tt.data, "devsweep", limit); err == nil {
				t.Error("expected an error")
			}
		})
	}
}
