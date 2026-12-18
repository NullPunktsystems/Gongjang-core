package pqc

import "testing"

func FuzzDecodeEnvelope(f *testing.F) {
	priv, err := GenerateHybridKEMKey()
	if err == nil {
		if pub, err := priv.PublicKey(); err == nil {
			if blob, err := SealEnvelope(pub, []byte("seed"), []byte("meta"), "fuzz"); err == nil {
				f.Add(blob)
			}
		}
	}
	f.Add([]byte(EnvelopeMagic))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		hdr, raw, err := DecodeEnvelopeHeader(data)
		if err != nil {
			return
		}
		if hdr.Version != EnvelopeVersion || hdr.AlgCode != AlgCodeHybridKEM {
			t.Fatalf("unexpected decoded header version/alg: %+v", hdr)
		}
		if len(raw) != EnvelopeFixedHeaderSize+len(hdr.Metadata) {
			t.Fatalf("raw header length mismatch: %d vs %d", len(raw), EnvelopeFixedHeaderSize+len(hdr.Metadata))
		}
	})
}

func FuzzVaultDecode(f *testing.F) {
	params := Argon2idParams{Time: 1, MemoryKiB: 1024, Threads: 1}
	if blob, err := SealPassphraseVault([]byte("seed"), "passphrase", params, "fuzz"); err == nil {
		f.Add(blob)
	}
	f.Add([]byte(VaultV2Magic))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		hdr, err := DecodeVaultHeader(data, 1)
		if err != nil {
			return
		}
		if hdr.Version != VaultV2Version || hdr.KDFID != KDFArgon2idHKDFSHA3 {
			t.Fatalf("unexpected vault header: %+v", hdr)
		}
	})
}
