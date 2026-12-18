import Nullpunkt.SecurityInvariants

/-!
# Axiom Verification Gate

Compiling this module via `lake build` prints the complete axiom footprint
of every Nullpunkt security theorem. Only Lean's standard core axioms
(`propext`, `Classical.choice`, `Quot.sound`) or zero axioms are permitted;
`sorryAx` or any custom axiom MUST fail CI.
-/

#print axioms Nullpunkt.Formal.onlinePro_never_enterprise
#print axioms Nullpunkt.Formal.onlinePro_never_multiseat
#print axioms Nullpunkt.Formal.onlinePro_never_server
#print axioms Nullpunkt.Formal.onlinePro_never_over_375d
#print axioms Nullpunkt.Formal.dual_key_scope_invariant
#print axioms Nullpunkt.Formal.time_window_ok_implies_bounds
#print axioms Nullpunkt.Formal.time_window_no_grace_exact
#print axioms Nullpunkt.Formal.time_window_grace_cap_enforced
#print axioms Nullpunkt.Formal.hybrid_pqc_iff
#print axioms Nullpunkt.Formal.hybrid_pqc_fail_closed_stripped_pq
#print axioms Nullpunkt.Formal.hybrid_pqc_fail_closed_downgraded_pq
#print axioms Nullpunkt.Formal.hybrid_pqc_fail_closed_bad_classical
#print axioms Nullpunkt.Formal.hybrid_pqc_fail_closed_bad_pq
#print axioms Nullpunkt.Formal.portal_admin_never_mints_seat
#print axioms Nullpunkt.Formal.portal_admin_never_desktop_or_trial
#print axioms Nullpunkt.Formal.portal_admin_consumes_zero_seats
#print axioms Nullpunkt.Formal.mint_never_exceeds_quota
