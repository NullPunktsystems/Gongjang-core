package license_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

type testKeyFixture struct {
	onlinePub   ed25519.PublicKey
	onlinePriv  ed25519.PrivateKey
	masterPub   ed25519.PublicKey
	masterPriv  ed25519.PrivateKey
	keyring     license.Keyring
	baseBuild   time.Time
	baseIssued  time.Time
	baseCheckAt time.Time
}

func newTestFixture(t *testing.T) testKeyFixture {
	t.Helper()
	onPub, onPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate online key: %v", err)
	}
	maPub, maPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate master key: %v", err)
	}
	kr := license.Keyring{
		license.DefaultOnlineProKID: {
			KID:      license.DefaultOnlineProKID,
			PubKey:   onPub,
			KeyClass: license.KeyClassOnlinePro,
		},
		license.DefaultOfflineMasterKID: {
			KID:      license.DefaultOfflineMasterKID,
			PubKey:   maPub,
			KeyClass: license.KeyClassOfflineMaster,
		},
	}
	build := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	issued := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	return testKeyFixture{
		onlinePub:   onPub,
		onlinePriv:  onPriv,
		masterPub:   maPub,
		masterPriv:  maPriv,
		keyring:     kr,
		baseBuild:   build,
		baseIssued:  issued,
		baseCheckAt: issued.Add(2 * time.Hour),
	}
}

func strPtr(s string) *string { return &s }

func TestSignAndVerifyValidTiers(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)

	// 1. Online Pro Key A valid single-seat Pro license.
	proPayload := license.Payload{
		LicenseID:     "lic_pro_001",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      fx.baseIssued.Format(time.RFC3339),
		ValidUntil:    fx.baseIssued.Add(35 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: false,
	}
	rawPro, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, proPayload)
	if err != nil {
		t.Fatalf("Sign Pro: %v", err)
	}
	st := license.VerifyBytes(rawPro, license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	})
	if st.Code != license.CodeOK || !st.Valid || !st.Unlocked || st.PerpetualFallback {
		t.Fatalf("unexpected Pro status: %+v", st)
	}
	if st.KID != license.DefaultOnlineProKID || st.KeyClass != license.KeyClassOnlinePro {
		t.Fatalf("unexpected Pro key metadata: kid=%q class=%q", st.KID, st.KeyClass)
	}
	if st.Payload == nil || st.Payload.LicenseID != "lic_pro_001" {
		t.Fatalf("unexpected payload: %+v", st.Payload)
	}

	// 2. Offline Master Key B valid multi-year 25-seat server-enabled Enterprise license.
	entPayload := license.Payload{
		LicenseID:             "lic_ent_airbus_001",
		Tier:                  license.TierEnterprise,
		Seats:                 25,
		IssuedAt:              fx.baseIssued.Format(time.RFC3339),
		ValidUntil:            fx.baseIssued.Add(1095 * 24 * time.Hour).Format(time.RFC3339),
		PerpetualMaxBuildDate: strPtr(fx.baseIssued.Add(1095 * 24 * time.Hour).Format(time.RFC3339)),
		ServerEnabled:         true,
	}
	rawEnt, err := license.Sign(fx.masterPriv, license.DefaultOfflineMasterKID, entPayload)
	if err != nil {
		t.Fatalf("Sign Enterprise: %v", err)
	}
	stEnt := license.VerifyBytes(rawEnt, license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	})
	if !stEnt.Valid || !bytes.Equal(fx.keyring[license.DefaultOfflineMasterKID].PubKey, fx.masterPub) {
		t.Fatalf("unexpected master keyring state")
	}
	if stEnt.Code != license.CodeOK || !stEnt.Unlocked {
		t.Fatalf("unexpected Enterprise status: %+v", stEnt)
	}
}

