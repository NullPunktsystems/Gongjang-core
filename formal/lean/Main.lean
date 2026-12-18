import Nullpunkt.SecurityInvariants
import Nullpunkt.FFI

open Nullpunkt.Formal
open Nullpunkt.Formal.FFI

private def parseInt (s : String) : Int :=
  s.toInt?.getD 0

private def parseU8 (s : String) : UInt8 :=
  UInt8.ofNat (s.toNat?.getD 0)

private def parseBool (s : String) : Bool :=
  s == "1" || s == "true"

private def splitTokens (line : String) : List String :=
  (line.replace "\r" " ").replace "\n" " " |>.replace "\t" " " |>.splitOn " " |>.filter (· ≠ "")

private def evalLine (line : String) : String :=
  let parts := splitTokens line
  match parts with
  | ["K", kc, tr, seats, srv, iss, val, minEp, hp, pm, hg, gu, inf] =>
    let res := verifyKeyScope {
      keyClass := keyClassOfU8 (parseU8 kc)
      tier := tierOfU8 (parseU8 tr)
      seats := parseInt seats
      serverEnabled := parseBool srv
      issuedAt := parseInt iss
      validUntil := parseInt val
      minEpoch := parseInt minEp
      hasPerpetual := parseBool hp
      perpetualMax := parseInt pm
      hasGrace := parseBool hg
      graceUntil := parseInt gu
      infinite := parseBool inf
    }
    toString (keyScopeResultToU8 res)
  | ["T", now, bt, iss, val, hg, gu, hp, pm] =>
    let res := verifyTimeWindow {
      now := parseInt now
      buildTimestamp := parseInt bt
      issuedAt := parseInt iss
      validUntil := parseInt val
      hasGrace := parseBool hg
      graceUntil := parseInt gu
      hasPerpetual := parseBool hp
      perpetualMaxBuildDate := parseInt pm
    }
    toString (timeWindowResultToU8 res)
  | ["H", pol, hc, cv, hpq, alg, pqv] =>
    let res := verifyHybridPolicy {
      policy := hybridPolicyOfU8 (parseU8 pol)
      hasClassicalSig := parseBool hc
      classicalValid := parseBool cv
      hasPQSig := parseBool hpq
      pqAlgorithmIsMLDSA65 := parseBool alg
      pqValid := parseBool pqv
    }
    toString (hybridResultToU8 res)
  | ["P", role, act, used, quota, active] =>
    let dec := verifyPortalAdminMint {
      role := orgRoleOfU8 (parseU8 role)
      action := mintActionOfU8 (parseU8 act)
      orgSeatsUsed := (used.toNat?.getD 0)
      orgSeatQuota := (quota.toNat?.getD 0)
      accountActive := parseBool active
    }
    let a := if dec.allowed then "1" else "0"
    s!"{a} {portalAdminCodeToU8 dec.errorCode} {dec.seatDelta}"
  | _ => "ERR"

def main : IO Unit := do
  let stdin ← IO.getStdin
  let stdout ← IO.getStdout
  let mut out : Array String := #[]
  repeat do
    let line ← stdin.getLine
    if line.isEmpty then
      break
    let parts := splitTokens line
    if !parts.isEmpty then
      out := out.push (evalLine line)
  stdout.putStr (String.intercalate "\n" out.toList)
  if !out.isEmpty then
    stdout.putStr "\n"
  stdout.flush
