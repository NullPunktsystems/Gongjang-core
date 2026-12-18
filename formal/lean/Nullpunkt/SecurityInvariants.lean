namespace Nullpunkt.Formal

/-!
# Nullpunkt Core Security Invariants (Lean 4)

Machine-checked formal specifications and proofs for Gongjang-core's four
foundational licensing, cryptography, and RBAC security boundaries:
1. Dual-Key & Scope Invariant (Key A `online_pro` blast-radius containment)
2. Deterministic Time-Window Invariant (monotonic build clock, -24h skew, grace cap, perpetual fallback)
3. Hybrid PQC Verification Invariant (Ed25519 + ML-DSA-65 fail-closed conjunction)
4. RBAC / Portal-Only Admin Invariant (Org Admin never mints seat `.nplic`, consumes 0 seats)
-/

-- ============================================================================
-- Shared Constants (Unix seconds)
-- ============================================================================

def maxOnlineProSeconds : Int := 375 * 86400
def maxOnlineTrialProSeconds : Int := 15 * 86400
def maxOnlineTrialEntSeconds : Int := 31 * 86400
def paymentGraceCapSeconds : Int := 96 * 3600
def issuedAtSkewSeconds : Int := 24 * 3600

-- ============================================================================
-- 1. Dual-Key & Scope Invariant
-- ============================================================================

inductive KeyClass where
  | onlinePro
  | offlineMaster
  | unknownKeyClass
  deriving DecidableEq, Repr

inductive LicenseTier where
  | trialPro
  | trialEnt
  | pro
  | enterprise
  | evalEnt
  | unknownTier
  deriving DecidableEq, Repr

inductive KeyScopeResult where
  | ok
  | keyScopeViolation
  deriving DecidableEq, Repr

structure KeyScopeRequest where
  keyClass      : KeyClass
  tier          : LicenseTier
  seats         : Int
  serverEnabled : Bool
  issuedAt      : Int
  validUntil    : Int
  minEpoch      : Int
  hasPerpetual  : Bool
  perpetualMax  : Int
  hasGrace      : Bool
  graceUntil    : Int
  infinite      : Bool
  deriving DecidableEq, Repr

def verifyKeyScope (req : KeyScopeRequest) : KeyScopeResult :=
  if req.validUntil < req.issuedAt then
    .keyScopeViolation
  else if req.minEpoch > 0 && req.issuedAt < req.minEpoch then
    .keyScopeViolation
  else
    match req.keyClass with
    | .onlinePro =>
      let dur := req.validUntil - req.issuedAt
      if req.serverEnabled then
        .keyScopeViolation
      else if req.seats != 1 then
        .keyScopeViolation
      else if dur > maxOnlineProSeconds then
        .keyScopeViolation
      else
        match req.tier with
        | .pro =>
          if req.hasPerpetual && req.perpetualMax > req.validUntil then
            .keyScopeViolation
          else if req.hasGrace && req.graceUntil > req.validUntil + paymentGraceCapSeconds then
            .keyScopeViolation
          else
            .ok
        | .trialPro =>
          if dur > maxOnlineTrialProSeconds then
            .keyScopeViolation
          else if req.hasPerpetual || req.hasGrace || req.infinite then
            .keyScopeViolation
          else
            .ok
        | .trialEnt | .enterprise | .evalEnt | .unknownTier =>
          .keyScopeViolation
    | .offlineMaster =>
      match req.tier with
      | .pro | .enterprise | .evalEnt | .trialPro | .trialEnt =>
        if req.seats < 1 then .keyScopeViolation else .ok
      | .unknownTier =>
        .keyScopeViolation
    | .unknownKeyClass =>
      .keyScopeViolation

theorem onlinePro_never_enterprise (req : KeyScopeRequest)
    (hk : req.keyClass = .onlinePro)
    (ht : req.tier = .enterprise) :
    verifyKeyScope req = .keyScopeViolation := by
  unfold verifyKeyScope
  rw [hk, ht]
  split
  · rfl
  · split
    · rfl
    · dsimp only
      split
      · rfl
      · split
        · rfl
        · split <;> rfl