func TestWindowsCRLFAndUTF8BOMAndRawByteVerification(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)

	payload := license.Payload{
		LicenseID:  "lic_win_bom",
		Tier:       license.TierPro,
		Seats:      1,
		IssuedAt:   fx.baseIssued.Format(time.RFC3339),
		ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	}
	raw, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, payload)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	// Wrap with UTF-8 BOM, convert LF -> CRLF, and surround with trailing CRLF/tabs.
	crlfWithBOM := append([]byte("\xEF\xBB\xBF"), bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n"))...)
	crlfWithBOM = append(crlfWithBOM, "\r\n\t  \r\n"...)

	st := license.VerifyBytes(crlfWithBOM, license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	})
	if st.Code != license.CodeOK || !st.Valid {
		t.Fatalf("expected CRLF+BOM .nplic to verify CodeOK, got %+v", st)
	}

	// Craft a payload JSON with non-struct key order and extra internal whitespace to
	// prove VerifyBytes verifies exact raw kid+"."+payload_b64 WITHOUT re-marshaling Payload!
	customPayloadJSON := []byte(`{ "server_enabled" : false , "seats" : 1 , "valid_until" : "` +
		fx.baseIssued.Add(30*24*time.Hour).Format(time.RFC3339) + `" , "issued_at" : "` +
		fx.baseIssued.Format(time.RFC3339) + `" , "tier" : "pro" , "license_id" : "lic_raw_order" , "perpetual_max_build_date" : null }`)
	payloadB64 := base64.RawURLEncoding.EncodeToString(customPayloadJSON)
	sig := ed25519.Sign(fx.onlinePriv, []byte(license.DefaultOnlineProKID+"."+payloadB64))
	customEnv, err := json.Marshal(license.File{
		KID:        license.DefaultOnlineProKID,
		PayloadB64: payloadB64,
		SigB64:     base64.RawURLEncoding.EncodeToString(sig),
	})
	if err != nil {
		t.Fatalf("marshal custom env: %v", err)
	}

	stCustom := license.VerifyBytes(customEnv, license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	})
	if stCustom.Code != license.CodeOK || !stCustom.Valid || stCustom.Payload.LicenseID != "lic_raw_order" {
		t.Fatalf("raw-byte JWS verification failed on custom JSON field order: %+v", stCustom)
	}
}

func TestClockSkewAndClockBeforeBuild(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)

	raw, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:  "lic_skew",
		Tier:       license.TierPro,
		Seats:      1,
		IssuedAt:   fx.baseIssued.Format(time.RFC3339),
		ValidUntil: fx.baseIssued.Add(35 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	// -10m local clock lag behind online server issued_at MUST be accepted.
	stSkew10m := license.VerifyBytes(raw, license.VerifyOptions{
		Now:       fx.baseIssued.Add(-10 * time.Minute),
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	})
	if stSkew10m.Code != license.CodeOK || !stSkew10m.Valid {
		t.Fatalf("-10m clock skew rejected: %+v", stSkew10m)
	}

	// > 24h clock rollback behind issued_at MUST return ERR_CLOCK_BEFORE_BUILD.
	stSkew25h := license.VerifyBytes(raw, license.VerifyOptions{
		Now:       fx.baseIssued.Add(-25 * time.Hour),
		BuildTime: fx.baseBuild.Add(-60 * 24 * time.Hour),
		Keyring:   fx.keyring,
	})
	if stSkew25h.Code != license.CodeClockBeforeBuild || stSkew25h.Valid {
		t.Fatalf("expected ERR_CLOCK_BEFORE_BUILD on -25h skew, got %+v", stSkew25h)
	}

	// Clock set earlier than binary BuildTime MUST return ERR_CLOCK_BEFORE_BUILD.
	stBeforeBuild := license.VerifyBytes(raw, license.VerifyOptions{
		Now:       fx.baseBuild.Add(-1 * time.Minute),
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	})
	if stBeforeBuild.Code != license.CodeClockBeforeBuild || stBeforeBuild.Valid {
		t.Fatalf("expected ERR_CLOCK_BEFORE_BUILD when now < buildTime, got %+v", stBeforeBuild)
	}
}

