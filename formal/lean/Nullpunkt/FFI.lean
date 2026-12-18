import Nullpunkt.SecurityInvariants

namespace Nullpunkt.Formal.FFI

open Nullpunkt.Formal

def keyClassOfU8 : UInt8 → KeyClass
  | 1 => .onlinePro
  | 2 => .offlineMaster
  | _ => .unknownKeyClass

def tierOfU8 : UInt8 → LicenseTier
  | 1 => .trialPro
  | 2 => .trialEnt
  | 3 => .pro
  | 4 => .enterprise
  | 5 => .evalEnt
  | _ => .unknownTier

def keyScopeResultToU8 : KeyScopeResult → UInt8
  | .ok                => 0
  | .keyScopeViolation => 1

def timeWindowResultToU8 : TimeWindowResult → UInt8
  | .okActive                => 0
  | .okPaymentGrace          => 1
  | .okPerpetualFallback     => 2
  | .corruptTimeRange        => 3
  | .clockBeforeBuild        => 4
  | .clockBeforeIssuedAt     => 5
  | .buildNewerThanPerpetual => 6
  | .expired                 => 7

def hybridPolicyOfU8 : UInt8 → HybridPolicy
  | 1 => .hybridRequired
  | _ => .legacyEd25519Only

def hybridResultToU8 : HybridVerifyResult → UInt8
  | .okLegacy        => 0
  | .okHybrid        => 1
  | .badClassicalSig => 2
  | .missingPQSig    => 3
  | .downgradedPQAlg => 4
  | .badPQSig        => 5

def orgRoleOfU8 : UInt8 → OrgRole
  | 1 => .portalOnlyOrgAdmin
  | 2 => .superAdmin
  | _ => .seatMember

def mintActionOfU8 : UInt8 → MintAction
  | 0 => .mintSeatNplic
  | 1 => .startTrial
  | 2 => .desktopExchange
  | 3 => .desktopRefresh
  | _ => .portalManageOrg

def portalAdminCodeToU8 : PortalAdminCode → UInt8
  | .okSeatMinted       => 0
  | .okDesktopAllowed   => 1
  | .okPortalOnly       => 2
  | .orgAdminPortalOnly => 3
  | .seatQuotaExceeded  => 4
  | .accountInactive    => 5
  | .forbiddenRole      => 6

@[export np_lean_verify_key_scope]
def cVerifyKeyScope
    (keyClass tier : UInt8) (seats : Int64) (serverEnabled : UInt8)
    (issuedAt validUntil minEpoch : Int64)
    (hasPerpetual : UInt8) (perpetualMax : Int64)
    (hasGrace : UInt8) (graceUntil : Int64) (infinite : UInt8) : UInt8 :=
  let req : KeyScopeRequest := {
    keyClass := keyClassOfU8 keyClass
    tier := tierOfU8 tier
    seats := seats.toInt
    serverEnabled := serverEnabled != 0
    issuedAt := issuedAt.toInt
    validUntil := validUntil.toInt
    minEpoch := minEpoch.toInt
    hasPerpetual := hasPerpetual != 0
    perpetualMax := perpetualMax.toInt
    hasGrace := hasGrace != 0
    graceUntil := graceUntil.toInt
    infinite := infinite != 0
  }
  keyScopeResultToU8 (verifyKeyScope req)

@[export np_lean_verify_time_window]
def cVerifyTimeWindow
    (now buildTs issuedAt validUntil : Int64)
    (hasGrace : UInt8) (graceUntil : Int64)
    (hasPerpetual : UInt8) (perpetualMax : Int64) : UInt8 :=
  let req : TimeWindowRequest := {
    now := now.toInt
    buildTimestamp := buildTs.toInt
    issuedAt := issuedAt.toInt
    validUntil := validUntil.toInt
    hasGrace := hasGrace != 0
    graceUntil := graceUntil.toInt
    hasPerpetual := hasPerpetual != 0
    perpetualMaxBuildDate := perpetualMax.toInt
  }
  timeWindowResultToU8 (verifyTimeWindow req)

@[export np_lean_verify_hybrid_policy]
def cVerifyHybridPolicy
    (policy hasClassical classicalValid hasPQ pqIsMLDSA65 pqValid : UInt8) : UInt8 :=
  let st : HybridSigState := {
    policy := hybridPolicyOfU8 policy
    hasClassicalSig := hasClassical != 0
    classicalValid := classicalValid != 0
    hasPQSig := hasPQ != 0
    pqAlgorithmIsMLDSA65 := pqIsMLDSA65 != 0
    pqValid := pqValid != 0
  }
  hybridResultToU8 (verifyHybridPolicy st)

/-- Packed result: bit 0 = allowed, bits 1..7 = errorCode, bits 8..15 = seatDelta. -/
@[export np_lean_verify_portal_admin_mint]
def cVerifyPortalAdminMint
    (role action : UInt8) (seatsUsed seatQuota : UInt32) (accountActive : UInt8) : UInt32 :=
  let req : PortalAdminRequest := {
    role := orgRoleOfU8 role
    action := mintActionOfU8 action
    orgSeatsUsed := seatsUsed.toNat
    orgSeatQuota := seatQuota.toNat
    accountActive := accountActive != 0
  }
  let dec := verifyPortalAdminMint req
  let allowBit : UInt32 := if dec.allowed then 1 else 0
  let codeBits : UInt32 := (portalAdminCodeToU8 dec.errorCode).toUInt32 <<< 1
  let deltaBits : UInt32 := (UInt32.ofNat dec.seatDelta) <<< 8
  allowBit ||| codeBits ||| deltaBits

end Nullpunkt.Formal.FFI