theorem onlinePro_never_multiseat (req : KeyScopeRequest)
    (hk : req.keyClass = .onlinePro)
    (hs : req.seats > 1) :
    verifyKeyScope req = .keyScopeViolation := by
  unfold verifyKeyScope
  rw [hk]
  split
  · rfl
  · split
    · rfl
    · dsimp only
      split
      · rfl
      · have hne : (req.seats != 1) = true := by
          simp only [bne_iff_ne, ne_eq]
          omega
        simp [hne]

theorem onlinePro_never_server (req : KeyScopeRequest)
    (hk : req.keyClass = .onlinePro)
    (hs : req.serverEnabled = true) :
    verifyKeyScope req = .keyScopeViolation := by
  unfold verifyKeyScope
  rw [hk, hs]
  split
  · rfl
  · split
    · rfl
    · rfl

theorem onlinePro_never_over_375d (req : KeyScopeRequest)
    (hk : req.keyClass = .onlinePro)
    (hd : req.validUntil - req.issuedAt > maxOnlineProSeconds) :
    verifyKeyScope req = .keyScopeViolation := by
  unfold verifyKeyScope
  rw [hk]
  split
  · rfl
  · split
    · rfl
    · dsimp only
      split
      · rfl
      · split
        · rfl
        · rfl

theorem dual_key_scope_invariant (req : KeyScopeRequest)
    (hk : req.keyClass = .onlinePro)
    (hviol : req.tier = .enterprise ∨ req.seats > 1 ∨ req.serverEnabled = true ∨
             req.validUntil - req.issuedAt > maxOnlineProSeconds) :
    verifyKeyScope req = .keyScopeViolation := by
  rcases hviol with h | h | h | h
  · exact onlinePro_never_enterprise req hk h
  · exact onlinePro_never_multiseat req hk h
  · exact onlinePro_never_server req hk h
  · exact onlinePro_never_over_375d req hk h

-- ============================================================================
-- 2. Deterministic Time-Window Invariant
-- ============================================================================

inductive TimeWindowResult where
  | okActive
  | okPaymentGrace
  | okPerpetualFallback
  | corruptTimeRange
  | clockBeforeBuild
  | clockBeforeIssuedAt
  | buildNewerThanPerpetual
  | expired
  deriving DecidableEq, Repr

def isTimeWindowOK : TimeWindowResult → Bool
  | .okActive | .okPaymentGrace | .okPerpetualFallback => true
  | _ => false

structure TimeWindowRequest where
  now                   : Int
  buildTimestamp        : Int
  issuedAt              : Int
  validUntil            : Int
  hasGrace              : Bool
  graceUntil            : Int
  hasPerpetual          : Bool
  perpetualMaxBuildDate : Int
  deriving DecidableEq, Repr

def verifyTimeWindow (req : TimeWindowRequest) : TimeWindowResult :=
  if req.validUntil < req.issuedAt then
    .corruptTimeRange
  else if req.now < req.buildTimestamp then
    .clockBeforeBuild
  else if req.now + issuedAtSkewSeconds < req.issuedAt then
    .clockBeforeIssuedAt
  else if req.now ≤ req.validUntil then
    .okActive
  else if req.hasGrace && req.graceUntil ≤ req.validUntil + paymentGraceCapSeconds && req.now ≤ req.graceUntil then
    .okPaymentGrace
  else if req.hasPerpetual then
    if req.buildTimestamp ≤ req.perpetualMaxBuildDate then
      .okPerpetualFallback
    else
      .buildNewerThanPerpetual
  else
    .expired

