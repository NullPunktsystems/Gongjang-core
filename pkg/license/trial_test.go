package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func TestTrialAndAccountBackedHelpersAndKeyScope(t *testing.T) {
	onlinePub, onlinePriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate online key: %v", err)
	}
	masterPub, masterPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate master key: %v", err)
	}

	kr := Keyring{
		DefaultOnlineProKID:     {KID: DefaultOnlineProKID, PubKey: onlinePub, KeyClass: KeyClassOnlinePro},
		DefaultOfflineMasterKID: {KID: DefaultOfflineMasterKID, PubKey: masterPub, KeyClass: KeyClassOfflineMaster},
	}

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	opts := VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: kr}

	// 1. Valid 14-day trial_pro signed with online_pro key.
	trialProBytes, err := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:     "lic_trial_pro_1",
		Tier:          TierTrialPro,
		Seats:         1,
		IssuedAt:      now.Format(time.RFC3339),
		ValidUntil:    now.Add(14 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: false,
		AccountID:     "usr_123",
	})
	if err != nil {
		t.Fatalf("sign trial_pro: %v", err)
	}
	st := VerifyBytes(trialProBytes, opts)
	if st.Code != CodeOK || !st.Valid || !st.Unlocked {
		t.Fatalf("trial_pro VerifyBytes failed: %+v", st)
	}
	if !st.IsTrial() || !st.IsAccountBacked() {
		t.Fatalf("expected IsTrial=true IsAccountBacked=true, got trial=%v acct=%v", st.IsTrial(), st.IsAccountBacked())
	}
	if st.RequiresWatermark() {
		t.Fatal("active trial_pro must not require watermark")
	}
	if got := st.RemainingDays(now); got != 14 {
		t.Fatalf("RemainingDays = %d, want 14", got)
	}
	if got := st.RemainingDays(now.Add(13*24*time.Hour + time.Hour)); got != 1 {
		t.Fatalf("RemainingDays ceiling = %d, want 1", got)
	}
	if st.Allows(FeatureCollabServer) {
		t.Fatal("trial_pro must not allow collab_server")
	}
	if !st.Allows(FeatureNeural) {
		t.Fatal("trial_pro must allow FeatureNeural")
	}

	// Expired trial_pro -> CodeExpired, RequiresWatermark=true, RemainingDays=0.
	expOpts := VerifyOptions{Now: now.Add(15 * 24 * time.Hour), BuildTime: now.Add(-24 * time.Hour), Keyring: kr}
	expSt := VerifyBytes(trialProBytes, expOpts)
	if expSt.Code != CodeExpired || expSt.Valid || expSt.Unlocked || !expSt.RequiresWatermark() || expSt.RemainingDays(expOpts.Now) != 0 {
		t.Fatalf("expired trial_pro mismatch: %+v", expSt)
	}

	// 2. Oversized trial_pro (>15d) under online_pro rejected with CodeKeyScopeViolation.
	badTrialPro, _ := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:  "lic_trial_pro_bad",
		Tier:       TierTrialPro,
		Seats:      1,
		IssuedAt:   now.Format(time.RFC3339),
		ValidUntil: now.Add(16 * 24 * time.Hour).Format(time.RFC3339),
		AccountID:  "usr_123",
	})
	if stBad := VerifyBytes(badTrialPro, opts); stBad.Code != CodeKeyScopeViolation {
		t.Fatalf("oversized trial_pro code = %s, want %s", stBad.Code, CodeKeyScopeViolation)
	}

	// 3. Valid 30-day trial_ent signed with online_pro key.
	trialEntBytes, err := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:     "lic_trial_ent_1",
		Tier:          TierTrialEnt,
		Seats:         4,
		IssuedAt:      now.Format(time.RFC3339),
		ValidUntil:    now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
		AccountID:     "usr_123",
		OrgID:         "org_456",
	})
	if err != nil {
		t.Fatalf("sign trial_ent: %v", err)
	}
	stEnt := VerifyBytes(trialEntBytes, opts)
	if stEnt.Code != CodeOK || !stEnt.IsTrial() || !stEnt.IsAccountBacked() || stEnt.RequiresWatermark() || !stEnt.Allows(FeatureCollabServer) {
		t.Fatalf("trial_ent failed: %+v", stEnt)
	}
	if got := stEnt.RemainingDays(now); got != 30 {
		t.Fatalf("trial_ent RemainingDays = %d, want 30", got)
	}

	// 4. Online-signed account-backed enterprise (<=375d) succeeds; non-account enterprise fails.
	entAcctBytes, _ := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:     "lic_ent_acct",
		Tier:          TierEnterprise,
		Seats:         10,
		IssuedAt:      now.Format(time.RFC3339),
		ValidUntil:    now.Add(365 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
		OrgID:         "org_456",
	})
	stEntAcct := VerifyBytes(entAcctBytes, opts)
	if stEntAcct.Code != CodeOK || stEntAcct.IsTrial() || !stEntAcct.IsAccountBacked() || !stEntAcct.Allows(FeatureCollabServer) {
		t.Fatalf("account-backed online enterprise failed: %+v", stEntAcct)
	}

	entNoAcctBytes, _ := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:     "lic_ent_no_acct",
		Tier:          TierEnterprise,
		Seats:         10,
		IssuedAt:      now.Format(time.RFC3339),
		ValidUntil:    now.Add(365 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	})
	if stNoAcct := VerifyBytes(entNoAcctBytes, opts); stNoAcct.Code != CodeKeyScopeViolation {
		t.Fatalf("non-account online enterprise code = %s, want %s", stNoAcct.Code, CodeKeyScopeViolation)
	}

	// 5. Offline master key can sign air-gapped enterprise without AccountID/OrgID.
	offlineEntBytes, _ := Sign(masterPriv, DefaultOfflineMasterKID, Payload{
		LicenseID:     "lic_offline_ent",
		Tier:          TierEnterprise,
		Seats:         25,
		IssuedAt:      now.Format(time.RFC3339),
		ValidUntil:    now.Add(1000 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	})
	stOff := VerifyBytes(offlineEntBytes, opts)
	if stOff.Code != CodeOK || stOff.IsAccountBacked() || stOff.IsTrial() || stOff.RequiresWatermark() {
		t.Fatalf("offline enterprise failed: %+v", stOff)
	}

	// 6. CVE-SWARM-2026-002: KeyClassOnlinePro must bound PerpetualMaxBuildDate.
	farFuture := "2099-12-31T23:59:59Z"
	forgedPro, _ := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:             "lic_forged_perp_pro",
		Tier:                  TierPro,
		Seats:                 1,
		IssuedAt:              now.Format(time.RFC3339),
		ValidUntil:            now.Add(35 * 24 * time.Hour).Format(time.RFC3339),
		PerpetualMaxBuildDate: &farFuture,
	})
	if st := VerifyBytes(forgedPro, opts); st.Code != CodeKeyScopeViolation {
		t.Fatalf("forged online_pro perpetual > valid_until code = %s, want %s", st.Code, CodeKeyScopeViolation)
	}
	forgedTrial, _ := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:             "lic_forged_perp_trial",
		Tier:                  TierTrialPro,
		Seats:                 1,
		IssuedAt:              now.Format(time.RFC3339),
		ValidUntil:            now.Add(14 * 24 * time.Hour).Format(time.RFC3339),
		PerpetualMaxBuildDate: &farFuture,
		AccountID:             "usr_1",
	})
	if st := VerifyBytes(forgedTrial, opts); st.Code != CodeKeyScopeViolation {
		t.Fatalf("forged online_pro trial_pro with perpetual code = %s, want %s", st.Code, CodeKeyScopeViolation)
	}
	forgedEnt, _ := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:             "lic_forged_perp_ent",
		Tier:                  TierEnterprise,
		Seats:                 4,
		IssuedAt:              now.Format(time.RFC3339),
		ValidUntil:            now.Add(35 * 24 * time.Hour).Format(time.RFC3339),
		PerpetualMaxBuildDate: &farFuture,
		ServerEnabled:         true,
		OrgID:                 "org_1",
	})
	if st := VerifyBytes(forgedEnt, opts); st.Code != CodeKeyScopeViolation {
		t.Fatalf("forged online_pro enterprise with perpetual code = %s, want %s", st.Code, CodeKeyScopeViolation)
	}
	// Legitimate Pro perpetual_max_build_date <= valid_until succeeds.
	validUntilStr := now.Add(35 * 24 * time.Hour).Format(time.RFC3339)
	validPerpPro, _ := Sign(onlinePriv, DefaultOnlineProKID, Payload{
		LicenseID:             "lic_valid_perp_pro",
		Tier:                  TierPro,
		Seats:                 1,
		IssuedAt:              now.Format(time.RFC3339),
		ValidUntil:            validUntilStr,
		PerpetualMaxBuildDate: &validUntilStr,
	})
	if st := VerifyBytes(validPerpPro, opts); st.Code != CodeOK {
		t.Fatalf("valid online_pro perpetual <= valid_until failed: %+v", st)
	}
}

