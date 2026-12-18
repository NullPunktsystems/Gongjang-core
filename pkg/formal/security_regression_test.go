package formal

import (
	"math"
	"testing"
)

func TestVerifyKeyScopeRejectsSignedInt64DurationOverflow(t *testing.T) {
	t.Parallel()

	// PoV: IssuedAt = -1, ValidUntil = math.MaxInt64.
	// Unbounded mathematical duration is 2^63 > MaxOnlineProSeconds (375d),
	// so Theorem 1 MUST return KeyScopeViolation (no int64 wrap-around to -1).
	req := KeyScopeRequest{
		KeyClass:   KeyClassOnlinePro,
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   -1,
		ValidUntil: math.MaxInt64,
	}
	if got := VerifyKeyScope(req); got != KeyScopeViolation {
		t.Fatalf("VULN-CORE-02: VerifyKeyScope accepted overflowing OnlinePro duration (got %v, want KeyScopeViolation)", got)
	}

	trialReq := KeyScopeRequest{
		KeyClass:   KeyClassOnlinePro,
		Tier:       TierTrialPro,
		Seats:      1,
		IssuedAt:   math.MinInt64,
		ValidUntil: 100,
	}
	if got := VerifyKeyScope(trialReq); got != KeyScopeViolation {
		t.Fatalf("VULN-CORE-02: VerifyKeyScope accepted overflowing TrialPro duration (got %v, want KeyScopeViolation)", got)
	}

	// GraceUntil overflow check: ValidUntil near MaxInt64, GraceUntil = ValidUntil (valid) vs MaxInt64 (valid).
	graceReq := KeyScopeRequest{
		KeyClass:   KeyClassOnlinePro,
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   math.MaxInt64 - 100,
		ValidUntil: math.MaxInt64 - 10,
		HasGrace:   true,
		GraceUntil: math.MaxInt64,
	}
	if got := VerifyKeyScope(graceReq); got != KeyScopeOK {
		t.Fatalf("valid grace near MaxInt64 rejected: got %v, want KeyScopeOK", got)
	}
}

func TestVerifyTimeWindowOverflowSafety(t *testing.T) {
	t.Parallel()

	// Now near MaxInt64 should not falsely wrap Now + IssuedAtSkewSeconds < IssuedAt.
	req := TimeWindowRequest{
		Now:            math.MaxInt64 - 10,
		BuildTimestamp: 1000,
		IssuedAt:       1000,
		ValidUntil:     math.MaxInt64,
	}
	if got := VerifyTimeWindow(req); got != TimeWindowOKActive {
		t.Fatalf("VerifyTimeWindow near MaxInt64: got %v, want TimeWindowOKActive", got)
	}

	// Payment grace near MaxInt64 should not wrap ValidUntil + PaymentGraceCapSeconds.
	graceReq := TimeWindowRequest{
		Now:            math.MaxInt64 - 5,
		BuildTimestamp: 1000,
		IssuedAt:       1000,
		ValidUntil:     math.MaxInt64 - 10,
		HasGrace:       true,
		GraceUntil:     math.MaxInt64,
	}
	if got := VerifyTimeWindow(graceReq); got != TimeWindowOKPaymentGrace {
		t.Fatalf("VerifyTimeWindow grace near MaxInt64: got %v, want TimeWindowOKPaymentGrace", got)
	}
}