func TestTamperedPayloadSignatureAndCorruptFilesRejected(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)

	raw, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:  "lic_tamper",
		Tier:       license.TierPro,
		Seats:      1,
		IssuedAt:   fx.baseIssued.Format(time.RFC3339),
		ValidUntil: fx.baseIssued.Add(35 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	opts := license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	}

	var orig license.File
	if err := json.Unmarshal(raw, &orig); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// 1. Tamper payload_b64 (escalate seats to 50 while keeping original signature).
	forgedPayload, _ := json.Marshal(license.Payload{
		LicenseID:  "lic_tamper",
		Tier:       license.TierEnterprise,
		Seats:      50,
		IssuedAt:   fx.baseIssued.Format(time.RFC3339),
		ValidUntil: fx.baseIssued.Add(3650 * 24 * time.Hour).Format(time.RFC3339),
	})
	tamperedPayloadEnv, _ := json.Marshal(license.File{
		KID:        orig.KID,
		PayloadB64: base64.RawURLEncoding.EncodeToString(forgedPayload),
		SigB64:     orig.SigB64,
	})
	if st := license.VerifyBytes(tamperedPayloadEnv, opts); st.Code != license.CodeBadSignature || st.Valid || st.Payload != nil {
		t.Fatalf("tampered payload must return ERR_BAD_SIGNATURE with nil Payload, got %+v", st)
	}

	// 2. Tamper sig_b64 by flipping one character.
	sigBytes := []byte(orig.SigB64)
	if sigBytes[0] == 'A' {
		sigBytes[0] = 'B'
	} else {
		sigBytes[0] = 'A'
	}
	tamperedSigEnv, _ := json.Marshal(license.File{
		KID:        orig.KID,
		PayloadB64: orig.PayloadB64,
		SigB64:     string(sigBytes),
	})
	if st := license.VerifyBytes(tamperedSigEnv, opts); st.Code != license.CodeBadSignature || st.Valid {
		t.Fatalf("tampered signature must return ERR_BAD_SIGNATURE, got %+v", st)
	}

	// 3. Swap KID from pro-online-2026-v1 to master-offline-2026-v1 without re-signing.
	swappedKIDEnv, _ := json.Marshal(license.File{
		KID:        license.DefaultOfflineMasterKID,
		PayloadB64: orig.PayloadB64,
		SigB64:     orig.SigB64,
	})
	if st := license.VerifyBytes(swappedKIDEnv, opts); st.Code != license.CodeBadSignature || st.Valid {
		t.Fatalf("swapped KID must return ERR_BAD_SIGNATURE, got %+v", st)
	}

	// 4. Verify against built-in static DefaultKeyring rejects untrusted test keypair.
	if st := license.VerifyBytes(raw, license.VerifyOptions{Now: fx.baseCheckAt, BuildTime: fx.baseBuild}); st.Code != license.CodeBadSignature {
		t.Fatalf("DefaultKeyring must reject unknown private key signature, got %+v", st)
	}

	// 5. Corrupt inputs return ERR_CORRUPT_FILE.
	for _, bad := range [][]byte{nil, []byte("   "), []byte("{not-json"), []byte(`{"kid":"x"}`)} {
		if st := license.VerifyBytes(bad, opts); st.Code != license.CodeCorruptFile || st.Valid {
			t.Fatalf("corrupt input %q returned %+v, want ERR_CORRUPT_FILE", string(bad), st)
		}
	}
}

func TestBlastRadiusKeyScopeEnforcement(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)

	opts := license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	}

	cases := []struct {
		name    string
		payload license.Payload
	}{
		{
			name: "online_pro_attempting_enterprise_tier",
			payload: license.Payload{
				LicenseID:  "lic_scope_ent",
				Tier:       license.TierEnterprise,
				Seats:      1,
				IssuedAt:   fx.baseIssued.Format(time.RFC3339),
				ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			},
		},
		{
			name: "online_pro_attempting_eval_ent_tier",
			payload: license.Payload{
				LicenseID:  "lic_scope_eval_ent",
				Tier:       license.TierEvalEnt,
				Seats:      1,
				IssuedAt:   fx.baseIssued.Format(time.RFC3339),
				ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			},
		},
		{
			name: "online_pro_attempting_4_seats",
			payload: license.Payload{
				LicenseID:  "lic_scope_seats4",
				Tier:       license.TierPro,
				Seats:      4,
				IssuedAt:   fx.baseIssued.Format(time.RFC3339),
				ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			},
		},
		{
			name: "online_pro_attempting_zero_seats",
			payload: license.Payload{
				LicenseID:  "lic_scope_seats0",
				Tier:       license.TierPro,
				Seats:      0,
				IssuedAt:   fx.baseIssued.Format(time.RFC3339),
				ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			},
		},
		{
			name: "online_pro_attempting_server_enabled",
			payload: license.Payload{
				LicenseID:     "lic_scope_server",
				Tier:          license.TierPro,
				Seats:         1,
				IssuedAt:      fx.baseIssued.Format(time.RFC3339),
				ValidUntil:    fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
				ServerEnabled: true,
			},
		},
		{
			name: "online_pro_attempting_400_days",
			payload: license.Payload{
				LicenseID:  "lic_scope_400d",
				Tier:       license.TierPro,
				Seats:      1,
				IssuedAt:   fx.baseIssued.Format(time.RFC3339),
				ValidUntil: fx.baseIssued.Add(400 * 24 * time.Hour).Format(time.RFC3339),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, tc.payload)
			if err != nil {
				t.Fatalf("Sign: %v", err)
			}
			st := license.VerifyBytes(raw, opts)
			if st.Code != license.CodeKeyScopeViolation || st.Valid || st.Unlocked {
				t.Fatalf("expected ERR_KEY_SCOPE_VIOLATION, got %+v", st)
			}
		})
	}

	// Verify MinEpoch rotation floor rejects licenses issued prior to MinEpoch.
	rotatedKR := license.Keyring{
		license.DefaultOnlineProKID: {
			KID:      license.DefaultOnlineProKID,
			PubKey:   fx.onlinePub,
			KeyClass: license.KeyClassOnlinePro,
			MinEpoch: fx.baseIssued.Add(24 * time.Hour).Unix(),
		},
	}
	validPro, _ := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:  "lic_pre_epoch",
		Tier:       license.TierPro,
		Seats:      1,
		IssuedAt:   fx.baseIssued.Format(time.RFC3339),
		ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	})
	if st := license.VerifyBytes(validPro, license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   rotatedKR,
	}); st.Code != license.CodeKeyScopeViolation {
		t.Fatalf("expected MinEpoch violation -> ERR_KEY_SCOPE_VIOLATION, got %+v", st)
	}
}