func TestMultiAppScopingAndDefaultLicensePathForApp(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	kr := Keyring{
		DefaultOnlineProKID: {KID: DefaultOnlineProKID, PubKey: pub, KeyClass: KeyClassOnlinePro},
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	opts := VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: kr}

	// 1. Legacy .nplic (Apps: nil) allows standard bundle app and DENIES standalone app.
	legacyBytes, _ := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:  "lic_legacy_1",
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   now.Format(time.RFC3339),
		ValidUntil: now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	})
	stLegacy := VerifyBytes(legacyBytes, opts)
	if !stLegacy.AllowsApp("std-app", true) {
		t.Fatal("legacy .nplic must allow standard bundle app")
	}
	if stLegacy.AllowsApp("future-solver", false) {
		t.Fatal("legacy .nplic must DENY standalone non-bundle app")
	}

	// 2. Explicit Apps claim allows matching standalone app and denies others.
	standaloneBytes, _ := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:  "lic_standalone_1",
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   now.Format(time.RFC3339),
		ValidUntil: now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
		AccountID:  "usr_1",
		Apps:       []string{"future-solver"},
	})
	stStandalone := VerifyBytes(standaloneBytes, opts)
	if !stStandalone.AllowsApp("future-solver", false) {
		t.Fatal("standalone .nplic must allow future-solver")
	}
	if stStandalone.AllowsApp("std-app", true) {
		t.Fatal("standalone-only .nplic must not allow unrelated standard-bundle app")
	}

	// 3. DefaultLicensePathForApp isolates standalone apps while keeping standard bundle path unchanged.
	defPath, err := DefaultLicensePath()
	if err != nil {
		t.Fatalf("DefaultLicensePath: %v", err)
	}
	stdPath, err := DefaultLicensePathForApp("std-app", true)
	if err != nil || stdPath != defPath {
		t.Fatalf("DefaultLicensePathForApp(std, true) = %q (err=%v), want %q", stdPath, err, defPath)
	}
	isoPath, err := DefaultLicensePathForApp("future-solver", false)
	if err != nil {
		t.Fatalf("DefaultLicensePathForApp(future-solver, false): %v", err)
	}
	if isoPath == defPath || isoPath == "" {
		t.Fatalf("expected isolated path for standalone app, got %q", isoPath)
	}
}

