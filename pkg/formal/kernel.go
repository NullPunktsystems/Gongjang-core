// Package formal implements the pure-Go (CGO_ENABLED=0) verified security kernel
// mirroring Gongjang-core's Lean 4 formal proofs in formal/lean/Nullpunkt/SecurityInvariants.lean.
//
// All four decision functions are pure value-type functions with zero heap
// allocations on the hot path. An optional native Lean 4 C-ABI bridge is
// available behind the `lean_ffi` build tag (see ffi_lean.go).
package formal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// VerifiedSpecSHA256 is the canonical SHA-256 digest of the Lean 4 specification
// files under formal/lean/Nullpunkt/*.lean (sorted by filename). Verified by
// TestVerifiedSpecSHA256MatchesLeanSources so code and proofs cannot drift silently.
const VerifiedSpecSHA256 = "7b410695213d6ee933435badba87a6cfed7730a625c77e61af8bf488b57c1a7a"

// Time-bound constants (Unix seconds) matching Nullpunkt.Formal in SecurityInvariants.lean.
const (
	MaxOnlineProSeconds      int64 = 375 * 86400
	MaxOnlineTrialProSeconds int64 = 15 * 86400
	MaxOnlineTrialEntSeconds int64 = 31 * 86400
	PaymentGraceCapSeconds   int64 = 96 * 3600
	IssuedAtSkewSeconds      int64 = 24 * 3600
)

// KeyClass mirrors Nullpunkt.Formal.KeyClass.
type KeyClass uint8

const (
	KeyClassUnknown       KeyClass = 0
	KeyClassOnlinePro     KeyClass = 1
	KeyClassOfflineMaster KeyClass = 2
)

// LicenseTier mirrors Nullpunkt.Formal.LicenseTier.
type LicenseTier uint8

const (
	TierUnknown    LicenseTier = 0
	TierTrialPro   LicenseTier = 1
	TierTrialEnt   LicenseTier = 2
	TierPro        LicenseTier = 3
	TierEnterprise LicenseTier = 4
	TierEvalEnt    LicenseTier = 5
)

// KeyScopeResult mirrors Nullpunkt.Formal.KeyScopeResult.
type KeyScopeResult uint8

const (
	KeyScopeOK        KeyScopeResult = 0
	KeyScopeViolation KeyScopeResult = 1
)

// KeyScopeRequest mirrors Nullpunkt.Formal.KeyScopeRequest.
type KeyScopeRequest struct {
	KeyClass      KeyClass
	Tier          LicenseTier
	Seats         int64
	ServerEnabled bool
	IssuedAt      int64
	ValidUntil    int64
	MinEpoch      int64
	HasPerpetual  bool
	PerpetualMax  int64
	HasGrace      bool
	GraceUntil    int64
	Infinite      bool
}

// VerifyKeyScope enforces Theorem 1 (Dual-Key & Scope Invariant):
// Key A (KeyClassOnlinePro) can NEVER authorize Enterprise, Multi-Seat, Server,
// or validity > 375 days.
func VerifyKeyScope(req KeyScopeRequest) KeyScopeResult {
	if req.ValidUntil < req.IssuedAt {
		return KeyScopeViolation
	}
	if req.MinEpoch > 0 && req.IssuedAt < req.MinEpoch {
		return KeyScopeViolation
	}
	switch req.KeyClass {
	case KeyClassOnlinePro:
		dur := uint64(req.ValidUntil) - uint64(req.IssuedAt)
		if req.ServerEnabled {
			return KeyScopeViolation
		}
		if req.Seats != 1 {
			return KeyScopeViolation
		}
		if dur > uint64(MaxOnlineProSeconds) {
			return KeyScopeViolation
		}
		switch req.Tier {
		case TierPro:
			if req.HasPerpetual && req.PerpetualMax > req.ValidUntil {
				return KeyScopeViolation
			}
			if req.HasGrace && req.GraceUntil > req.ValidUntil && uint64(req.GraceUntil)-uint64(req.ValidUntil) > uint64(PaymentGraceCapSeconds) {
				return KeyScopeViolation
			}
			return KeyScopeOK
		case TierTrialPro:
			if dur > uint64(MaxOnlineTrialProSeconds) {
				return KeyScopeViolation
			}
			if req.HasPerpetual || req.HasGrace || req.Infinite {
				return KeyScopeViolation
			}
			return KeyScopeOK
		default:
			return KeyScopeViolation
		}
	case KeyClassOfflineMaster:
		switch req.Tier {
		case TierPro, TierEnterprise, TierEvalEnt, TierTrialPro, TierTrialEnt:
			if req.Seats < 1 {
				return KeyScopeViolation
			}
			return KeyScopeOK
		default:
			return KeyScopeViolation
		}
	default:
		return KeyScopeViolation
	}
}

// TimeWindowResult mirrors Nullpunkt.Formal.TimeWindowResult.
type TimeWindowResult uint8

