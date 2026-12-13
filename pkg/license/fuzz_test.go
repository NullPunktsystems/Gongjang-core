package license

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"
)

func FuzzVerifyBytes(f *testing.F) {
	// Deterministic test keypairs (never real production keys).
	seedA := bytes.Repeat([]byte{0x11}, ed25519.SeedSize)
	seedB := bytes.Repeat([]byte{0x22}, ed25519.SeedSize)
	privA := ed25519.NewKeyFromSeed(seedA)
	privB := ed25519.NewKeyFromSeed(seedB)
	pubA := privA.Public().(ed25519.PublicKey)
	pubB := privB.Public().(ed25519.PublicKey)

	kr := Keyring{
		DefaultOnlineProKID:     {KID: DefaultOnlineProKID, PubKey: pubA, KeyClass: KeyClassOnlinePro},
		DefaultOfflineMasterKID: {KID: DefaultOfflineMasterKID, PubKey: pubB, KeyClass: KeyClassOfflineMaster},
	}
	buildTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	issued := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	checkAt := issued.Add(2 * time.Hour)
	opts := VerifyOptions{Now: checkAt, BuildTime: buildTime, Keyring: kr}

	validPro, err := Sign(privA, DefaultOnlineProKID, Payload{
		LicenseID:  "fuzz_pro_01",
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   issued.Format(time.RFC3339),
		ValidUntil: issued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		f.Fatalf("sign validPro: %v", err)
	}
	validEnt, err := Sign(privB, DefaultOfflineMasterKID, Payload{
		LicenseID:     "fuzz_ent_01",
		Tier:          TierEnterprise,
		Seats:         10,
		IssuedAt:      issued.Format(time.RFC3339),
		ValidUntil:    issued.Add(365 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	})
	if err != nil {
		f.Fatalf("sign validEnt: %v", err)
	}
	forgedScope, err := Sign(privA, DefaultOnlineProKID, Payload{
		LicenseID:     "fuzz_forged_scope",
		Tier:          TierEnterprise,
		Seats:         50,
		IssuedAt:      issued.Format(time.RFC3339),
		ValidUntil:    issued.Add(365 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	})
	if err != nil {
		f.Fatalf("sign forgedScope: %v", err)
	}

	bomCRLF := append([]byte("\xEF\xBB\xBF"), bytes.ReplaceAll(validPro, []byte("\n"), []byte("\r\n"))...)
	badB64, _ := json.Marshal(File{KID: DefaultOnlineProKID, PayloadB64: "!!!not-base64!!!", SigB64: "???"})
	hugePayload := bytes.Repeat([]byte("A"), 128*1024)
	validByPayload := map[string]struct{}{}
	for _, raw := range [][]byte{validPro, validEnt} {
		var env File
		if json.Unmarshal(raw, &env) == nil {
			validByPayload[env.KID+"."+env.PayloadB64+"."+env.SigB64] = struct{}{}
		}
	}

	f.Add(validPro)
	f.Add(validEnt)
	f.Add(forgedScope)
	f.Add(bomCRLF)
	f.Add(badB64)
	f.Add(validPro[:len(validPro)/2])
	f.Add([]byte("{}"))
	f.Add([]byte(""))
	f.Add([]byte("\xFF\xFE\x00\x01"))
	f.Add(hugePayload)

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512*1024 {
			return
		}
		st := VerifyBytes(data, opts)
		if !st.Valid {
			return
		}
		// Any input that verifies as Valid MUST carry an authentic unmodified
		// (kid, payload_b64, sig_b64) tuple signed by our test keyring.
		trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")))
		var env File
		if err := json.Unmarshal(trimmed, &env); err != nil {
			t.Fatalf("VerifyBytes returned Valid=true on unparseable JSON: %v", err)
		}
		sig, err := base64.RawURLEncoding.DecodeString(env.SigB64)
		if err != nil || len(sig) != ed25519.SignatureSize {
			t.Fatalf("VerifyBytes returned Valid=true with invalid signature encoding")
		}
		key := env.KID + "." + env.PayloadB64 + "." + env.SigB64
		if _, known := validByPayload[key]; !known {
			// Verify cryptographically that it actually has a valid Ed25519 signature.
			k, ok := kr[env.KID]
			if !ok || !ed25519.Verify(k.PubKey, []byte(env.KID+"."+env.PayloadB64), sig) {
				t.Fatalf("FALSE UNLOCK: VerifyBytes returned Valid=true without valid Ed25519 signature (kid=%q)", env.KID)
			}
		}
	})
}
