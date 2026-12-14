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
