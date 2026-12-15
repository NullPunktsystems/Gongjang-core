package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

// --- Minimal CBOR Encoder Helpers for Real WebAuthn Cryptographic Tests ---

func cborAppendUint(dst []byte, major byte, v uint64) []byte {
	hdr := major << 5
	switch {
	case v < 24:
		return append(dst, hdr|byte(v))
	case v <= 0xff:
		return append(dst, hdr|24, byte(v))
	case v <= 0xffff:
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], uint16(v))
		return append(append(dst, hdr|25), b[:]...)
	default:
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(v))
		return append(append(dst, hdr|26), b[:]...)
	}
}

func cborInt(v int64) []byte {
	if v >= 0 {
		return cborAppendUint(nil, 0, uint64(v))
	}
	return cborAppendUint(nil, 1, uint64(-1-v))
}

func cborBytes(b []byte) []byte {
	return append(cborAppendUint(nil, 2, uint64(len(b))), b...)
}

func cborText(s string) []byte {
	return append(cborAppendUint(nil, 3, uint64(len(s))), []byte(s)...)
}

func buildAttestationObject(rpID string, signCount uint32, credID, coseKey []byte) string {
	rpHash := sha256.Sum256([]byte(rpID))
	var authData bytes.Buffer
	authData.Write(rpHash[:])
	authData.WriteByte(0x41) // UP | AT
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], signCount)
	authData.Write(sc[:])
	authData.Write(make([]byte, 16)) // AAGUID
	var cl [2]byte
	binary.BigEndian.PutUint16(cl[:], uint16(len(credID)))
	authData.Write(cl[:])
	authData.Write(credID)
	authData.Write(coseKey)

	var obj []byte
	obj = cborAppendUint(obj, 5, 3)
	obj = append(obj, cborText("fmt")...)
	obj = append(obj, cborText("none")...)
	obj = append(obj, cborText("attStmt")...)
	obj = cborAppendUint(obj, 5, 0)
	obj = append(obj, cborText("authData")...)
	obj = append(obj, cborBytes(authData.Bytes())...)
	return base64.RawURLEncoding.EncodeToString(obj)
}

func buildAssertionAuthData(rpID string, signCount uint32) []byte {
	rpHash := sha256.Sum256([]byte(rpID))
	var buf bytes.Buffer
	buf.Write(rpHash[:])
	buf.WriteByte(0x01) // UP
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], signCount)
	buf.Write(sc[:])
	return buf.Bytes()
}

func encodeCOSEES256(pub *ecdsa.PublicKey) []byte {
	x := pub.X.FillBytes(make([]byte, 32))
	y := pub.Y.FillBytes(make([]byte, 32))
	var out []byte
	out = cborAppendUint(out, 5, 5)
	out = append(out, cborInt(1)...)
	out = append(out, cborInt(2)...)
	out = append(out, cborInt(3)...)
	out = append(out, cborInt(-7)...)
	out = append(out, cborInt(-1)...)
	out = append(out, cborInt(1)...)
	out = append(out, cborInt(-2)...)
	out = append(out, cborBytes(x)...)
	out = append(out, cborInt(-3)...)
	out = append(out, cborBytes(y)...)
	return out
}

func encodeCOSEEdDSA(pub ed25519.PublicKey) []byte {
	var out []byte
	out = cborAppendUint(out, 5, 4)
	out = append(out, cborInt(1)...)
	out = append(out, cborInt(1)...)
	out = append(out, cborInt(3)...)
	out = append(out, cborInt(-8)...)
	out = append(out, cborInt(-1)...)
	out = append(out, cborInt(6)...)
	out = append(out, cborInt(-2)...)
	out = append(out, cborBytes(pub)...)
	return out
}

func encodeCOSERS256(pub *rsa.PublicKey) []byte {
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	var out []byte
	out = cborAppendUint(out, 5, 4)
	out = append(out, cborInt(1)...)
	out = append(out, cborInt(3)...)
	out = append(out, cborInt(3)...)
	out = append(out, cborInt(-257)...)
	out = append(out, cborInt(-1)...)
	out = append(out, cborBytes(pub.N.Bytes())...)
	out = append(out, cborInt(-2)...)
	out = append(out, cborBytes(eBytes)...)
	return out
}