func TestTimeTravelMonth11ToMonth12PerpetualFallback(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)

	// Month 11: paid_months_total == 11 -> perpetual_max_build_date is nil.
	m11Issued := time.Date(2027, 11, 1, 0, 0, 0, 0, time.UTC)
	m11ValidUntil := m11Issued.Add(35 * 24 * time.Hour)
	rawM11, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:             "lic_loyalty_m11",
		Tier:                  license.TierPro,
		Seats:                 1,
		IssuedAt:              m11Issued.Format(time.RFC3339),
		ValidUntil:            m11ValidUntil.Format(time.RFC3339),
		PerpetualMaxBuildDate: nil,
	})
	if err != nil {
		t.Fatalf("Sign month 11: %v", err)
	}

	// After cancellation at month 11, once valid_until passes -> ERR_EXPIRED.
	afterCancel := time.Date(2028, 6, 1, 0, 0, 0, 0, time.UTC)
	stM11Expired := license.VerifyBytes(rawM11, license.VerifyOptions{
		Now:       afterCancel,
		BuildTime: time.Date(2027, 10, 15, 0, 0, 0, 0, time.UTC),
		Keyring:   fx.keyring,
	})
	if stM11Expired.Code != license.CodeExpired || stM11Expired.Valid || stM11Expired.PerpetualFallback {
		t.Fatalf("month 11 expired license must return ERR_EXPIRED, got %+v", stM11Expired)
	}

	// Month 12: paid_months_total == 12 -> perpetual_max_build_date unlocked!
	m12Issued := time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)
	m12ValidUntil := m12Issued.Add(35 * 24 * time.Hour) // 2028-01-05T00:00:00Z
	perpetualCutoff := m12ValidUntil.Format(time.RFC3339)
	rawM12, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:             "lic_loyalty_m12",
		Tier:                  license.TierPro,
		Seats:                 1,
		IssuedAt:              m12Issued.Format(time.RFC3339),
		ValidUntil:            m12ValidUntil.Format(time.RFC3339),
		PerpetualMaxBuildDate: &perpetualCutoff,
	})
	if err != nil {
		t.Fatalf("Sign month 12: %v", err)
	}

	// Years later (2030), running a binary built BEFORE or AT perpetual_max_build_date -> CodeOK + PerpetualFallback=true!
	yearsLater := time.Date(2030, 3, 15, 0, 0, 0, 0, time.UTC)
	olderBinaryBuild := time.Date(2027, 12, 20, 0, 0, 0, 0, time.UTC)
	stPerpOK := license.VerifyBytes(rawM12, license.VerifyOptions{
		Now:       yearsLater,
		BuildTime: olderBinaryBuild,
		Keyring:   fx.keyring,
	})
	if stPerpOK.Code != license.CodeOK || !stPerpOK.Valid || !stPerpOK.Unlocked || !stPerpOK.PerpetualFallback {
		t.Fatalf("expected month 12 perpetual fallback CodeOK on older build, got %+v", stPerpOK)
	}

	// Newer binary built AFTER perpetual_max_build_date -> ERR_BUILD_NEWER_THAN_PERPETUAL!
	newerBinaryBuild := time.Date(2028, 2, 1, 0, 0, 0, 0, time.UTC)
	stNewerBuild := license.VerifyBytes(rawM12, license.VerifyOptions{
		Now:       yearsLater,
		BuildTime: newerBinaryBuild,
		Keyring:   fx.keyring,
	})
	if stNewerBuild.Code != license.CodeBuildNewerThanPerpetual || stNewerBuild.Valid || stNewerBuild.Unlocked {
		t.Fatalf("expected ERR_BUILD_NEWER_THAN_PERPETUAL on newer build, got %+v", stNewerBuild)
	}
}