const (
	TimeWindowOKActive                TimeWindowResult = 0
	TimeWindowOKPaymentGrace          TimeWindowResult = 1
	TimeWindowOKPerpetualFallback     TimeWindowResult = 2
	TimeWindowCorruptTimeRange        TimeWindowResult = 3
	TimeWindowClockBeforeBuild        TimeWindowResult = 4
	TimeWindowClockBeforeIssuedAt     TimeWindowResult = 5
	TimeWindowBuildNewerThanPerpetual TimeWindowResult = 6
	TimeWindowExpired                 TimeWindowResult = 7
)

// IsOK reports whether r authorizes execution.
func (r TimeWindowResult) IsOK() bool {
	return r == TimeWindowOKActive || r == TimeWindowOKPaymentGrace || r == TimeWindowOKPerpetualFallback
}

// TimeWindowRequest mirrors Nullpunkt.Formal.TimeWindowRequest.
type TimeWindowRequest struct {
	Now                   int64
	BuildTimestamp        int64
	IssuedAt              int64
	ValidUntil            int64
	HasGrace              bool
	GraceUntil            int64
	HasPerpetual          bool
	PerpetualMaxBuildDate int64
}

// VerifyTimeWindow enforces Theorem 2 (Deterministic Time-Window Invariant):
// now >= BuildTimestamp, now + 24h >= issued_at, and either active, bounded
// payment grace (<= valid_until + 96h), or perpetual fallback.
func VerifyTimeWindow(req TimeWindowRequest) TimeWindowResult {
	if req.ValidUntil < req.IssuedAt {
		return TimeWindowCorruptTimeRange
	}
	if req.Now < req.BuildTimestamp {
		return TimeWindowClockBeforeBuild
	}
	if req.IssuedAt > req.Now && uint64(req.IssuedAt)-uint64(req.Now) > uint64(IssuedAtSkewSeconds) {
		return TimeWindowClockBeforeIssuedAt
	}
	if req.Now <= req.ValidUntil {
		return TimeWindowOKActive
	}
	if req.HasGrace && (req.GraceUntil <= req.ValidUntil || uint64(req.GraceUntil)-uint64(req.ValidUntil) <= uint64(PaymentGraceCapSeconds)) && req.Now <= req.GraceUntil {
		return TimeWindowOKPaymentGrace
	}
	if req.HasPerpetual {
		if req.BuildTimestamp <= req.PerpetualMaxBuildDate {
			return TimeWindowOKPerpetualFallback
		}
		return TimeWindowBuildNewerThanPerpetual
	}
	return TimeWindowExpired
}

// HybridPolicy mirrors Nullpunkt.Formal.HybridPolicy.
type HybridPolicy uint8

const (
	HybridPolicyLegacyEd25519Only HybridPolicy = 0
	HybridPolicyRequired          HybridPolicy = 1
)

// HybridVerifyResult mirrors Nullpunkt.Formal.HybridVerifyResult.
type HybridVerifyResult uint8

const (
	HybridOKLegacy        HybridVerifyResult = 0
	HybridOKHybrid        HybridVerifyResult = 1
	HybridBadClassicalSig HybridVerifyResult = 2
	HybridMissingPQSig    HybridVerifyResult = 3
	HybridDowngradedPQAlg HybridVerifyResult = 4
	HybridBadPQSig        HybridVerifyResult = 5
)

// IsOK reports whether r represents a verified signature under the active policy.
func (r HybridVerifyResult) IsOK() bool {
	return r == HybridOKLegacy || r == HybridOKHybrid
}

// HybridSigState mirrors Nullpunkt.Formal.HybridSigState.
type HybridSigState struct {
	Policy               HybridPolicy
	HasClassicalSig      bool
	ClassicalValid       bool
	HasPQSig             bool
	PQAlgorithmIsMLDSA65 bool
	PQValid              bool
}

// VerifyHybridPolicy enforces Theorem 3 (Hybrid PQC Verification Invariant):
// Under HybridPolicyRequired, verification succeeds iff BOTH Ed25519 AND
// ML-DSA-65 succeed (strictly fail-closed on missing, stripped, or downgraded PQ sigs).
func VerifyHybridPolicy(s HybridSigState) HybridVerifyResult {
	if !s.HasClassicalSig || !s.ClassicalValid {
		return HybridBadClassicalSig
	}
	switch s.Policy {
	case HybridPolicyLegacyEd25519Only:
		return HybridOKLegacy
	case HybridPolicyRequired:
		if !s.HasPQSig {
			return HybridMissingPQSig
		}
		if !s.PQAlgorithmIsMLDSA65 {
			return HybridDowngradedPQAlg
		}
		if !s.PQValid {
			return HybridBadPQSig
		}
		return HybridOKHybrid
	default:
		return HybridBadClassicalSig
	}
}

// OrgRole mirrors Nullpunkt.Formal.OrgRole.
type OrgRole uint8