func TestV125_LegacySchemaMigrationNullableEmail(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	// Seed legacy v1.24 schema with email NOT NULL on users and org_seats.
	_, err = rawDB.Exec(`
		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			email TEXT UNIQUE NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			passkey_ready INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE organizations (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			owner_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			paddle_sub_id TEXT,
			seat_limit INTEGER NOT NULL DEFAULT 4,
			tier TEXT NOT NULL DEFAULT 'enterprise',
			valid_until TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'active',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE org_seats (
			id TEXT PRIMARY KEY,
			org_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			email TEXT NOT NULL,
			user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			role TEXT NOT NULL DEFAULT 'member' CHECK(role IN ('admin','member')),
			status TEXT NOT NULL DEFAULT 'invited' CHECK(status IN ('active','invited')),
			created_at TEXT NOT NULL,
			UNIQUE(org_id, email)
		);
		INSERT INTO users (id, email, name, created_at, updated_at) VALUES ('usr_legacy1', 'legacy@corp.de', 'Legacy', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
		INSERT INTO organizations (id, name, owner_user_id, seat_limit, valid_until, status, created_at, updated_at) VALUES ('org_legacy1', 'Legacy Corp', 'usr_legacy1', 4, '2027-01-01T00:00:00Z', 'active', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
		INSERT INTO org_seats (id, org_id, email, user_id, role, status, created_at) VALUES ('seat_legacy1', 'org_legacy1', 'legacy@corp.de', 'usr_legacy1', 'admin', 'active', '2026-01-01T00:00:00Z');
	`)
	if err != nil {
		t.Fatalf("seed legacy schema: %v", err)
	}
	_ = rawDB.Close()

	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore migration failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	u, err := store.GetUserByID(context.Background(), "usr_legacy1")
	if err != nil || u.Email != "legacy@corp.de" || u.AccountStatus != "active" {
		t.Fatalf("legacy user not preserved: %+v err=%v", u, err)
	}
	org, err := store.GetUserOrganization(context.Background(), "usr_legacy1")
	if err != nil || org.Slug == "" || org.SeatsUsed != 0 {
		t.Fatalf("legacy org migration mismatch: %+v err=%v", org, err)
	}
	// Verify NULL-email managed seat creation now works cleanly on migrated DB.
	created, used, _, err := store.BatchCreateManagedSeats(context.Background(), org.ID, "https://nullpunkt.xenoo.dev", []string{"karl"}, 48, time.Now().UTC())
	if err != nil || len(created) != 1 || used != 1 {
		t.Fatalf("managed seat after migration failed: created=%+v used=%d err=%v", created, used, err)
	}
}

func TestV125_OrgAdminPortalOnlyAndSeatQuota(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()
	orig := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}

	admin, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "boss@airbus.de", "Boss", now)
	_ = h.srv.store.EnableTOTP(context.Background(), admin.ID, "JBSWY3DPEHPK3PXP", now.Unix()/totpPeriodSeconds, now)
	adminSess, _ := h.srv.store.CreateSessionWithMFA(context.Background(), admin.ID, "web", webSessionTTL, "totp", now)
	adminCookies := []*http.Cookie{{Name: sessionCookieName, Value: adminSess}}

	// Purchase 4-seat Enterprise org.
	entWH := map[string]any{
		"event_id": "evt_v125_ent", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_v125_ent", "status": "completed", "subscription_id": "sub_v125_ent",
			"customer_id": "ctm_v125", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": admin.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "40000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 4,
				"price":    map[string]any{"id": DefaultPriceEnterpriseMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(entWH, now); rr.Code != http.StatusOK {
		t.Fatalf("enterprise webhook = %d, body=%s", rr.Code, rr.Body.String())
	}

	// EnsureAutoTrial must be a no-op for Org Admin.
	_ = h.srv.store.EnsureAutoTrial(context.Background(), admin.ID, now)

	// GET /api/v1/me returns portal_only=true, empty license_nplic, seats_used=0.
	meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, adminCookies, nil)
	if meRR.Code != http.StatusOK {
		t.Fatalf("GET /me = %d body=%s", meRR.Code, meRR.Body.String())
	}
	var me struct {
		PortalOnly  bool `json:"portal_only"`
		Entitlement struct {
			Status       string `json:"status"`
			Tier         string `json:"tier"`
			LicenseNplic string `json:"license_nplic"`
		} `json:"entitlement"`
		Entitlements []any `json:"entitlements"`
		Organization struct {
			SeatLimit int `json:"seat_limit"`
			SeatsUsed int `json:"seats_used"`
		} `json:"organization"`
	}
	_ = json.Unmarshal(meRR.Body.Bytes(), &me)
	if !me.PortalOnly || me.Entitlement.Status != "portal_only" || me.Entitlement.Tier != "org_admin" || me.Entitlement.LicenseNplic != "" || len(me.Entitlements) != 0 {
		t.Fatalf("org admin /me mismatch: %+v", me)
	}
	if me.Organization.SeatLimit != 4 || me.Organization.SeatsUsed != 0 {
		t.Fatalf("expected 0/4 seats used by org admin, got %d/%d", me.Organization.SeatsUsed, me.Organization.SeatLimit)
	}

	// Org Admin MUST be blocked from legacy checkout/claim (no .nplic or claim minted for enterprise).
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/checkout/claim", map[string]string{"txn_id": "txn_v125_ent"}, nil, orig); rr.Code != http.StatusNotFound {
		t.Fatalf("enterprise checkout/claim must return 404, got %d body=%s", rr.Code, rr.Body.String())
	}

	// Org Admin MUST be blocked from trial/start and desktop auth/exchange/refresh with 403 org_admin_portal_only.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/trial/start", map[string]string{"tier": "trial_pro"}, adminCookies, orig); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "org_admin_portal_only") {
		t.Fatalf("org admin trial/start = %d body=%s", rr.Code, rr.Body.String())
	}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/authorize", map[string]string{
		"code_challenge": "abc", "code_challenge_method": "S256", "redirect_uri": "http://127.0.0.1:41234/callback",
	}, adminCookies, orig); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "org_admin_portal_only") {
		t.Fatalf("org admin desktop/authorize = %d body=%s", rr.Code, rr.Body.String())
	}
	adminRef, _ := h.srv.store.CreateSession(context.Background(), admin.ID, "desktop_refresh", desktopRefreshTTL, now)
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil, map[string]string{"Authorization": "Bearer " + adminRef}); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "org_admin_portal_only") {
		t.Fatalf("org admin desktop/refresh = %d body=%s", rr.Code, rr.Body.String())
	}

	// Admin can create ALL 4 paid member seats (0 consumed by admin), 5th fails with 409.
	batchRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/managed-seats", map[string]any{
		"usernames": []string{"u1", "u2", "u3", "u4"}, "ttl_hours": 48,
	}, adminCookies, orig)
	if batchRR.Code != http.StatusCreated {
		t.Fatalf("4 managed seats should fit in 4-seat quota: %d body=%s", batchRR.Code, batchRR.Body.String())
	}
	overRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/managed-seats", map[string]any{
		"usernames": []string{"u5"}, "ttl_hours": 48,
	}, adminCookies, orig)
	if overRR.Code != http.StatusConflict || !strings.Contains(overRR.Body.String(), "seat_limit_reached") {
		t.Fatalf("5th seat must fail with 409 seat_limit_reached, got %d body=%s", overRR.Code, overRR.Body.String())
	}
}