func TestBuildTimestampLinkVarHelpers(t *testing.T) {
	// Not parallel because this mutates package-level BuildTimestamp.
	orig := license.BuildTimestamp
	t.Cleanup(func() { license.BuildTimestamp = orig })

	license.BuildTimestamp = ""
	if err := license.RequireBuildTimestamp(); !errors.Is(err, license.ErrMissingBuildTimestamp) {
		t.Fatalf("RequireBuildTimestamp() when unset = %v, want ErrMissingBuildTimestamp", err)
	}
	bt, err := license.EffectiveBuildTime()
	if err != nil || !bt.Equal(time.Unix(0, 0).UTC()) {
		t.Fatalf("EffectiveBuildTime() when unset = (%v, %v), want Unix epoch", bt, err)
	}

	license.BuildTimestamp = "2026-12-12T09:30:00Z"
	if err := license.RequireBuildTimestamp(); err != nil {
		t.Fatalf("RequireBuildTimestamp() on valid RFC3339: %v", err)
	}
	bt, err = license.EffectiveBuildTime()
	if err != nil || !bt.Equal(time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)) {
		t.Fatalf("EffectiveBuildTime() = (%v, %v)", bt, err)
	}

	license.BuildTimestamp = "not-a-timestamp"
	if err := license.RequireBuildTimestamp(); err == nil {
		t.Fatal("expected RequireBuildTimestamp() error on invalid timestamp")
	}
}

func TestDiscoverPrecedenceOrder(t *testing.T) {
	// Uses t.Setenv (non-parallel).
	fx := newTestFixture(t)
	tmp := t.TempDir()
	xdgRoot := filepath.Join(tmp, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdgRoot)
	t.Setenv(license.EnvLicenseVar, "")

	opts := license.VerifyOptions{
		Now:       fx.baseCheckAt,
		BuildTime: fx.baseBuild,
		Keyring:   fx.keyring,
	}

	makeSigned := func(id string) []byte {
		b, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
			LicenseID:  id,
			Tier:       license.TierPro,
			Seats:      1,
			IssuedAt:   fx.baseIssued.Format(time.RFC3339),
			ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
		})
		if err != nil {
			t.Fatalf("Sign %s: %v", id, err)
		}
		return b
	}

	// 0. Nothing present -> ERR_NO_LICENSE.
	if st := license.Discover("", opts); st.Code != license.CodeNoLicense || st.Valid {
		t.Fatalf("expected ERR_NO_LICENSE when unconfigured, got %+v", st)
	}

	// 1. Write XDG default license (~/.config/nullpunkt/license.nplic).
	xdgPath, err := license.DefaultLicensePath()
	if err != nil {
		t.Fatalf("DefaultLicensePath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(xdgPath), 0o700); err != nil {
		t.Fatalf("mkdir xdg: %v", err)
	}
	if err := os.WriteFile(xdgPath, makeSigned("lic_from_xdg"), 0o600); err != nil {
		t.Fatalf("write xdg: %v", err)
	}
	if st := license.Discover("", opts); st.Code != license.CodeOK || st.Payload.LicenseID != "lic_from_xdg" {
		t.Fatalf("expected XDG license, got %+v", st)
	}

	// 2. NULLPUNKT_LICENSE file path overrides XDG.
	envFile := filepath.Join(tmp, "env.nplic")
	if err := os.WriteFile(envFile, makeSigned("lic_from_env_path"), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}
	t.Setenv(license.EnvLicenseVar, envFile)
	if st := license.Discover("", opts); st.Code != license.CodeOK || st.Payload.LicenseID != "lic_from_env_path" {
		t.Fatalf("expected env path license, got %+v", st)
	}

	// 3. NULLPUNKT_LICENSE inline Base64 overrides XDG.
	b64Inline := base64.StdEncoding.EncodeToString(makeSigned("lic_from_env_b64"))
	t.Setenv(license.EnvLicenseVar, b64Inline)
	if st := license.Discover("", opts); st.Code != license.CodeOK || st.Payload.LicenseID != "lic_from_env_b64" {
		t.Fatalf("expected env base64 license, got %+v", st)
	}

	// 4. NULLPUNKT_LICENSE inline JSON overrides XDG.
	inlineJSON := string(makeSigned("lic_from_env_inline"))
	t.Setenv(license.EnvLicenseVar, inlineJSON)
	if st := license.Discover("", opts); st.Code != license.CodeOK || st.Payload.LicenseID != "lic_from_env_inline" {
		t.Fatalf("expected env inline JSON license, got %+v", st)
	}

	// 5. Explicit --license flag overrides NULLPUNKT_LICENSE and XDG.
	flagFile := filepath.Join(tmp, "flag.nplic")
	if err := os.WriteFile(flagFile, makeSigned("lic_from_flag"), 0o600); err != nil {
		t.Fatalf("write flag file: %v", err)
	}
	if st := license.Discover(flagFile, opts); st.Code != license.CodeOK || st.Payload.LicenseID != "lic_from_flag" {
		t.Fatalf("expected --license flag to win precedence, got %+v", st)
	}
}

