package formal

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func repoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestVerifiedSpecSHA256MatchesLeanSources(t *testing.T) {
	specDir := filepath.Join(repoRoot(t), "formal", "lean", "Nullpunkt")
	got, err := ComputeSpecDirSHA256(specDir)
	if err != nil {
		t.Fatalf("ComputeSpecDirSHA256: %v", err)
	}
	if got != VerifiedSpecSHA256 {
		t.Fatalf("Lean 4 spec SHA-256 drift detected!\n  got:  %s\n  want: %s\nUpdate VerifiedSpecSHA256 only after re-verifying pkg/formal parity with Lean 4.", got, VerifiedSpecSHA256)
	}
}

func TestKernelZeroAllocations(t *testing.T) {
	ksReq := KeyScopeRequest{
		KeyClass:   KeyClassOnlinePro,
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   1700000000,
		ValidUntil: 1700000000 + 30*86400,
	}
	twReq := TimeWindowRequest{
		Now:            1700005000,
		BuildTimestamp: 1700000000,
		IssuedAt:       1700000000,
		ValidUntil:     1700100000,
	}
	hyReq := HybridSigState{
		Policy:               HybridPolicyRequired,
		HasClassicalSig:      true,
		ClassicalValid:       true,
		HasPQSig:             true,
		PQAlgorithmIsMLDSA65: true,
		PQValid:              true,
	}
	paReq := PortalAdminRequest{
		Role:          RolePortalOnlyOrgAdmin,
		Action:        ActionMintSeatNplic,
		OrgSeatsUsed:  0,
		OrgSeatQuota:  10,
		AccountActive: true,
	}

	if allocs := testing.AllocsPerRun(1000, func() { _ = VerifyKeyScope(ksReq) }); allocs != 0 {
		t.Fatalf("VerifyKeyScope allocated %.2f times/op, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(1000, func() { _ = VerifyTimeWindow(twReq) }); allocs != 0 {
		t.Fatalf("VerifyTimeWindow allocated %.2f times/op, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(1000, func() { _ = VerifyHybridPolicy(hyReq) }); allocs != 0 {
		t.Fatalf("VerifyHybridPolicy allocated %.2f times/op, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(1000, func() { _ = VerifyPortalAdminMint(paReq) }); allocs != 0 {
		t.Fatalf("VerifyPortalAdminMint allocated %.2f times/op, want 0", allocs)
	}
}

func b01(b bool) int {
	if b {
		return 1
	}
	return 0
}

func resolveLeanOracleBin(t *testing.T) string {
	t.Helper()
	leanDir := filepath.Join(repoRoot(t), "formal", "lean")
	bin := filepath.Join(leanDir, ".lake", "build", "bin", "np-formal-oracle")
	if info, err := os.Stat(bin); err == nil && !info.IsDir() {
		return bin
	}
	if _, err := exec.LookPath("lake"); err != nil {
		return ""
	}
	cmd := exec.Command("lake", "build", "np-formal-oracle")
	cmd.Dir = leanDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("lake build np-formal-oracle failed: %v\n%s", err, string(out))
	}
	if info, err := os.Stat(bin); err == nil && !info.IsDir() {
		return bin
	}
	return ""
}

func TestDifferentialOracle_12000Cases(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x4E554C4C504B54, 0x20261218))

	const (
		nKeyScope    = 3000
		nTimeWindow  = 3000
		nHybrid      = 3000
		nPortalAdmin = 3000
	)

	var stdinBuf bytes.Buffer
	expected := make([]string, 0, nKeyScope+nTimeWindow+nHybrid+nPortalAdmin)

	// 1. Dual-Key & Scope Invariant (3,000 cases: explicit boundaries + randomized)
	boundaryKS := []KeyScopeRequest{
		{KeyClass: KeyClassOnlinePro, Tier: TierPro, Seats: 1, IssuedAt: 1000, ValidUntil: 1000 + MaxOnlineProSeconds},
		{KeyClass: KeyClassOnlinePro, Tier: TierPro, Seats: 1, IssuedAt: 1000, ValidUntil: 1000 + MaxOnlineProSeconds + 1},
		{KeyClass: KeyClassOnlinePro, Tier: TierEnterprise, Seats: 1, IssuedAt: 1000, ValidUntil: 2000},
		{KeyClass: KeyClassOnlinePro, Tier: TierPro, Seats: 2, IssuedAt: 1000, ValidUntil: 2000},
		{KeyClass: KeyClassOnlinePro, Tier: TierPro, Seats: 1, ServerEnabled: true, IssuedAt: 1000, ValidUntil: 2000},
		{KeyClass: KeyClassOnlinePro, Tier: TierTrialPro, Seats: 1, IssuedAt: 1000, ValidUntil: 1000 + MaxOnlineTrialProSeconds},
		{KeyClass: KeyClassOnlinePro, Tier: TierTrialPro, Seats: 1, IssuedAt: 1000, ValidUntil: 1000 + MaxOnlineTrialProSeconds + 1},
		{KeyClass: KeyClassOfflineMaster, Tier: TierEnterprise, Seats: 500, ServerEnabled: true, IssuedAt: 1000, ValidUntil: 1000 + 10*MaxOnlineProSeconds},
	}
	for i := 0; i < nKeyScope; i++ {
		var req KeyScopeRequest
		if i < len(boundaryKS) {
			req = boundaryKS[i]
		} else {
			iss := int64(1_700_000_000) + rng.Int64N(50_000_000)
			durChoices := []int64{-1, 0, 86400, MaxOnlineTrialProSeconds, MaxOnlineTrialProSeconds + 1, MaxOnlineProSeconds, MaxOnlineProSeconds + 1, rng.Int64N(500 * 86400)}
			dur := durChoices[rng.IntN(len(durChoices))]
			val := iss + dur
			req = KeyScopeRequest{
				KeyClass:      KeyClass(rng.IntN(4)),
				Tier:          LicenseTier(rng.IntN(7)),
				Seats:         int64(rng.IntN(6)) - 1,
				ServerEnabled: rng.IntN(2) == 1,
				IssuedAt:      iss,
				ValidUntil:    val,
				MinEpoch:      []int64{0, iss - 10, iss, iss + 10}[rng.IntN(4)],
				HasPerpetual:  rng.IntN(2) == 1,
				PerpetualMax:  val + int64(rng.IntN(3)-1)*1000,
				HasGrace:      rng.IntN(2) == 1,
				GraceUntil:    val + PaymentGraceCapSeconds + int64(rng.IntN(3)-1),
				Infinite:      rng.IntN(2) == 1,
			}
		}
		got := VerifyKeyScope(req)
		// Assert Theorem 1 postconditions in Go.
		if req.KeyClass == KeyClassOnlinePro {
			if req.Tier == TierEnterprise || req.Seats > 1 || req.ServerEnabled || (req.ValidUntil-req.IssuedAt) > MaxOnlineProSeconds {
				if got != KeyScopeViolation {
					t.Fatalf("Theorem 1 violation on case %d: %+v -> %d", i, req, got)
				}
			}
		}
		fmt.Fprintf(&stdinBuf, "K %d %d %d %d %d %d %d %d %d %d %d %d\n",
			req.KeyClass, req.Tier, req.Seats, b01(req.ServerEnabled),
			req.IssuedAt, req.ValidUntil, req.MinEpoch,
			b01(req.HasPerpetual), req.PerpetualMax,
			b01(req.HasGrace), req.GraceUntil, b01(req.Infinite))
		expected = append(expected, strconv.Itoa(int(got)))
	}

	// 2. Deterministic Time-Window Invariant (3,000 cases)
	for i := 0; i < nTimeWindow; i++ {
		base := int64(1_750_000_000)
		iss := base + int64(rng.IntN(200_000)) - 100_000
		val := iss + []int64{-1, 0, 86400, 30 * 86400}[rng.IntN(4)]
		buildTs := base + int64(rng.IntN(200_000)) - 100_000
		nowOffsets := []int64{
			buildTs - 1, buildTs,
			iss - IssuedAtSkewSeconds - 1, iss - IssuedAtSkewSeconds,
			val, val + 1,
			val + PaymentGraceCapSeconds, val + PaymentGraceCapSeconds + 1,
			base + rng.Int64N(400_000) - 200_000,
		}
		now := nowOffsets[rng.IntN(len(nowOffsets))]
		req := TimeWindowRequest{
			Now:                   now,
			BuildTimestamp:        buildTs,
			IssuedAt:              iss,
			ValidUntil:            val,
			HasGrace:              rng.IntN(2) == 1,
			GraceUntil:            val + []int64{-1, 0, 72 * 3600, PaymentGraceCapSeconds, PaymentGraceCapSeconds + 1}[rng.IntN(5)],
			HasPerpetual:          rng.IntN(2) == 1,
			PerpetualMaxBuildDate: buildTs + int64(rng.IntN(3)-1),
		}
		got := VerifyTimeWindow(req)
		// Assert Theorem 2 postconditions in Go.
		if got.IsOK() {
			if req.Now < req.BuildTimestamp || req.Now+IssuedAtSkewSeconds < req.IssuedAt {
				t.Fatalf("Theorem 2 clock violation on case %d: %+v -> %d", i, req, got)
			}
			inActive := req.Now <= req.ValidUntil
			inGrace := req.HasGrace && req.GraceUntil <= req.ValidUntil+PaymentGraceCapSeconds && req.Now <= req.GraceUntil
			inPerp := req.HasPerpetual && req.BuildTimestamp <= req.PerpetualMaxBuildDate
			if !inActive && !inGrace && !inPerp {
				t.Fatalf("Theorem 2 window violation on case %d: %+v -> %d", i, req, got)
			}
		}
		fmt.Fprintf(&stdinBuf, "T %d %d %d %d %d %d %d %d\n",
			req.Now, req.BuildTimestamp, req.IssuedAt, req.ValidUntil,
			b01(req.HasGrace), req.GraceUntil, b01(req.HasPerpetual), req.PerpetualMaxBuildDate)
		expected = append(expected, strconv.Itoa(int(got)))
	}

	// 3. Hybrid PQC Verification Invariant (3,000 cases: exhaustive 64 states + randomized)
	for i := 0; i < nHybrid; i++ {
		var st HybridSigState
		if i < 64 {
			st = HybridSigState{
				Policy:               HybridPolicy((i >> 0) & 1),
				HasClassicalSig:      ((i >> 1) & 1) == 1,
				ClassicalValid:       ((i >> 2) & 1) == 1,
				HasPQSig:             ((i >> 3) & 1) == 1,
				PQAlgorithmIsMLDSA65: ((i >> 4) & 1) == 1,
				PQValid:              ((i >> 5) & 1) == 1,
			}
		} else {
			st = HybridSigState{
				Policy:               HybridPolicy(rng.IntN(2)),
				HasClassicalSig:      rng.IntN(2) == 1,
				ClassicalValid:       rng.IntN(2) == 1,
				HasPQSig:             rng.IntN(2) == 1,
				PQAlgorithmIsMLDSA65: rng.IntN(2) == 1,
				PQValid:              rng.IntN(2) == 1,
			}
		}
		got := VerifyHybridPolicy(st)
		// Assert Theorem 3 iff postcondition in Go.
		if st.Policy == HybridPolicyRequired {
			wantOK := st.HasClassicalSig && st.ClassicalValid && st.HasPQSig && st.PQAlgorithmIsMLDSA65 && st.PQValid
			if got.IsOK() != wantOK {
				t.Fatalf("Theorem 3 violation on case %d: %+v -> %d (wantOK=%v)", i, st, got, wantOK)
			}
		}
		fmt.Fprintf(&stdinBuf, "H %d %d %d %d %d %d\n",
			st.Policy, b01(st.HasClassicalSig), b01(st.ClassicalValid),
			b01(st.HasPQSig), b01(st.PQAlgorithmIsMLDSA65), b01(st.PQValid))
		expected = append(expected, strconv.Itoa(int(got)))
	}

	// 4. RBAC / Portal-Only Admin Invariant (3,000 cases)
	for i := 0; i < nPortalAdmin; i++ {
		quota := uint32(rng.IntN(10))
		used := uint32(rng.IntN(12))
		req := PortalAdminRequest{
			Role:          OrgRole(rng.IntN(3)),
			Action:        MintAction(rng.IntN(5)),
			OrgSeatsUsed:  used,
			OrgSeatQuota:  quota,
			AccountActive: rng.IntN(2) == 1,
		}
		dec := VerifyPortalAdminMint(req)
		// Assert Theorem 4 postconditions in Go.
		if req.Role == RolePortalOnlyOrgAdmin {
			if dec.SeatDelta != 0 {
				t.Fatalf("Theorem 4 seat-delta violation on case %d: %+v -> %+v", i, req, dec)
			}
			if req.Action == ActionMintSeatNplic && (dec.Allowed || dec.ErrorCode != CodeOrgAdminPortalOnly) {
				t.Fatalf("Theorem 4 mint violation on case %d: %+v -> %+v", i, req, dec)
			}
		}
		if dec.SeatDelta > 0 && req.OrgSeatsUsed+dec.SeatDelta > req.OrgSeatQuota {
			t.Fatalf("Theorem 4 quota violation on case %d: %+v -> %+v", i, req, dec)
		}
		fmt.Fprintf(&stdinBuf, "P %d %d %d %d %d\n",
			req.Role, req.Action, req.OrgSeatsUsed, req.OrgSeatQuota, b01(req.AccountActive))
		expected = append(expected, fmt.Sprintf("%d %d %d", b01(dec.Allowed), dec.ErrorCode, dec.SeatDelta))
	}

	// Live differential check against compiled Lean 4 oracle when available.
	oracleBin := resolveLeanOracleBin(t)
	if oracleBin == "" {
		t.Log("Lean 4 oracle binary not built and lake not on PATH; pure-Go postcondition checks passed for all 12,000 cases")
		return
	}

	cmd := exec.Command(oracleBin)
	cmd.Stdin = &stdinBuf
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("np-formal-oracle failed: %v\nstderr: %s", err, stderrBuf.String())
	}

	gotLines := strings.Split(strings.TrimSpace(stdoutBuf.String()), "\n")
	if len(gotLines) != len(expected) {
		t.Fatalf("oracle returned %d lines, want %d", len(gotLines), len(expected))
	}
	for i := range expected {
		if strings.TrimSpace(gotLines[i]) != expected[i] {
			t.Fatalf("differential mismatch at vector %d: Lean4=%q vs Go=%q", i, gotLines[i], expected[i])
		}
	}
	t.Logf("Lean 4 vs Go differential oracle: 100%% parity across %d vectors", len(expected))
}