func TestV125_WebAuthnPasskeysES256EdDSARS256AndCloneDetect(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()
	orig := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}
	rpID := "nullpunkt.xenoo.dev"

	u, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "passkey@example.com", "PK User", now)
	h.srv.adminEmails["passkey@example.com"] = struct{}{} // Make policy-required to test last-factor 409.
	sessTok, _ := h.srv.store.CreateSession(context.Background(), u.ID, "web", webSessionTTL, now)
	cookies := []*http.Cookie{{Name: sessionCookieName, Value: sessTok}}

	// Generate real keys for ES256 (-7), EdDSA (-8), and RS256 (-257).
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)

	registerAndLogin := func(name string, credID []byte, coseKey []byte, signFn func(authData, clientData []byte) []byte) string {
		begRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/passkey/register/begin", map[string]any{}, cookies, orig)
		if begRR.Code != http.StatusOK {
			t.Fatalf("%s register/begin = %d body=%s", name, begRR.Code, begRR.Body.String())
		}
		var beg struct {
			ChallengeID string `json:"challenge_id"`
			PublicKey   struct {
				Challenge string `json:"challenge"`
			} `json:"publicKey"`
		}
		_ = json.Unmarshal(begRR.Body.Bytes(), &beg)

		clientData, _ := json.Marshal(map[string]string{
			"type":      "webauthn.create",
			"challenge": beg.PublicKey.Challenge,
			"origin":    "https://nullpunkt.xenoo.dev",
		})
		attObj := buildAttestationObject(rpID, 1, credID, coseKey)
		credIDB64 := base64.RawURLEncoding.EncodeToString(credID)

		finRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/passkey/register/finish", map[string]any{
			"challenge_id": beg.ChallengeID,
			"name":         name,
			"credential": map[string]any{
				"id": credIDB64, "rawId": credIDB64, "type": "public-key", "transports": []string{"usb"},
				"response": map[string]string{
					"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
					"attestationObject": attObj,
				},
			},
		}, cookies, orig)
		if finRR.Code != http.StatusOK {
			t.Fatalf("%s register/finish = %d body=%s", name, finRR.Code, finRR.Body.String())
		}
		var fin struct {
			Passkey struct {
				ID string `json:"id"`
			} `json:"passkey"`
		}
		_ = json.Unmarshal(finRR.Body.Bytes(), &fin)

		// Passwordless login assertion with signCount = 2.
		lbRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/passkey/login/begin", map[string]string{"identifier": "passkey@example.com"}, nil, orig)
		if lbRR.Code != http.StatusOK {
			t.Fatalf("%s login/begin = %d", name, lbRR.Code)
		}
		var lb struct {
			ChallengeID string `json:"challenge_id"`
			PublicKey   struct {
				Challenge string `json:"challenge"`
			} `json:"publicKey"`
		}
		_ = json.Unmarshal(lbRR.Body.Bytes(), &lb)

		getCD, _ := json.Marshal(map[string]string{
			"type":      "webauthn.get",
			"challenge": lb.PublicKey.Challenge,
			"origin":    "https://nullpunkt.xenoo.dev",
		})
		ad := buildAssertionAuthData(rpID, 2)
		sig := signFn(ad, getCD)

		lfRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/passkey/login/finish", map[string]any{
			"challenge_id": lb.ChallengeID,
			"credential": map[string]any{
				"id": credIDB64, "rawId": credIDB64, "type": "public-key",
				"response": map[string]string{
					"clientDataJSON":    base64.RawURLEncoding.EncodeToString(getCD),
					"authenticatorData": base64.RawURLEncoding.EncodeToString(ad),
					"signature":         base64.RawURLEncoding.EncodeToString(sig),
				},
			},
		}, nil, orig)
		if lfRR.Code != http.StatusOK || len(lfRR.Result().Cookies()) == 0 {
			t.Fatalf("%s login/finish = %d body=%s", name, lfRR.Code, lfRR.Body.String())
		}
		return fin.Passkey.ID
	}

	pkEC := registerAndLogin("YubiKey ES256", []byte("cred-es256-0001"), encodeCOSEES256(&ecKey.PublicKey), func(ad, cd []byte) []byte {
		ch := sha256.Sum256(cd)
		msg := append(append([]byte{}, ad...), ch[:]...)
		dig := sha256.Sum256(msg)
		sig, _ := ecdsa.SignASN1(rand.Reader, ecKey, dig[:])
		return sig
	})
	pkEd := registerAndLogin("YubiKey EdDSA", []byte("cred-eddsa-0002"), encodeCOSEEdDSA(edPub), func(ad, cd []byte) []byte {
		ch := sha256.Sum256(cd)
		msg := append(append([]byte{}, ad...), ch[:]...)
		return ed25519.Sign(edPriv, msg)
	})
	pkRSA := registerAndLogin("TPM RS256", []byte("cred-rs256-0003"), encodeCOSERS256(&rsaKey.PublicKey), func(ad, cd []byte) []byte {
		ch := sha256.Sum256(cd)
		msg := append(append([]byte{}, ad...), ch[:]...)
		dig := sha256.Sum256(msg)
		sig, _ := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, dig[:])
		return sig
	})

	// Anti-clone check: signCount <= stored (2) MUST fail with 401 cloned_authenticator_detected!
	lbRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/passkey/login/begin", map[string]string{"identifier": "passkey@example.com"}, nil, orig)
	var lb struct {
		ChallengeID string `json:"challenge_id"`
		PublicKey   struct {
			Challenge string `json:"challenge"`
		} `json:"publicKey"`
	}
	_ = json.Unmarshal(lbRR.Body.Bytes(), &lb)
	getCD, _ := json.Marshal(map[string]string{"type": "webauthn.get", "challenge": lb.PublicKey.Challenge, "origin": "https://nullpunkt.xenoo.dev"})
	clonedAD := buildAssertionAuthData(rpID, 2) // equal to previous signCount=2
	ch := sha256.Sum256(getCD)
	clonedSig := ed25519.Sign(edPriv, append(append([]byte{}, clonedAD...), ch[:]...))
	credEdB64 := base64.RawURLEncoding.EncodeToString([]byte("cred-eddsa-0002"))
	cloneRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/passkey/login/finish", map[string]any{
		"challenge_id": lb.ChallengeID,
		"credential": map[string]any{
			"id": credEdB64, "rawId": credEdB64, "type": "public-key",
			"response": map[string]string{
				"clientDataJSON":    base64.RawURLEncoding.EncodeToString(getCD),
				"authenticatorData": base64.RawURLEncoding.EncodeToString(clonedAD),
				"signature":         base64.RawURLEncoding.EncodeToString(clonedSig),
			},
		},
	}, nil, orig)
	if cloneRR.Code != http.StatusUnauthorized || !strings.Contains(cloneRR.Body.String(), "cloned_authenticator_detected") {
		t.Fatalf("cloned signCount must return 401 cloned_authenticator_detected, got %d body=%s", cloneRR.Code, cloneRR.Body.String())
	}

	// Delete 2 passkeys OK, deleting the LAST required passkey returns 409 cannot_remove_last_required_mfa.
	if rr := doWithCookies(h.srv, http.MethodDelete, "/api/v1/auth/passkey/"+pkEC, nil, cookies, orig); rr.Code != http.StatusOK {
		t.Fatalf("delete first passkey = %d", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodDelete, "/api/v1/auth/passkey/"+pkEd, nil, cookies, orig); rr.Code != http.StatusOK {
		t.Fatalf("delete second passkey = %d", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodDelete, "/api/v1/auth/passkey/"+pkRSA, nil, cookies, orig); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "cannot_remove_last_required_mfa") {
		t.Fatalf("delete last required passkey = %d body=%s", rr.Code, rr.Body.String())
	}
}

