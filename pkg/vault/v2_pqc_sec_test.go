package vault

import (
	"errors"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func TestDefaultFormatRejectsDowngradedArgon2MemoryV2Vault(t *testing.T) {
	t.Parallel()

	// Craft a valid v2 vault with a weak 1 KiB Argon2id memory parameter.
	weakFmt := DefaultFormat
	weakFmt.MinArgon2MemoryKiB = 1
	blob, err := weakFmt.SealV2WithParams(
		[]byte("secret-design"),
		"correct-horse-battery-staple",
		pqc.Argon2idParams{Time: 1, MemoryKiB: 1, Threads: 1},
	)
	if err != nil {
		t.Fatalf("SealV2WithParams(1 KiB): %v", err)
	}

	// DefaultFormat (MinArgon2MemoryKiB == 0) MUST enforce pqc.MinArgon2MemoryKiB (8 MiB)
	// on Open/ParseHeader and reject the downgraded 1 KiB vault.
	if _, err := DefaultFormat.Open(blob, "correct-horse-battery-staple"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("VULN-CORE-03: DefaultFormat.Open accepted downgraded 1 KiB Argon2id v2 vault (err=%v, want ErrAuthFailed)", err)
	}
}
