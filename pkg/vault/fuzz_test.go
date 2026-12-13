package vault

import (
	"encoding/binary"
	"testing"
)

func FuzzVaultOpenAndParseHeader(f *testing.F) {
	fastFmt := Format{
		Magic:         Magic,
		HKDFInfo:      hkdfInfo,
		MinIterations: 1,
		Iterations:    1,
	}
	validBlob, err := fastFmt.SealWithIterations([]byte(`{"project":"fuzz-vault","rev":1}`), "test-passphrase", 1)
	if err != nil {
		f.Fatalf("seed SealWithIterations: %v", err)
	}

	flipped := append([]byte(nil), validBlob...)
	flipped[len(flipped)-1] ^= 0xFF

	badBucket := make([]byte, HeaderSize+GCMTagSize)
	copy(badBucket[:8], Magic)
	binary.BigEndian.PutUint16(badBucket[8:10], Version)
	binary.BigEndian.PutUint16(badBucket[10:12], KDFPBKDF2SHA512HKDF)
	binary.BigEndian.PutUint32(badBucket[12:16], 1)
	binary.BigEndian.PutUint32(badBucket[16:20], 0xFFFFFFFF)

	f.Add(validBlob, "test-passphrase")
	f.Add(flipped, "test-passphrase")
	f.Add(validBlob[:HeaderSize], "test-passphrase")
	f.Add(validBlob[:16], "test-passphrase")
	f.Add(badBucket, "test-passphrase")
	f.Add([]byte{}, "")
	f.Add([]byte("GJVLT01\x00"), "pw")

	f.Fuzz(func(t *testing.T, blob []byte, password string) {
		if len(blob) > 256*1024 {
			return
		}
		_ = IsEncrypted(blob)
		hdr, err := DefaultFormat.ParseHeader(blob)
		if err != nil {
			// Invalid header MUST fail fast in OpenBytes without panicking.
			if _, openErr := OpenBytes(blob, password); openErr == nil {
				t.Fatalf("OpenBytes succeeded despite ParseHeader failure: %v", err)
			}
			return
		}
		// Bound PBKDF2 work during fuzzing so fuzzer never stalls on 10M-iter headers.
		if hdr.Iterations <= 1000 {
			_, _ = OpenBytes(blob, password)
		}
	})
}