func TestFeatureGatesAndWatermarks(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)
	opts := license.VerifyOptions{Now: fx.baseCheckAt, BuildTime: fx.baseBuild, Keyring: fx.keyring}

	allFeatures := []license.Feature{
		license.FeatureNeural,
		license.FeatureCodeToPCB,
		license.FeatureMCP,
		license.FeatureOEMCatalog,
		license.FeatureCollabServer,
	}

	// 1. Evaluation mode (ERR_NO_LICENSE): blocks all 5 gated features and requires watermark.
	evalSt := license.Status{Code: license.CodeNoLicense}
	if !evalSt.RequiresWatermark() {
		t.Fatal("Evaluation mode must require watermark")
	}
	for _, f := range allFeatures {
		if evalSt.Allows(f) {
			t.Fatalf("Evaluation mode must not allow %s", f)
		}
		if err := license.ErrFeatureLocked(f, evalSt); !errors.Is(err, license.ErrLocked) {
			t.Fatalf("ErrFeatureLocked(%s) must wrap ErrLocked, got %v", f, err)
		}
	}

	// 2. Pro tier: allows single-seat tools, blocks collab server, no watermark.
	rawPro, _ := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:  "lic_gate_pro",
		Tier:       license.TierPro,
		Seats:      1,
		IssuedAt:   fx.baseIssued.Format(time.RFC3339),
		ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	})
	proSt := license.VerifyBytes(rawPro, opts)
	if proSt.RequiresWatermark() {
		t.Fatal("Pro tier must not require watermark")
	}
	for _, f := range []license.Feature{license.FeatureNeural, license.FeatureCodeToPCB, license.FeatureMCP, license.FeatureOEMCatalog} {
		if !proSt.Allows(f) {
			t.Fatalf("Pro tier must allow %s", f)
		}
	}
	if proSt.Allows(license.FeatureCollabServer) {
		t.Fatal("Pro tier must not allow FeatureCollabServer")
	}

	// 3. Enterprise tier with server_enabled=true: allows all 5 features, no watermark.
	rawEnt, _ := license.Sign(fx.masterPriv, license.DefaultOfflineMasterKID, license.Payload{
		LicenseID:     "lic_gate_ent",
		Tier:          license.TierEnterprise,
		Seats:         12,
		IssuedAt:      fx.baseIssued.Format(time.RFC3339),
		ValidUntil:    fx.baseIssued.Add(365 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	})
	entSt := license.VerifyBytes(rawEnt, opts)
	if entSt.RequiresWatermark() {
		t.Fatal("Enterprise tier must not require watermark")
	}
	for _, f := range allFeatures {
		if !entSt.Allows(f) {
			t.Fatalf("Enterprise server_enabled=true must allow %s", f)
		}
	}

	// 4. Enterprise Evaluation trial (eval_ent): allows all features (including server if enabled), STILL requires watermark.
	rawEvalEnt, _ := license.Sign(fx.masterPriv, license.DefaultOfflineMasterKID, license.Payload{
		LicenseID:     "lic_gate_eval_ent",
		Tier:          license.TierEvalEnt,
		Seats:         5,
		IssuedAt:      fx.baseIssued.Format(time.RFC3339),
		ValidUntil:    fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	})
	evalEntSt := license.VerifyBytes(rawEvalEnt, opts)
	if !evalEntSt.RequiresWatermark() {
		t.Fatal("eval_ent trial tier must still require evaluation watermark")
	}
	for _, f := range allFeatures {
		if !evalEntSt.Allows(f) {
			t.Fatalf("eval_ent server_enabled=true must allow %s", f)
		}
	}

	// 5. Test all 5 watermark helpers for determinism, idempotency, and format integrity.
	svgIn := []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 8410.000 5940.000\">\n<g id=\"outline\"></g>\n</svg>\n")
	svgOut := license.StampWatermarkSVG(svgIn)
	if !bytes.Contains(svgOut, []byte(license.EvalWatermarkText)) || !bytes.HasSuffix(svgOut, []byte("</svg>\n")) {
		t.Fatalf("invalid watermarked SVG:\n%s", string(svgOut))
	}
	if !bytes.Equal(svgOut, license.StampWatermarkSVG(svgOut)) {
		t.Fatal("StampWatermarkSVG is not idempotent")
	}

	dxfIn := []byte("0\nSECTION\n2\nHEADER\n0\nENDSEC\n0\nSECTION\n2\nENTITIES\n0\nLINE\n8\n0\n0\nENDSEC\n0\nEOF\n")
	dxfOut := license.StampWatermarkDXF(dxfIn)
	if !bytes.Contains(dxfOut, []byte("0\nTEXT\n8\n0\n")) || !bytes.Contains(dxfOut, []byte(license.EvalWatermarkText)) || !bytes.HasSuffix(dxfOut, []byte("0\nENDSEC\n0\nEOF\n")) {
		t.Fatalf("invalid watermarked DXF:\n%s", string(dxfOut))
	}
	if !bytes.Equal(dxfOut, license.StampWatermarkDXF(dxfOut)) {
		t.Fatal("StampWatermarkDXF is not idempotent")
	}

	stepIn := []byte("ISO-10303-21;\nHEADER;\nFILE_SCHEMA(('AUTOMOTIVE_DESIGN'));\nENDSEC;\nDATA;\n#1=CARTESIAN_POINT('',(0.,0.,0.));\nENDSEC;\nEND-ISO-10303-21;\n")
	stepOut := license.StampWatermarkSTEP(stepIn)
	if !bytes.HasPrefix(stepOut, []byte("ISO-10303-21;\n/* "+license.EvalWatermarkASCII+" */\n")) {
		t.Fatalf("invalid watermarked STEP:\n%s", string(stepOut))
	}
	for i, c := range stepOut {
		if c > 0x7f {
			t.Fatalf("watermarked STEP contains non-ASCII byte 0x%02x at %d", c, i)
		}
	}
	if !bytes.Equal(stepOut, license.StampWatermarkSTEP(stepOut)) {
		t.Fatal("StampWatermarkSTEP is not idempotent")
	}

	gbrIn := []byte("%FSLAX46Y46*%\n%MOMM*%\nG01*\nM02*\n")
	gbrOut := license.StampWatermarkGerber(gbrIn)
	if !bytes.HasPrefix(gbrOut, []byte("G04 "+license.EvalWatermarkASCII+"*\n%FSLAX46Y46*%")) {
		t.Fatalf("invalid watermarked Gerber:\n%s", string(gbrOut))
	}
	for i, c := range gbrOut {
		if c > 0x7f {
			t.Fatalf("watermarked Gerber contains non-ASCII byte 0x%02x at %d", c, i)
		}
	}
	if !bytes.Equal(gbrOut, license.StampWatermarkGerber(gbrOut)) {
		t.Fatal("StampWatermarkGerber is not idempotent")
	}

	// Verify PDF watermark preserves exact byte offset of xref!
	pdfPrefix := "%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"
	xrefOffset := len(pdfPrefix) // exact byte offset of "xref"
	pdfIn := []byte(pdfPrefix +
		"xref\n0 2\n0000000000 65535 f \n0000000009 00000 n \ntrailer\n<< /Size 2 /Root 1 0 R >>\nstartxref\n45\n%%EOF\n")
	pdfOut := license.StampWatermarkPDFComment(pdfIn)
	if gotXref := bytes.Index(pdfOut, []byte("xref\n")); gotXref != xrefOffset {
		t.Fatalf("PDF xref byte offset shifted from %d to %d!", xrefOffset, gotXref)
	}
	if !bytes.Contains(pdfOut, []byte("% "+license.EvalWatermarkText+"\nstartxref\n45\n%%EOF\n")) {
		t.Fatalf("invalid watermarked PDF trailer:\n%s", string(pdfOut))
	}
	if !bytes.Equal(pdfOut, license.StampWatermarkPDFComment(pdfOut)) {
		t.Fatal("StampWatermarkPDFComment is not idempotent")
	}
}