const (
	RoleSeatMember         OrgRole = 0
	RolePortalOnlyOrgAdmin OrgRole = 1
	RoleSuperAdmin         OrgRole = 2
)

// MintAction mirrors Nullpunkt.Formal.MintAction.
type MintAction uint8

const (
	ActionMintSeatNplic   MintAction = 0
	ActionStartTrial      MintAction = 1
	ActionDesktopExchange MintAction = 2
	ActionDesktopRefresh  MintAction = 3
	ActionPortalManageOrg MintAction = 4
)

// PortalAdminCode mirrors Nullpunkt.Formal.PortalAdminCode.
type PortalAdminCode uint8

const (
	CodeOKSeatMinted       PortalAdminCode = 0
	CodeOKDesktopAllowed   PortalAdminCode = 1
	CodeOKPortalOnly       PortalAdminCode = 2
	CodeOrgAdminPortalOnly PortalAdminCode = 3
	CodeSeatQuotaExceeded  PortalAdminCode = 4
	CodeAccountInactive    PortalAdminCode = 5
	CodeForbiddenRole      PortalAdminCode = 6
)

// PortalAdminRequest mirrors Nullpunkt.Formal.PortalAdminRequest.
type PortalAdminRequest struct {
	Role          OrgRole
	Action        MintAction
	OrgSeatsUsed  uint32
	OrgSeatQuota  uint32
	AccountActive bool
}

// PortalAdminDecision mirrors Nullpunkt.Formal.PortalAdminDecision.
type PortalAdminDecision struct {
	Allowed   bool
	ErrorCode PortalAdminCode
	SeatDelta uint32
}

// VerifyPortalAdminMint enforces Theorem 4 (RBAC / Portal-Only Admin Invariant):
// A Portal-Only Org Admin can NEVER mint a seat .nplic and consumes 0 seats.
func VerifyPortalAdminMint(req PortalAdminRequest) PortalAdminDecision {
	switch req.Role {
	case RolePortalOnlyOrgAdmin:
		if req.Action == ActionPortalManageOrg {
			if req.AccountActive {
				return PortalAdminDecision{Allowed: true, ErrorCode: CodeOKPortalOnly, SeatDelta: 0}
			}
			return PortalAdminDecision{Allowed: false, ErrorCode: CodeAccountInactive, SeatDelta: 0}
		}
		return PortalAdminDecision{Allowed: false, ErrorCode: CodeOrgAdminPortalOnly, SeatDelta: 0}
	case RoleSeatMember:
		if !req.AccountActive {
			return PortalAdminDecision{Allowed: false, ErrorCode: CodeAccountInactive, SeatDelta: 0}
		}
		switch req.Action {
		case ActionPortalManageOrg:
			return PortalAdminDecision{Allowed: false, ErrorCode: CodeForbiddenRole, SeatDelta: 0}
		case ActionMintSeatNplic:
			if req.OrgSeatsUsed < req.OrgSeatQuota {
				return PortalAdminDecision{Allowed: true, ErrorCode: CodeOKSeatMinted, SeatDelta: 1}
			}
			return PortalAdminDecision{Allowed: false, ErrorCode: CodeSeatQuotaExceeded, SeatDelta: 0}
		default:
			return PortalAdminDecision{Allowed: true, ErrorCode: CodeOKDesktopAllowed, SeatDelta: 0}
		}
	case RoleSuperAdmin:
		if !req.AccountActive {
			return PortalAdminDecision{Allowed: false, ErrorCode: CodeAccountInactive, SeatDelta: 0}
		}
		switch req.Action {
		case ActionPortalManageOrg:
			return PortalAdminDecision{Allowed: true, ErrorCode: CodeOKPortalOnly, SeatDelta: 0}
		case ActionMintSeatNplic:
			if req.OrgSeatsUsed < req.OrgSeatQuota {
				return PortalAdminDecision{Allowed: true, ErrorCode: CodeOKSeatMinted, SeatDelta: 1}
			}
			return PortalAdminDecision{Allowed: false, ErrorCode: CodeSeatQuotaExceeded, SeatDelta: 0}
		default:
			return PortalAdminDecision{Allowed: true, ErrorCode: CodeOKDesktopAllowed, SeatDelta: 0}
		}
	default:
		return PortalAdminDecision{Allowed: false, ErrorCode: CodeForbiddenRole, SeatDelta: 0}
	}
}

// ComputeSpecDirSHA256 computes the canonical SHA-256 digest over all *.lean
// files in dir, sorted lexicographically by basename.
func ComputeSpecDirSHA256(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("formal: read spec dir %q: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".lean") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "", fmt.Errorf("formal: no .lean files found in %q", dir)
	}
	h := sha256.New()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", fmt.Errorf("formal: read %s: %w", name, err)
		}
		h.Write([]byte(name))
		h.Write([]byte{'\n'})
		h.Write(data)
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
