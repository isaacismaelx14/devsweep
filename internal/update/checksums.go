package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// ErrChecksumMismatch means the downloaded bytes do not match the published
// sha256, so nothing is installed.
var ErrChecksumMismatch = errors.New("checksum mismatch")

// ParseChecksums reads a checksums.txt in the "<sha256>  <file>" format that
// shasum -a 256 prints. Lines it does not understand are ignored.
func ParseChecksums(data []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || len(fields[0]) != sha256.Size*2 {
			continue
		}
		out[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
	}
	return out
}

// VerifyChecksum compares data against a hex sha256 digest.
func VerifyChecksum(data []byte, want string) error {
	want = strings.ToLower(strings.TrimSpace(want))
	sum := sha256.Sum256(data)
	if want == "" || hex.EncodeToString(sum[:]) != want {
		return ErrChecksumMismatch
	}
	return nil
}