func TestV125_TOTPRecoveryAndMandatory2FAEnforcement(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()
	orig := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}

	admin, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "super@xenoo.dev", "Super", now)
	h.srv.adminEmails["super@xenoo.dev"] = struct{}{}
	sess1, _ := h.srv.store.CreateSession(context.Background(), admin.ID, "web", webSessionTTL, now)
	c1 := []*http.Cookie{{Name: sessionCookieName, Value: sess1}}

	// Without 2FA enrolled: /admin/users -> 403 mfa_enrollment_required.
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/users", nil, c1, nil); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "mfa_enrollment_required") {
		t.Fatalf("unenrolled super-admin /admin/users = %d body=%s", rr.Code, rr.Body.String())
	}

	// Setup & confirm TOTP -> receives 10 recovery codes and session becomes MFA-verified.
	setupRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/totp/setup", map[string]any{}, c1, orig)
	if setupRR.Code != http.StatusOK {
		t.Fatalf("totp setup = %d body=%s", setupRR.Code, setupRR.Body.String())
	}
	var setupResp struct {
		Secret     string `json:"secret"`
		OtpAuthURI string `json:"otpauth_uri"`
	}
	_ = json.Unmarshal(setupRR.Body.Bytes(), &setupResp)
	if setupResp.Secret == "" || !strings.HasPrefix(setupResp.OtpAuthURI, "otpauth://totp/") {
		t.Fatalf("invalid totp setup resp: %+v", setupResp)
	}

	code0, _ := computeTOTPCode(setupResp.Secret, now.Unix()/totpPeriodSeconds)
	confRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/totp/confirm", map[string]string{"code": code0}, c1, orig)
	if confRR.Code != http.StatusOK {
		t.Fatalf("totp confirm = %d body=%s", confRR.Code, confRR.Body.String())
	}
	var confResp struct {
		TOTPEnabled   bool     `json:"totp_enabled"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(confRR.Body.Bytes(), &confResp)
	if !confResp.TOTPEnabled || len(confResp.RecoveryCodes) != 10 {
		t.Fatalf("expected totp_enabled + 10 recovery codes, got %+v", confResp)
	}

	// Now /admin/users succeeds!
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/users", nil, c1, nil); rr.Code != http.StatusOK {
		t.Fatalf("enrolled+verified super-admin /admin/users = %d", rr.Code)
	}

	// Removing TOTP as last factor fails with 409.
	if rr := doWithCookies(h.srv, http.MethodDelete, "/api/v1/auth/totp", nil, c1, orig); rr.Code != http.StatusConflict {
		t.Fatalf("delete last required totp = %d, want 409", rr.Code)
	}

	// New unverified session -> mfa_pending blocks /admin/users and hides secrets in /me.
	sess2, _ := h.srv.store.CreateSession(context.Background(), admin.ID, "web", webSessionTTL, now)
	c2 := []*http.Cookie{{Name: sessionCookieName, Value: sess2}}
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/users", nil, c2, nil); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "mfa_verification_required") {
		t.Fatalf("mfa_pending /admin/users = %d body=%s", rr.Code, rr.Body.String())
	}
	mePending := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, c2, nil)
	if !strings.Contains(mePending.Body.String(), `"mfa_pending":true`) || !strings.Contains(mePending.Body.String(), `"organization":null`) {
		t.Fatalf("mfa_pending /me leaked data: %s", mePending.Body.String())
	}

	// Replay of already-used TOTP step fails with 401 totp_code_already_used.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/totp/verify", map[string]string{"code": code0}, c2, orig); rr.Code != http.StatusUnauthorized {
		t.Fatalf("replayed totp step = %d, want 401", rr.Code)
	}

	// Advance +30s -> fresh TOTP verifies session!
	tNext := h.clock.Advance(30 * time.Second)
	code1, _ := computeTOTPCode(setupResp.Secret, tNext.Unix()/totpPeriodSeconds)
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/totp/verify", map[string]string{"code": code1}, c2, orig); rr.Code != http.StatusOK {
		t.Fatalf("fresh totp verify = %d body=%s", rr.Code, rr.Body.String())
	}
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/users", nil, c2, nil); rr.Code != http.StatusOK {
		t.Fatalf("post-totp /admin/users = %d", rr.Code)
	}

	// Third session verified via single-use recovery code.
	sess3, _ := h.srv.store.CreateSession(context.Background(), admin.ID, "web", webSessionTTL, tNext)
	c3 := []*http.Cookie{{Name: sessionCookieName, Value: sess3}}
	recRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/recovery/verify", map[string]string{"code": confResp.RecoveryCodes[0]}, c3, orig)
	if recRR.Code != http.StatusOK || !strings.Contains(recRR.Body.String(), `"recovery_codes_remaining":9`) {
		t.Fatalf("recovery verify = %d body=%s", recRR.Code, recRR.Body.String())
	}
	// Replay of same recovery code fails with 401.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/recovery/verify", map[string]string{"code": confResp.RecoveryCodes[0]}, c3, orig); rr.Code != http.StatusUnauthorized {
		t.Fatalf("replayed recovery code = %d, want 401", rr.Code)
	}
	// Regenerate recovery codes returns 10 fresh codes.
	regenRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/recovery/regenerate", map[string]any{}, c3, orig)
	if regenRR.Code != http.StatusOK {
		t.Fatalf("recovery regenerate = %d body=%s", regenRR.Code, regenRR.Body.String())
	}
}

func TestV125_ManagedSeatsBlindApprovalResetAccessAndImmutableSlug(t *testing.T) {
	h, cm := newAccountHarness(t)
	now := h.clock.Now()
	orig := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}

	// Defense-in-depth: BrevoMailer refuses recipient without '@'.
	bm := NewBrevoMailer("", "", "", true, nil)
	if err := bm.Send(context.Background(), MailMessage{ToEmail: "airbus:karl.mueller", Subject: "No"}); err == nil {
		t.Fatal("BrevoMailer must refuse non-email handle recipient")
	}

	admin, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "it@airbus.de", "IT Admin", now)
	_ = h.srv.store.EnableTOTP(context.Background(), admin.ID, "JBSWY3DPEHPK3PXP", now.Unix()/totpPeriodSeconds, now)
	adminSess, _ := h.srv.store.CreateSessionWithMFA(context.Background(), admin.ID, "web", webSessionTTL, "totp", now)
	adminCookies := []*http.Cookie{{Name: sessionCookieName, Value: adminSess}}

	_, err := h.srv.store.UpsertEnterpriseOrganization(context.Background(), "", admin.ID, "sub_airbus", now.Add(30*24*time.Hour).Format(time.RFC3339), "active", 10, now)
	if err != nil {
		t.Fatalf("upsert org: %v", err)
	}

	// Set org slug to "airbus", require_2fa=true, blind_approval=true.
	req2FA, blind := true, true
	setRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/settings", map[string]any{
		"name": "Airbus Helicopters", "slug": "airbus", "require_2fa": req2FA, "blind_approval": blind,
	}, adminCookies, orig)
	if setRR.Code != http.StatusOK || !strings.Contains(setRR.Body.String(), `"slug":"airbus"`) {
		t.Fatalf("org settings = %d body=%s", setRR.Code, setRR.Body.String())
	}
	// Attempting to change immutable custom slug returns 409 org_slug_immutable.
	immRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/settings", map[string]any{"slug": "boeing"}, adminCookies, orig)
	if immRR.Code != http.StatusConflict || !strings.Contains(immRR.Body.String(), "org_slug_immutable") {
		t.Fatalf("slug change = %d body=%s, want 409 org_slug_immutable", immRR.Code, immRR.Body.String())
	}

	// Provision 2 managed seats (zero emails sent).
	batchRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/managed-seats", map[string]any{
		"usernames": []string{"karl.mueller", "anna.schmidt"}, "ttl_hours": 48,
	}, adminCookies, orig)
	if batchRR.Code != http.StatusCreated {
		t.Fatalf("batch managed seats = %d body=%s", batchRR.Code, batchRR.Body.String())
	}
	if _, sent := cm.Last(); sent {
		t.Fatal("managed seat creation must send ZERO emails")
	}
	var batchResp struct {
		Seats []ManagedSeatCreated `json:"seats"`
	}
	_ = json.Unmarshal(batchRR.Body.Bytes(), &batchResp)
	karlSeat := batchResp.Seats[0]
	annaSeat := batchResp.Seats[1]
	if karlSeat.LoginHandle != "airbus:karl.mueller" || !strings.Contains(karlSeat.SetupURL, "#setup="+karlSeat.SetupToken) {
		t.Fatalf("unexpected managed seat: %+v", karlSeat)
	}

	// Link != Login: setup/inspect returns metadata and sets ZERO cookies.
	insRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/setup/inspect", map[string]string{"token": karlSeat.SetupToken}, nil, orig)
	if insRR.Code != http.StatusOK || len(insRR.Result().Cookies()) != 0 || !strings.Contains(insRR.Body.String(), `"blind_approval":true`) {
		t.Fatalf("setup/inspect = %d cookies=%d body=%s", insRR.Code, len(insRR.Result().Cookies()), insRR.Body.String())
	}

	// Short password rejected with 400 password_too_short.
	shortRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/setup/activate", map[string]string{
		"token": karlSeat.SetupToken, "password": "short", "name": "Karl",
	}, nil, orig)
	if shortRR.Code != http.StatusBadRequest || !strings.Contains(shortRR.Body.String(), "password_too_short") {
		t.Fatalf("short password = %d body=%s", shortRR.Code, shortRR.Body.String())
	}

	// Activate karl & anna with blind_approval=true -> status=pending_approval, ZERO session cookie!
	actKarl := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/setup/activate", map[string]string{
		"token": karlSeat.SetupToken, "password": "KarlSecurePassword!2026", "name": "Karl Mueller",
	}, nil, orig)
	if actKarl.Code != http.StatusOK || len(actKarl.Result().Cookies()) != 0 || !strings.Contains(actKarl.Body.String(), `"status":"pending_approval"`) {
		t.Fatalf("blind activate karl = %d cookies=%d body=%s", actKarl.Code, len(actKarl.Result().Cookies()), actKarl.Body.String())
	}
	// Replay of single-use setup token fails with 401.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/setup/activate", map[string]string{
		"token": karlSeat.SetupToken, "password": "KarlSecurePassword!2026",
	}, nil, orig); rr.Code != http.StatusUnauthorized {
		t.Fatalf("replayed setup token = %d, want 401", rr.Code)
	}
	_ = doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/setup/activate", map[string]string{
		"token": annaSeat.SetupToken, "password": "AnnaSecurePassword!2026", "name": "Anna Schmidt",
	}, nil, orig)

	// Handle login while pending_approval -> 403 seat_pending_approval; wrong password -> 401.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/handle-login", map[string]string{
		"handle": "airbus:karl.mueller", "password": "WrongPassword123!",
	}, nil, orig); rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d, want 401", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/handle-login", map[string]string{
		"handle": "airbus:karl.mueller", "password": "KarlSecurePassword!2026",
	}, nil, orig); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "seat_pending_approval") {
		t.Fatalf("pending_approval login = %d body=%s", rr.Code, rr.Body.String())
	}

	// Admin approves karl individually, then approve-all approves anna.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/seats/"+karlSeat.ID+"/approve", nil, adminCookies, orig); rr.Code != http.StatusOK {
		t.Fatalf("approve karl = %d body=%s", rr.Code, rr.Body.String())
	}
	appAll := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/seats/approve-all", nil, adminCookies, orig)
	if appAll.Code != http.StatusOK || !strings.Contains(appAll.Body.String(), `"approved_count":1`) {
		t.Fatalf("approve-all = %d body=%s", appAll.Code, appAll.Body.String())
	}

	// Karl logs in -> 200 with mfa_enrollment_required=true (org require_2fa=true).
	loginRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/handle-login", map[string]string{
		"handle": "airbus:karl.mueller", "password": "KarlSecurePassword!2026",
	}, nil, orig)
	if loginRR.Code != http.StatusOK || !strings.Contains(loginRR.Body.String(), `"mfa_enrollment_required":true`) {
		t.Fatalf("karl handle-login = %d body=%s", loginRR.Code, loginRR.Body.String())
	}
	karlCookies := loginRR.Result().Cookies()

	// Desktop authorize AND trial/start blocked until Karl enrolls 2FA.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/trial/start", map[string]string{"tier": "trial_pro"}, karlCookies, orig); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "mfa_enrollment_required") {
		t.Fatalf("karl trial/start before 2FA = %d body=%s", rr.Code, rr.Body.String())
	}
	// Cross-origin Login CSRF must be rejected on handle-login, setup/activate, and passkey/login/finish.
	evilOrig := map[string]string{"Origin": "https://evil.example"}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/handle-login", map[string]string{"handle": "airbus:karl.mueller", "password": "x"}, nil, evilOrig); rr.Code != http.StatusForbidden {
		t.Fatalf("cross-origin handle-login = %d, want 403", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/setup/activate", map[string]string{"token": "x", "password": "LongEnoughPassword!"}, nil, evilOrig); rr.Code != http.StatusForbidden {
		t.Fatalf("cross-origin setup/activate = %d, want 403", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/passkey/login/finish", map[string]string{"challenge_id": "x"}, nil, evilOrig); rr.Code != http.StatusForbidden {
		t.Fatalf("cross-origin passkey/login/finish = %d, want 403", rr.Code)
	}
	verifier := "karl_pkce_verifier_0123456789abcdef_0123456789abcdef"
	vSum := sha256.Sum256([]byte(verifier))
	chal := base64.RawURLEncoding.EncodeToString(vSum[:])
	redir := "http://127.0.0.1:41234/callback"
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/authorize", map[string]string{
		"code_challenge": chal, "code_challenge_method": "S256", "redirect_uri": redir,
	}, karlCookies, orig); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "mfa_enrollment_required") {
		t.Fatalf("karl desktop authorize before 2FA = %d body=%s", rr.Code, rr.Body.String())
	}

	// Karl enrolls TOTP -> desktop authorize + exchange mints Enterprise .nplic!
	tsRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/totp/setup", map[string]any{}, karlCookies, orig)
	var ts struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(tsRR.Body.Bytes(), &ts)
	kCode, _ := computeTOTPCode(ts.Secret, now.Unix()/totpPeriodSeconds)
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/totp/confirm", map[string]string{"code": kCode}, karlCookies, orig); rr.Code != http.StatusOK {
		t.Fatalf("karl totp confirm = %d body=%s", rr.Code, rr.Body.String())
	}

	authRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/authorize", map[string]string{
		"code_challenge": chal, "code_challenge_method": "S256", "redirect_uri": redir,
	}, karlCookies, orig)
	if authRR.Code != http.StatusOK {
		t.Fatalf("karl desktop authorize after 2FA = %d body=%s", authRR.Code, authRR.Body.String())
	}
	var authResp struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(authRR.Body.Bytes(), &authResp)
	exRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/exchange", map[string]string{
		"code": authResp.Code, "code_verifier": verifier, "redirect_uri": redir,
	}, nil, nil)
	if exRR.Code != http.StatusOK {
		t.Fatalf("karl desktop exchange = %d body=%s", exRR.Code, exRR.Body.String())
	}
	var exResp struct {
		LicenseNplic string `json:"license_nplic"`
		RefreshToken string `json:"refresh_token"`
		Tier         string `json:"tier"`
	}
	_ = json.Unmarshal(exRR.Body.Bytes(), &exResp)
	st := license.VerifyBytes([]byte(exResp.LicenseNplic), license.VerifyOptions{Now: now, BuildTime: now, Keyring: h.keyring})
	if st.Code != license.CodeOK || exResp.Tier != license.TierEnterprise {
		t.Fatalf("karl enterprise .nplic verify failed: %+v", st)
	}

	// Admin resets Karl's access -> revokes all web & desktop sessions, clears password & MFA, returns fresh setup link!
	resetRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/seats/"+karlSeat.ID+"/reset-access", map[string]any{
		"ttl_hours": 24, "reset_mfa": true,
	}, adminCookies, orig)
	if resetRR.Code != http.StatusOK || !strings.Contains(resetRR.Body.String(), `"status":"pending_setup"`) {
		t.Fatalf("reset-access = %d body=%s", resetRR.Code, resetRR.Body.String())
	}
	// Old web session and desktop refresh token are immediately revoked (401)!
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, karlCookies, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("karl old web session after reset = %d, want 401", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil, map[string]string{"Authorization": "Bearer " + exResp.RefreshToken}); rr.Code != http.StatusUnauthorized {
		t.Fatalf("karl old desktop refresh after reset = %d, want 401", rr.Code)
	}

	// Email seats must NOT be reset via managed-seat reset-access (returns 404).
	emailUser, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "eng@airbus.de", "Eng", now)
	_ = emailUser
	addEmailRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/seats", map[string]string{"email": "eng@airbus.de"}, adminCookies, orig)
	if addEmailRR.Code != http.StatusCreated {
		t.Fatalf("add email seat = %d body=%s", addEmailRR.Code, addEmailRR.Body.String())
	}
	var emailSeat OrgSeat
	_ = json.Unmarshal(addEmailRR.Body.Bytes(), &emailSeat)
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/seats/"+emailSeat.ID+"/reset-access", map[string]any{}, adminCookies, orig); rr.Code != http.StatusNotFound {
		t.Fatalf("reset-access on email seat = %d, want 404 (body=%s)", rr.Code, rr.Body.String())
	}
}