func TestPaymentGraceVerificationAndBounds(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	kr := Keyring{
		DefaultOnlineProKID: {KID: DefaultOnlineProKID, PubKey: pub, KeyClass: KeyClassOnlinePro},
	}
	issued := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	validUntil := issued.Add(30 * 24 * time.Hour)
	graceUntil := validUntil.Add(PaymentGraceDuration)

	graceBytes, err := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:     "lic_grace_1",
		Tier:          TierPro,
		Seats:         1,
		IssuedAt:      issued.Format(time.RFC3339),
		ValidUntil:    validUntil.Format(time.RFC3339),
		GraceUntil:    graceUntil.Format(time.RFC3339),
		PaymentStatus: "past_due",
		AccountID:     "usr_grace",
	})
	if err != nil {
		t.Fatalf("sign grace: %v", err)
	}

	// Inside 3-day grace window (after validUntil, before graceUntil): unlocked + InPaymentGrace=true.
	inGraceNow := validUntil.Add(12 * time.Hour)
	st := VerifyBytes(graceBytes, VerifyOptions{Now: inGraceNow, BuildTime: issued, Keyring: kr})
	if st.Code != CodeOK || !st.Valid || !st.Unlocked || !st.InPaymentGrace(inGraceNow) || st.GraceRemainingDays(inGraceNow) != 3 {
		t.Fatalf("expected active 3-day grace, got st=%+v days=%d", st, st.GraceRemainingDays(inGraceNow))
	}

	// After 72h+1s: CodeExpired, Unlocked=false.
	afterGrace := graceUntil.Add(time.Second)
	stExp := VerifyBytes(graceBytes, VerifyOptions{Now: afterGrace, BuildTime: issued, Keyring: kr})
	if stExp.Code != CodeExpired || stExp.Valid || stExp.Unlocked || stExp.InPaymentGrace(afterGrace) {
		t.Fatalf("expected expired after grace_until, got %+v", stExp)
	}

	// Oversized grace_until (> validUntil + 72h + 24h) rejected by online_pro key-scope.
	badGraceBytes, _ := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:     "lic_grace_bad",
		Tier:          TierPro,
		Seats:         1,
		IssuedAt:      issued.Format(time.RFC3339),
		ValidUntil:    validUntil.Format(time.RFC3339),
		GraceUntil:    validUntil.Add(10 * 24 * time.Hour).Format(time.RFC3339),
		PaymentStatus: "past_due",
	})
	if stBad := VerifyBytes(badGraceBytes, VerifyOptions{Now: issued, BuildTime: issued, Keyring: kr}); stBad.Code != CodeKeyScopeViolation {
		t.Fatalf("oversized grace_until code = %s, want %s", stBad.Code, CodeKeyScopeViolation)
	}

	// Trial with grace_until rejected by online_pro key-scope.
	badTrialGrace, _ := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:  "lic_trial_grace_bad",
		Tier:       TierTrialPro,
		Seats:      1,
		IssuedAt:   issued.Format(time.RFC3339),
		ValidUntil: issued.Add(14 * 24 * time.Hour).Format(time.RFC3339),
		GraceUntil: issued.Add(17 * 24 * time.Hour).Format(time.RFC3339),
	})
	if stBad := VerifyBytes(badTrialGrace, VerifyOptions{Now: issued, BuildTime: issued, Keyring: kr}); stBad.Code != CodeKeyScopeViolation {
		t.Fatalf("trial_pro with grace_until code = %s, want %s", stBad.Code, CodeKeyScopeViolation)
	}
}