theorem time_window_ok_implies_bounds (req : TimeWindowRequest)
    (hok : isTimeWindowOK (verifyTimeWindow req) = true) :
    req.issuedAt ≤ req.validUntil ∧
    req.now ≥ req.buildTimestamp ∧
    req.now + issuedAtSkewSeconds ≥ req.issuedAt ∧
    (req.now ≤ req.validUntil ∨
     (req.hasGrace = true ∧ req.graceUntil ≤ req.validUntil + paymentGraceCapSeconds ∧ req.now ≤ req.graceUntil) ∨
     (req.hasPerpetual = true ∧ req.buildTimestamp ≤ req.perpetualMaxBuildDate)) := by
  unfold verifyTimeWindow at hok
  split at hok
  · simp [isTimeWindowOK] at hok
  · split at hok
    · simp [isTimeWindowOK] at hok
    · split at hok
      · simp [isTimeWindowOK] at hok
      · split at hok
        · refine ⟨by omega, by omega, by omega, Or.inl ?_⟩; omega
        · split at hok
          · next h1 h2 h3 h4 h5 =>
            simp only [Bool.and_eq_true, decide_eq_true_eq] at h5
            refine ⟨by omega, by omega, by omega, Or.inr (Or.inl ⟨h5.1.1, h5.1.2, h5.2⟩)⟩
          · split at hok
            · next h1 h2 h3 h4 h5 h6 =>
              split at hok
              · next h7 =>
                refine ⟨by omega, by omega, by omega, Or.inr (Or.inr ⟨h6, h7⟩)⟩
              · simp [isTimeWindowOK] at hok
            · simp [isTimeWindowOK] at hok

theorem time_window_no_grace_exact (req : TimeWindowRequest)
    (hng : req.hasGrace = false) :
    isTimeWindowOK (verifyTimeWindow req) = true ↔
      (req.issuedAt ≤ req.validUntil ∧
       req.now ≥ req.buildTimestamp ∧
       req.now + issuedAtSkewSeconds ≥ req.issuedAt ∧
       (req.now ≤ req.validUntil ∨
        (req.hasPerpetual = true ∧ req.buildTimestamp ≤ req.perpetualMaxBuildDate))) := by
  constructor
  · intro hok
    have hb := time_window_ok_implies_bounds req hok
    rcases hb with ⟨h1, h2, h3, h4⟩
    refine ⟨h1, h2, h3, ?_⟩
    rcases h4 with ha | ⟨hg, _, _⟩ | hp
    · exact Or.inl ha
    · rw [hng] at hg; cases hg
    · exact Or.inr hp
  · rintro ⟨h1, h2, h3, h4⟩
    unfold verifyTimeWindow
    have hc1 : ¬(req.validUntil < req.issuedAt) := by omega
    have hc2 : ¬(req.now < req.buildTimestamp) := by omega
    have hc3 : ¬(req.now + issuedAtSkewSeconds < req.issuedAt) := by omega
    simp only [hc1, hc2, hc3, ↓reduceIte]
    by_cases hle : req.now ≤ req.validUntil
    · simp [hle, isTimeWindowOK]
    · simp only [hle, hng, Bool.false_and, Bool.false_eq_true, ↓reduceIte]
      rcases h4 with ha | ⟨hp, hbp⟩
      · exact absurd ha hle
      · simp [hp, hbp, isTimeWindowOK]

theorem time_window_grace_cap_enforced (req : TimeWindowRequest)
    (hover : req.now > req.validUntil + paymentGraceCapSeconds)
    (hnoperp : ¬(req.hasPerpetual = true ∧ req.buildTimestamp ≤ req.perpetualMaxBuildDate)) :
    isTimeWindowOK (verifyTimeWindow req) = false := by
  cases h : isTimeWindowOK (verifyTimeWindow req)
  · rfl
  · exfalso
    have hb := time_window_ok_implies_bounds req h
    rcases hb with ⟨_, _, _, h4⟩
    rcases h4 with hle | ⟨_, hgc, hng⟩ | hp
    · unfold paymentGraceCapSeconds at hover; omega
    · omega
    · exact hnoperp hp

-- ============================================================================
-- 3. Hybrid PQC Verification Invariant (Ed25519 + ML-DSA-65)
-- ============================================================================

inductive HybridPolicy where
  | legacyEd25519Only
  | hybridRequired
  deriving DecidableEq, Repr

inductive HybridVerifyResult where
  | okLegacy
  | okHybrid
  | badClassicalSig
  | missingPQSig
  | downgradedPQAlg
  | badPQSig
  deriving DecidableEq, Repr

def isHybridOK : HybridVerifyResult → Bool
  | .okLegacy | .okHybrid => true
  | _ => false

