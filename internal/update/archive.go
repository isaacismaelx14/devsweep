package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
)

// ExtractBinary returns the regular file called name from a .tar.gz held in
// memory. Only a top-level entry matches, so a crafted archive cannot smuggle
// the binary in through a nested path or a link. The result is capped at limit
// bytes.
func ExtractBinary(tgz []byte, name string, limit int64) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return nil, fmt.Errorf("open archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s not found in the archive", name)
		}
		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}
		if path.Clean(hdr.Name) != name {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("%s in the archive is not a regular file", name)
		}
		if hdr.Size > limit {
			return nil, fmt.Errorf("%s in the archive is larger than %d bytes", name, limit)
		}
		data, err := io.ReadAll(io.LimitReader(tr, limit+1))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("%s in the archive is larger than %d bytes", name, limit)
		}
		return data, nil
	}
}
