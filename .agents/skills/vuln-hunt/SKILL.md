---
name: vuln-hunt
description: "Structured security vulnerability hunting, CWE/OWASP triage, defensive PoV verification, and Red-to-Green patch validation for Nullpunkt repositories. NOT for routine feature development, general refactoring, UI styling, or non-security bug fixes."
---

# Vulnerability Hunting & Patch Validation (`vuln-hunt`)

Use this skill when running a targeted security audit, triaging a suspected vulnerability, verifying a defensive Proof of Vulnerability (PoV), or validating a security patch.

## When NOT to Use
- Routine feature implementation or product engineering.
- Non-security refactoring, performance tuning, or UI polish.
- General documentation updates unrelated to security controls.

## Prerequisites
- Load `.agents/rules/security-audit-guardrails.md` and observe all guardrails (Untrusted-Data Boundary, Rule of Two, Evidence-First, Context Hygiene, Nullpunkt Invariants).
- Consult [references/cwe-owasp-matrix.md](references/cwe-owasp-matrix.md) for Nullpunkt-specific vulnerability classes, PQC checks, Lean-4 invariant drift, and Go parser/sandbox hazards.

## 5-Phase Audit Workflow

### Phase 1: Scope & Surface Mapping
1. Enumerate target files and trust boundaries (CLI/MCP inputs, HTTP/IPC handlers, CAD/ZIP/JSON/STEP parsers, `goja` JS sandboxes, crypto/vault/license boundaries, web templates).
2. Partition the target into review slices of `<= 3,000` LOC each.
3. Scan for deceptive Unicode (zero-width/bidi controls) and Gate-0 / `internal_research` boundary violations.

### Phase 2: Triage (`security-triager`)
1. Inspect each slice against the CWE Top 25, OWASP Top 10:2025, and Nullpunkt invariants.
2. Check caller invariants before raising a finding.
3. Classify each candidate as `HYPOTHESIS` or `DISCARDED` with exact `file:line`, CWE ID, severity (`P0`-`P3`), and exploit preconditions.

### Phase 3: Defensive PoV Verification (`exploit-verifier`)
1. Work in an isolated git branch/worktree (`workspace="branch"`).
2. Write a minimal, non-weaponized Go unit test or local reproducer demonstrating the failure (crash, bypass, traversal, NaN/Inf state corruption, or PQC downgrade).
3. Classify each hypothesis as `VERIFIED`, `FALSE_POSITIVE`, or `UNVERIFIABLE_STATIC`.

### Phase 4: Minimal Patch & Red-to-Green Validation (`patch-validator`)
1. In an isolated branch/worktree, implement the smallest clean fix addressing the root cause.
2. Confirm Red-to-Green: the PoV test fails before the patch and passes after.
3. Run a variant sweep across the repo to ensure sibling call sites are not vulnerable to the same bug class.
4. Run deterministic gates inside `nix develop --command ...`:
   - `go vet ./...`
   - `go test -race -count=1 ./...`
   - `go test -race -count=1 ./internal/archcheck/...`
   - `CGO_ENABLED=0` headless build check
   - Lean-4 `0 sorry` / `0 custom axiom` check (when proofs or `lean_ffi` are touched)

### Phase 5: Report & Gate Decision
1. Emit a structured summary listing only `VERIFIED` findings with severity, CWE, `file:line`, patch status, and variant-sweep results.
2. Gate CI/merge strictly on unresolved `P0` or `P1` `VERIFIED` findings.
