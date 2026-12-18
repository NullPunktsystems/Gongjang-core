//go:build lean_ffi

package formal

/*
#cgo CFLAGS: -I../../formal/lean/.lake/build/ir
#include <stdint.h>
#include <lean/lean.h>

extern void lean_initialize_runtime_module(void);
extern lean_object* initialize_Nullpunkt_FFI(uint8_t builtin, lean_object* w);

extern uint8_t np_lean_verify_key_scope(
    uint8_t keyClass, uint8_t tier, int64_t seats, uint8_t serverEnabled,
    int64_t issuedAt, int64_t validUntil, int64_t minEpoch,
    uint8_t hasPerpetual, int64_t perpetualMax,
    uint8_t hasGrace, int64_t graceUntil, uint8_t infinite);

extern uint8_t np_lean_verify_time_window(
    int64_t now, int64_t buildTs, int64_t issuedAt, int64_t validUntil,
    uint8_t hasGrace, int64_t graceUntil,
    uint8_t hasPerpetual, int64_t perpetualMax);

extern uint8_t np_lean_verify_hybrid_policy(
    uint8_t policy, uint8_t hasClassical, uint8_t classicalValid,
    uint8_t hasPQ, uint8_t pqIsMLDSA65, uint8_t pqValid);

extern uint32_t np_lean_verify_portal_admin_mint(
    uint8_t role, uint8_t action, uint32_t seatsUsed, uint32_t seatQuota,
    uint8_t accountActive);

static void np_lean_init(void) {
    lean_initialize_runtime_module();
    lean_object* res = initialize_Nullpunkt_FFI(1, lean_io_mk_world());
    if (lean_io_result_is_ok(res)) {
        lean_dec_ref(res);
    }
    lean_io_mark_end_initialization();
}
*/
import "C"

import "sync"

var leanInitOnce sync.Once

func initLeanRuntime() {
	leanInitOnce.Do(func() {
		C.np_lean_init()
	})
}

func b2u8(b bool) C.uint8_t {
	if b {
		return 1
	}
	return 0
}

// LeanFFIEnabled reports whether the native Lean 4 C-ABI bridge is compiled in.
// To compile with this bridge, run `cd formal/lean && lake build`, then build Go
// with `-tags lean_ffi` and CGO_CFLAGS/CGO_LDFLAGS pointing to Lean's include/lib
// directories and formal/lean/.lake/build/lib.
func LeanFFIEnabled() bool {
	return true
}

// FFIVerifyKeyScope invokes the Lean 4 @[export np_lean_verify_key_scope] C-ABI function.
func FFIVerifyKeyScope(req KeyScopeRequest) KeyScopeResult {
	initLeanRuntime()
	r := C.np_lean_verify_key_scope(
		C.uint8_t(req.KeyClass),
		C.uint8_t(req.Tier),
		C.int64_t(req.Seats),
		b2u8(req.ServerEnabled),
		C.int64_t(req.IssuedAt),
		C.int64_t(req.ValidUntil),
		C.int64_t(req.MinEpoch),
		b2u8(req.HasPerpetual),
		C.int64_t(req.PerpetualMax),
		b2u8(req.HasGrace),
		C.int64_t(req.GraceUntil),
		b2u8(req.Infinite),
	)
	return KeyScopeResult(r)
}

// FFIVerifyTimeWindow invokes the Lean 4 @[export np_lean_verify_time_window] C-ABI function.
func FFIVerifyTimeWindow(req TimeWindowRequest) TimeWindowResult {
	initLeanRuntime()
	r := C.np_lean_verify_time_window(
		C.int64_t(req.Now),
		C.int64_t(req.BuildTimestamp),
		C.int64_t(req.IssuedAt),
		C.int64_t(req.ValidUntil),
		b2u8(req.HasGrace),
		C.int64_t(req.GraceUntil),
		b2u8(req.HasPerpetual),
		C.int64_t(req.PerpetualMaxBuildDate),
	)
	return TimeWindowResult(r)
}

// FFIVerifyHybridPolicy invokes the Lean 4 @[export np_lean_verify_hybrid_policy] C-ABI function.
func FFIVerifyHybridPolicy(s HybridSigState) HybridVerifyResult {
	initLeanRuntime()
	r := C.np_lean_verify_hybrid_policy(
		C.uint8_t(s.Policy),
		b2u8(s.HasClassicalSig),
		b2u8(s.ClassicalValid),
		b2u8(s.HasPQSig),
		b2u8(s.PQAlgorithmIsMLDSA65),
		b2u8(s.PQValid),
	)
	return HybridVerifyResult(r)
}

// FFIVerifyPortalAdminMint invokes the Lean 4 @[export np_lean_verify_portal_admin_mint] C-ABI function.
func FFIVerifyPortalAdminMint(req PortalAdminRequest) PortalAdminDecision {
	initLeanRuntime()
	packed := uint32(C.np_lean_verify_portal_admin_mint(
		C.uint8_t(req.Role),
		C.uint8_t(req.Action),
		C.uint32_t(req.OrgSeatsUsed),
		C.uint32_t(req.OrgSeatQuota),
		b2u8(req.AccountActive),
	))
	return PortalAdminDecision{
		Allowed:   (packed & 1) != 0,
		ErrorCode: PortalAdminCode((packed >> 1) & 0x7F),
		SeatDelta: (packed >> 8) & 0xFF,
	}
}