func BenchmarkVerifyKeyScope(b *testing.B) {
	req := KeyScopeRequest{KeyClass: KeyClassOnlinePro, Tier: TierPro, Seats: 1, IssuedAt: 1700000000, ValidUntil: 1700000000 + 30*86400}
	b.ReportAllocs()
	for b.Loop() {
		_ = VerifyKeyScope(req)
	}
}

func BenchmarkVerifyTimeWindow(b *testing.B) {
	req := TimeWindowRequest{Now: 1700005000, BuildTimestamp: 1700000000, IssuedAt: 1700000000, ValidUntil: 1700100000}
	b.ReportAllocs()
	for b.Loop() {
		_ = VerifyTimeWindow(req)
	}
}

func BenchmarkVerifyHybridPolicy(b *testing.B) {
	st := HybridSigState{Policy: HybridPolicyRequired, HasClassicalSig: true, ClassicalValid: true, HasPQSig: true, PQAlgorithmIsMLDSA65: true, PQValid: true}
	b.ReportAllocs()
	for b.Loop() {
		_ = VerifyHybridPolicy(st)
	}
}

func BenchmarkVerifyPortalAdminMint(b *testing.B) {
	req := PortalAdminRequest{Role: RolePortalOnlyOrgAdmin, Action: ActionMintSeatNplic, OrgSeatsUsed: 0, OrgSeatQuota: 10, AccountActive: true}
	b.ReportAllocs()
	for b.Loop() {
		_ = VerifyPortalAdminMint(req)
	}
}