structure HybridSigState where
  policy              : HybridPolicy
  hasClassicalSig     : Bool
  classicalValid      : Bool
  hasPQSig            : Bool
  pqAlgorithmIsMLDSA65 : Bool
  pqValid             : Bool
  deriving DecidableEq, Repr

def verifyHybridPolicy (s : HybridSigState) : HybridVerifyResult :=
  if !s.hasClassicalSig || !s.classicalValid then
    .badClassicalSig
  else
    match s.policy with
    | .legacyEd25519Only =>
      .okLegacy
    | .hybridRequired =>
      if !s.hasPQSig then
        .missingPQSig
      else if !s.pqAlgorithmIsMLDSA65 then
        .downgradedPQAlg
      else if !s.pqValid then
        .badPQSig
      else
        .okHybrid

theorem hybrid_pqc_iff (s : HybridSigState)
    (hp : s.policy = .hybridRequired) :
    verifyHybridPolicy s = .okHybrid ↔
      (s.hasClassicalSig = true ∧ s.classicalValid = true ∧
       s.hasPQSig = true ∧ s.pqAlgorithmIsMLDSA65 = true ∧ s.pqValid = true) := by
  cases s with
  | mk pol hc cv hpq alg pqv =>
    cases hp
    cases hc <;> cases cv <;> cases hpq <;> cases alg <;> cases pqv <;>
      simp [verifyHybridPolicy]

theorem hybrid_pqc_fail_closed_stripped_pq (s : HybridSigState)
    (hp : s.policy = .hybridRequired)
    (hstrip : s.hasPQSig = false) :
    isHybridOK (verifyHybridPolicy s) = false := by
  cases s with
  | mk pol hc cv hpq alg pqv =>
    cases hp; cases hstrip
    cases hc <;> cases cv <;> cases alg <;> cases pqv <;>
      rfl

theorem hybrid_pqc_fail_closed_downgraded_pq (s : HybridSigState)
    (hp : s.policy = .hybridRequired)
    (hdowngrade : s.pqAlgorithmIsMLDSA65 = false) :
    isHybridOK (verifyHybridPolicy s) = false := by
  cases s with
  | mk pol hc cv hpq alg pqv =>
    cases hp; cases hdowngrade
    cases hc <;> cases cv <;> cases hpq <;> cases pqv <;>
      rfl

theorem hybrid_pqc_fail_closed_bad_classical (s : HybridSigState)
    (hbad : s.classicalValid = false) :
    isHybridOK (verifyHybridPolicy s) = false := by
  cases s with
  | mk pol hc cv hpq alg pqv =>
    cases hbad
    cases pol <;> cases hc <;> cases hpq <;> cases alg <;> cases pqv <;>
      rfl

theorem hybrid_pqc_fail_closed_bad_pq (s : HybridSigState)
    (hp : s.policy = .hybridRequired)
    (hbad : s.pqValid = false) :
    isHybridOK (verifyHybridPolicy s) = false := by
  cases s with
  | mk pol hc cv hpq alg pqv =>
    cases hp; cases hbad
    cases hc <;> cases cv <;> cases hpq <;> cases alg <;>
      rfl

-- ============================================================================
-- 4. RBAC / Portal-Only Admin Invariant
-- ============================================================================

inductive OrgRole where
  | seatMember
  | portalOnlyOrgAdmin
  | superAdmin
  deriving DecidableEq, Repr

inductive MintAction where
  | mintSeatNplic
  | startTrial
  | desktopExchange
  | desktopRefresh
  | portalManageOrg
  deriving DecidableEq, Repr

inductive PortalAdminCode where
  | okSeatMinted
  | okDesktopAllowed
  | okPortalOnly
  | orgAdminPortalOnly
  | seatQuotaExceeded
  | accountInactive
  | forbiddenRole
  deriving DecidableEq, Repr

structure PortalAdminRequest where
  role          : OrgRole
  action        : MintAction
  orgSeatsUsed  : Nat
  orgSeatQuota  : Nat
  accountActive : Bool
  deriving DecidableEq, Repr

structure PortalAdminDecision where
  allowed   : Bool
  errorCode : PortalAdminCode
  seatDelta : Nat
  deriving DecidableEq, Repr

