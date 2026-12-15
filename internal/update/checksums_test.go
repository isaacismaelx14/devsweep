package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

const digestA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const digestB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestParseChecksums(t *testing.T) {
	in := digestA + "  devsweep_0.6.0_darwin_arm64.tar.gz\n" +
		digestB + " *devsweep_0.6.0_darwin_amd64.tar.gz\r\n" +
		"\n" +
		"not a checksum line\n"
	sums := ParseChecksums([]byte(in))
	if got := sums["devsweep_0.6.0_darwin_arm64.tar.gz"]; got != digestA {
		t.Errorf("arm64 = %q, want %q", got, digestA)
	}
	if got := sums["devsweep_0.6.0_darwin_amd64.tar.gz"]; got != digestB {
		t.Errorf("amd64 = %q, want %q", got, digestB)
	}
	if len(sums) != 2 {
		t.Errorf("parsed %d entries, want 2: %v", len(sums), sums)
	}
}

func TestVerifyChecksum(t *testing.T) {
	data := []byte("payload")
	sum := sha256.Sum256(data)
	good := hex.EncodeToString(sum[:])

	if err := VerifyChecksum(data, good); err != nil {
		t.Errorf("good digest: %v", err)
	}
	if err := VerifyChecksum(data, "  "+good+"\n"); err != nil {
		t.Errorf("digest with spaces: %v", err)
	}
	if err := VerifyChecksum(data, digestA); !errors.Is(err, ErrChecksumMismatch) {
		t.Errorf("wrong digest: got %v, want ErrChecksumMismatch", err)
	}
	if err := VerifyChecksum(data, ""); !errors.Is(err, ErrChecksumMismatch) {
		t.Errorf("empty digest: got %v, want ErrChecksumMismatch", err)
	}
}
