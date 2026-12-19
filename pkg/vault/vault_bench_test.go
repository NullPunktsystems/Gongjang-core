package vault

import (
	"bytes"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func benchVaultFormat() Format {
	return Format{
		Magic:              Magic,
		HKDFInfo:           hkdfInfo,
		MinIterations:      1000,
		Iterations:         1000,
		MinArgon2MemoryKiB: 1024,
		Argon2Params:       pqc.Argon2idParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	}
}

func BenchmarkVaultSealV2_64KB(b *testing.B) {
	f := benchVaultFormat()
	payload := bytes.Repeat([]byte("gongjang-core-vault-payload-data"), 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := f.SealV2(payload, "bench-passphrase-123"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVaultOpenV2_64KB(b *testing.B) {
	f := benchVaultFormat()
	payload := bytes.Repeat([]byte("gongjang-core-vault-payload-data"), 1024)
	blob, err := f.SealV2(payload, "bench-passphrase-123")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := f.Open(blob, "bench-passphrase-123"); err != nil {
			b.Fatal(err)
		}
	}
}
