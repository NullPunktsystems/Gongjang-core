package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestOfflineRevocationList_RevokesOnlyTargetLicenseID(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	now := time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	perp := "2099-12-31T23:59:59Z"
	kr := Keyring{
		DefaultOfflineMasterKID: {
			KID:      DefaultOfflineMasterKID,
			PubKey:   pub,
			KeyClass: KeyClassOfflineMaster,
		},
	}

	signTester := func(id string) []byte {
		raw, err := Sign(priv, DefaultOfflineMasterKID, Payload{
			LicenseID:             id,
			Tier:                  TierPro,
			Seats:                 1,
			IssuedAt:              now.Format(time.RFC3339),
			ValidUntil:            "2100-01-03T22:00:00Z",
			PerpetualMaxBuildDate: &perp,
			ServerEnabled:         false,
		})
		if err != nil {
			t.Fatalf("sign %s: %v", id, err)
		}
		return raw
	}

	lic07 := signTester("lic_founder_tester_07")
	lic08 := signTester("lic_founder_tester_08")

	// Before revocation: both forever keys verify cleanly even decades in the future.
	future := time.Date(2099, 6, 1, 0, 0, 0, 0, time.UTC)
	stBefore := VerifyBytes(lic07, VerifyOptions{Now: future, BuildTime: now, Keyring: kr})
	if stBefore.Code != CodeOK || !stBefore.Valid || !stBefore.Unlocked {
		t.Fatalf("expected active forever license before revocation, got %+v", stBefore)
	}

	// Revoke ONLY lic_founder_tester_07.
	crl := map[string]string{
		"lic_founder_tester_07": "leaked publicly",
	}
	stRevoked := VerifyBytes(lic07, VerifyOptions{Now: now, BuildTime: now, Keyring: kr, RevokedIDs: crl})
	if stRevoked.Code != CodeRevoked || stRevoked.Valid || stRevoked.Unlocked {
		t.Fatalf("expected ERR_REVOKED for revoked license_id, got %+v", stRevoked)
	}
	if !strings.Contains(stRevoked.Message, "leaked publicly") {
		t.Fatalf("expected revocation reason in message, got %q", stRevoked.Message)
	}

	// Sibling tester key stays completely unaffected.
	stSibling := VerifyBytes(lic08, VerifyOptions{Now: future, BuildTime: now, Keyring: kr, RevokedIDs: crl})
	if stSibling.Code != CodeOK || !stSibling.Valid || !stSibling.Unlocked {
		t.Fatalf("expected sibling forever license unaffected, got %+v", stSibling)
	}
}
