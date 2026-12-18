package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func TestLicenseHybridPQVerificationMatrix(t *testing.T) {
	hk, err := pqc.GenerateHybridSignKey()
	if err != nil {
		t.Fatalf("GenerateHybridSignKey: %v", err)
	}
	vk, err := hk.VerifyKey()
	if err != nil {
		t.Fatalf("VerifyKey: %v", err)
	}

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	payload := Payload{
		LicenseID:     "lic_hybrid_001",
		Tier:          TierEnterprise,
		Seats:         10,
		IssuedAt:      now.Add(-time.Hour).Format(time.RFC3339),
		ValidUntil:    now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	}

	hybridRaw, err := SignHybrid(hk.Ed25519, hk.MLDSA65, DefaultOfflineMasterKID, payload)
	if err != nil {
		t.Fatalf("SignHybrid: %v", err)
	}

	krHybrid := Keyring{
		DefaultOfflineMasterKID: {
			KID:        DefaultOfflineMasterKID,
			PubKey:     vk.Ed25519,
			MLDSA65Pub: vk.MLDSA65.Bytes(),
			KeyClass:   KeyClassOfflineMaster,
		},
	}

	// 1. Valid hybrid PASS.
	st := VerifyBytes(hybridRaw, VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: krHybrid})
	if !st.Valid || st.Code != CodeOK {
		t.Fatalf("valid hybrid license failed: %+v", st)
	}

	// 2. Stripped PQ sig FAIL when PQ key is in keyring.
	var strippedEnv File
	if err := json.Unmarshal(hybridRaw, &strippedEnv); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	strippedEnv.PQAlg = ""
	strippedEnv.PQSigB64 = ""
	strippedRaw, _ := json.Marshal(strippedEnv)
	if st := VerifyBytes(strippedRaw, VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: krHybrid}); st.Valid || st.Code != CodeBadSignature {
		t.Fatalf("stripped PQ sig must fail with CodeBadSignature, got %+v", st)
	}

	// 3. Corrupted Ed25519 FAIL.
	var badEdEnv File
	_ = json.Unmarshal(hybridRaw, &badEdEnv)
	edBytes, _ := base64.RawURLEncoding.DecodeString(badEdEnv.SigB64)
	edBytes[0] ^= 0x01
	badEdEnv.SigB64 = base64.RawURLEncoding.EncodeToString(edBytes)
	badEdRaw, _ := json.Marshal(badEdEnv)
	if st := VerifyBytes(badEdRaw, VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: krHybrid}); st.Valid || st.Code != CodeBadSignature {
		t.Fatalf("corrupted Ed25519 must fail with CodeBadSignature, got %+v", st)
	}

	// 4. Corrupted ML-DSA-65 FAIL.
	var badPQEnv File
	_ = json.Unmarshal(hybridRaw, &badPQEnv)
	pqBytes, _ := base64.RawURLEncoding.DecodeString(badPQEnv.PQSigB64)
	pqBytes[0] ^= 0x01
	badPQEnv.PQSigB64 = base64.RawURLEncoding.EncodeToString(pqBytes)
	badPQRaw, _ := json.Marshal(badPQEnv)
	if st := VerifyBytes(badPQRaw, VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: krHybrid}); st.Valid || st.Code != CodeBadSignature {
		t.Fatalf("corrupted ML-DSA-65 must fail with CodeBadSignature, got %+v", st)
	}

	// 5. Legacy v1 Ed25519 PASS when keyring has Ed25519-only entry and RequirePQ is false.
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	legacyRaw, err := Sign(edPriv, DefaultOfflineMasterKID, payload)
	if err != nil {
		t.Fatalf("Sign(legacy): %v", err)
	}
	krLegacy := Keyring{
		DefaultOfflineMasterKID: {
			KID:      DefaultOfflineMasterKID,
			PubKey:   edPub,
			KeyClass: KeyClassOfflineMaster,
		},
	}
	if st := VerifyBytes(legacyRaw, VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: krLegacy}); !st.Valid || st.Code != CodeOK {
		t.Fatalf("legacy v1 Ed25519 license must pass: %+v", st)
	}

	// 6. Legacy v1 Ed25519 FAIL when RequirePQ == true.
	if st := VerifyBytes(legacyRaw, VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: krLegacy, RequirePQ: true}); st.Valid || st.Code != CodeBadSignature {
		t.Fatalf("legacy v1 license must fail when RequirePQ is true: %+v", st)
	}
}