func TestGiftAndInfiniteBounds(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	kr := Keyring{
		DefaultOnlineProKID: {KID: DefaultOnlineProKID, PubKey: pub, KeyClass: KeyClassOnlinePro},
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	opts := VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: kr}
	valid365 := now.Add(365 * 24 * time.Hour).Format(time.RFC3339)

	// 1. Valid infinite founder Pro with gift message.
	infBytes, err := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:             "lic_founder_1",
		Tier:                  TierPro,
		Seats:                 1,
		IssuedAt:              now.Format(time.RFC3339),
		ValidUntil:            valid365,
		PerpetualMaxBuildDate: &valid365,
		AccountID:             "usr_founder",
		GiftID:                "gift_001",
		GiftMessage:           "Welcome founder!",
		Infinite:              true,
	})
	if err != nil {
		t.Fatalf("sign founder: %v", err)
	}
	st := VerifyBytes(infBytes, opts)
	if st.Code != CodeOK || !st.HasGift() || !st.IsInfinite() {
		t.Fatalf("founder infinite license verify failed: %+v", st)
	}

	// 2. Oversized GiftMessage (>500 runes) rejected as CodeCorruptFile.
	longMsg := ""
	for i := 0; i < 501; i++ {
		longMsg += "a"
	}
	badMsgBytes, _ := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:   "lic_long_msg",
		Tier:        TierPro,
		Seats:       1,
		IssuedAt:    now.Format(time.RFC3339),
		ValidUntil:  valid365,
		AccountID:   "usr_1",
		GiftID:      "gift_002",
		GiftMessage: longMsg,
	})
	if stBad := VerifyBytes(badMsgBytes, opts); stBad.Code != CodeCorruptFile {
		t.Fatalf("oversized gift_message code = %s, want %s", stBad.Code, CodeCorruptFile)
	}

	// 3. Infinite=true on trial_pro rejected with CodeKeyScopeViolation.
	badInfTrial, _ := Sign(priv, DefaultOnlineProKID, Payload{
		LicenseID:  "lic_inf_trial",
		Tier:       TierTrialPro,
		Seats:      1,
		IssuedAt:   now.Format(time.RFC3339),
		ValidUntil: now.Add(14 * 24 * time.Hour).Format(time.RFC3339),
		AccountID:  "usr_1",
		Infinite:   true,
	})
	if stBad := VerifyBytes(badInfTrial, opts); stBad.Code != CodeKeyScopeViolation {
		t.Fatalf("infinite trial_pro code = %s, want %s", stBad.Code, CodeKeyScopeViolation)
	}
}