def verifyPortalAdminMint (req : PortalAdminRequest) : PortalAdminDecision :=
  match req.role with
  | .portalOnlyOrgAdmin =>
    match req.action with
    | .portalManageOrg =>
      if req.accountActive then
        { allowed := true, errorCode := .okPortalOnly, seatDelta := 0 }
      else
        { allowed := false, errorCode := .accountInactive, seatDelta := 0 }
    | .mintSeatNplic | .startTrial | .desktopExchange | .desktopRefresh =>
      { allowed := false, errorCode := .orgAdminPortalOnly, seatDelta := 0 }
  | .seatMember =>
    if !req.accountActive then
      { allowed := false, errorCode := .accountInactive, seatDelta := 0 }
    else
      match req.action with
      | .portalManageOrg =>
        { allowed := false, errorCode := .forbiddenRole, seatDelta := 0 }
      | .mintSeatNplic =>
        if req.orgSeatsUsed < req.orgSeatQuota then
          { allowed := true, errorCode := .okSeatMinted, seatDelta := 1 }
        else
          { allowed := false, errorCode := .seatQuotaExceeded, seatDelta := 0 }
      | .startTrial | .desktopExchange | .desktopRefresh =>
        { allowed := true, errorCode := .okDesktopAllowed, seatDelta := 0 }
  | .superAdmin =>
    if !req.accountActive then
      { allowed := false, errorCode := .accountInactive, seatDelta := 0 }
    else
      match req.action with
      | .portalManageOrg =>
        { allowed := true, errorCode := .okPortalOnly, seatDelta := 0 }
      | .mintSeatNplic =>
        if req.orgSeatsUsed < req.orgSeatQuota then
          { allowed := true, errorCode := .okSeatMinted, seatDelta := 1 }
        else
          { allowed := false, errorCode := .seatQuotaExceeded, seatDelta := 0 }
      | .startTrial | .desktopExchange | .desktopRefresh =>
        { allowed := true, errorCode := .okDesktopAllowed, seatDelta := 0 }

theorem portal_admin_never_mints_seat (req : PortalAdminRequest)
    (hr : req.role = .portalOnlyOrgAdmin)
    (ha : req.action = .mintSeatNplic) :
    (verifyPortalAdminMint req).allowed = false ∧
    (verifyPortalAdminMint req).errorCode = .orgAdminPortalOnly ∧
    (verifyPortalAdminMint req).seatDelta = 0 := by
  unfold verifyPortalAdminMint
  rw [hr, ha]
  exact ⟨rfl, rfl, rfl⟩

theorem portal_admin_never_desktop_or_trial (req : PortalAdminRequest)
    (hr : req.role = .portalOnlyOrgAdmin)
    (ha : req.action ≠ .portalManageOrg) :
    (verifyPortalAdminMint req).allowed = false ∧
    (verifyPortalAdminMint req).errorCode = .orgAdminPortalOnly := by
  cases hact : req.action with
  | portalManageOrg => exact absurd hact ha
  | mintSeatNplic | startTrial | desktopExchange | desktopRefresh =>
    unfold verifyPortalAdminMint
    rw [hr, hact]
    exact ⟨rfl, rfl⟩

theorem portal_admin_consumes_zero_seats (req : PortalAdminRequest)
    (hr : req.role = .portalOnlyOrgAdmin) :
    (verifyPortalAdminMint req).seatDelta = 0 := by
  cases req with
  | mk role action used quota active =>
    cases hr
    cases action <;> cases active <;> rfl

theorem mint_never_exceeds_quota (req : PortalAdminRequest)
    (hpos : (verifyPortalAdminMint req).seatDelta > 0) :
    req.orgSeatsUsed + (verifyPortalAdminMint req).seatDelta ≤ req.orgSeatQuota := by
  cases req with
  | mk role action used quota active =>
    cases role <;> cases active <;> cases action <;>
      simp [verifyPortalAdminMint] at hpos ⊢
    · split at hpos
      · next hlt =>
        simp only [hlt, ↓reduceIte]
        omega
      · simp at hpos
    · split at hpos
      · next hlt =>
        simp only [hlt, ↓reduceIte]
        omega
      · simp at hpos

end Nullpunkt.Formal