func TestRefreshFromAPIMockServerAndAtomicWrite(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)
	opts := license.VerifyOptions{Now: fx.baseCheckAt, BuildTime: fx.baseBuild, Keyring: fx.keyring}

	perpDate := fx.baseIssued.Add(370 * 24 * time.Hour).Format(time.RFC3339)
	validNPLIC, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:             "lic_refreshed_012",
		Tier:                  license.TierPro,
		Seats:                 1,
		IssuedAt:              fx.baseIssued.Format(time.RFC3339),
		ValidUntil:            perpDate,
		PerpetualMaxBuildDate: &perpDate,
	})
	if err != nil {
		t.Fatalf("Sign validNPLIC: %v", err)
	}

	// Compromised server payload: online_pro key attempting Enterprise 10-seat escalation.
	escalatedNPLIC, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_compromised_api",
		Tier:          license.TierEnterprise,
		Seats:         10,
		IssuedAt:      fx.baseIssued.Format(time.RFC3339),
		ValidUntil:    perpDate,
		ServerEnabled: true,
	})
	if err != nil {
		t.Fatalf("Sign escalatedNPLIC: %v", err)
	}

	const validToken = "NP-PRO-7F3A-9C2E-4D1B-8A6F-5E0C-3B9D" // gitleaks:allow synthetic test token
	const escalatedToken = "NP-PRO-BAD0-SCOPE-0000-0000-0000-0001"
	const revokedToken = "NP-PRO-DEAD-BEEF-0000-0000-0000-0002" // gitleaks:allow synthetic test token

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/license/refresh" {
			http.NotFound(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch auth {
		case "Bearer " + validToken:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"license_nplic":            string(validNPLIC),
				"paid_months_total":        12,
				"tier":                     "pro",
				"status":                   "active",
				"valid_until":              perpDate,
				"perpetual_max_build_date": perpDate,
				"management_urls": map[string]string{
					"update_payment_method": "https://checkout.paddle.com/update/sub_123",
					"cancel":                "https://checkout.paddle.com/cancel/sub_123",
				},
			})
		case "Bearer " + escalatedToken:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"license_nplic": string(escalatedNPLIC),
			})
		case "Bearer " + revokedToken:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"subscription revoked due to chargeback"}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid token"}`))
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	destPath := filepath.Join(dir, "nullpunkt", "license.nplic")

	// 1. Valid manual refresh verifies signature, creates directory, and writes 0600 atomically.
	res, err := license.RefreshFromAPI(context.Background(), srv.Client(), srv.URL, validToken, destPath, opts)
	if err != nil {
		t.Fatalf("RefreshFromAPI valid: %v", err)
	}
	if res.PaidMonthsTotal != 12 || res.Status.Code != license.CodeOK || res.ManagementURLs.Cancel == "" {
		t.Fatalf("unexpected RefreshResult: %+v", res)
	}

	info, err := os.Stat(destPath)
	if err != nil {
		t.Fatalf("stat destPath: %v", err)
	}
	if gotPerm := info.Mode().Perm(); gotPerm != 0o600 {
		t.Fatalf("destPath mode = %o, want 0600", gotPerm)
	}
	entries, _ := os.ReadDir(filepath.Dir(destPath))
	if len(entries) != 1 || entries[0].Name() != "license.nplic" {
		t.Fatalf("unexpected leftover temp files in dir: %+v", entries)
	}

	// Verify file on disk validates cleanly.
	diskBefore, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("read diskBefore: %v", err)
	}
	if st := license.VerifyFile(destPath, opts); st.Code != license.CodeOK || st.Payload.LicenseID != "lic_refreshed_012" {
		t.Fatalf("VerifyFile after refresh: %+v", st)
	}

	// 2. Scope-violating response from compromised API is rejected BEFORE overwriting existing valid license!
	if _, err := license.RefreshFromAPI(context.Background(), srv.Client(), srv.URL, escalatedToken, destPath, opts); err == nil || !strings.Contains(err.Error(), string(license.CodeKeyScopeViolation)) {
		t.Fatalf("expected ERR_KEY_SCOPE_VIOLATION rejection from RefreshFromAPI, got %v", err)
	}
	diskAfterEscalation, _ := os.ReadFile(destPath)
	if !bytes.Equal(diskBefore, diskAfterEscalation) {
		t.Fatal("failed refresh must never overwrite existing valid .nplic file")
	}

	// 3. Revoked token (HTTP 403) returns descriptive error without touching disk.
	if _, err := license.RefreshFromAPI(context.Background(), srv.Client(), srv.URL, revokedToken, destPath, opts); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 error, got %v", err)
	}
	diskAfter403, _ := os.ReadFile(destPath)
	if !bytes.Equal(diskBefore, diskAfter403) {
		t.Fatal("HTTP 403 refresh must never modify existing valid .nplic file")
	}
}

func TestConcurrentRaceSafety(t *testing.T) {
	t.Parallel()
	fx := newTestFixture(t)
	raw, err := license.Sign(fx.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:  "lic_race_safe",
		Tier:       license.TierPro,
		Seats:      1,
		IssuedAt:   fx.baseIssued.Format(time.RFC3339),
		ValidUntil: fx.baseIssued.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			kr := license.DefaultKeyring()
			kr[license.DefaultOnlineProKID].PubKey[0] ^= 0xff // mutate local copy to verify isolation
			st := license.VerifyBytes(raw, license.VerifyOptions{
				Now:       fx.baseCheckAt,
				BuildTime: fx.baseBuild,
				Keyring:   fx.keyring,
			})
			if st.Code != license.CodeOK || !st.Allows(license.FeatureNeural) {
				t.Errorf("concurrent verify failed: %+v", st)
			}
			_ = license.StampWatermarkSVG([]byte("<svg viewBox=\"0 0 100 100\"></svg>"))
		}()
	}
	wg.Wait()
}
