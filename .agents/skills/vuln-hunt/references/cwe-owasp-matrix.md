# CWE / OWASP & Nullpunkt Security Matrix

Reference matrix for `security-triager`, `exploit-verifier`, and `patch-validator`.

## 1. CWE Top 25 / KEV & OWASP Top 10:2025 Focus

| Category | CWE / OWASP | Nullpunkt Attack Surface | What to Verify |
| :--- | :--- | :--- | :--- |
| Path Traversal & Archive Slip | CWE-22, CWE-59 | STEP/IGES/TDP/ZIP/vault exporters & loaders | Reject `..`, absolute escapes, and symlink escapes before open/create/truncate. |
| Injection & Command Exec | CWE-78, CWE-89, A03:2025 | `exec.Command`, SQLite WAL queries, MCP tools | Parameterized SQL only; fixed arg arrays (never `sh -c` on untrusted input). |
| XSS & DOM Injection | CWE-79, A03:2025 | `nullpunkt-web` (`account.html`, `admin.html`, `src/`) | Strict CSP, `0` unsafe `innerHTML` / `outerHTML` / `document.write` on untrusted data. |
| Auth, Session & RBAC | CWE-287, CWE-862, A01/A07:2025 | `np-license-api`, WebAuthn, TOTP, Org-Admin | Fail-closed 2FA, `403 org_admin_portal_only`, constant-time token compare, CSRF/origin checks. |
| Deserialization & Resource Exhaustion | CWE-400, CWE-502, CWE-770 | CAD/ZIP/JSON/gzip/protobuf parsers, IPC | Enforce `io.LimitReader`, decompressed size caps, max recursion/entity counts, finite floats (`!NaN`/`!Inf`). |
| Cryptographic Failures | CWE-327, CWE-347, A02:2025 | `pkg/crypto/pqc`, `.nplic`, `.aperture` vaults | No classical-only downgrade, authenticated AEAD, Argon2id params, signature domain separation. |
| Prompt Injection & Supply Chain | LLM01:2025, A08:2025 | Agent configs, skills, comments, `flake.lock` | Zero-width/bidi Unicode scan, untrusted-data boundary, pinned hashes. |

## 2. Hybrid PQC Verification & Downgrade Checks
- **Key Exchange:** Verify `ML-KEM-768+X25519` hybrid KEM and TLS 1.3 `X25519MLKEM768` curve preference. Flag any fallback that silently drops ML-KEM-768.
- **Dual Signatures:** Verify both `Ed25519` AND `ML-DSA-65` signatures are validated on `.nplic` licenses and TDP/STEP sign-off envelopes (logical AND, never OR).
- **KDF & Vaults:** Verify Argon2id parameters meet minimum memory/time bounds and nonces are never reused across encryptions.

## 3. Lean-4 Formal Verification Invariant Drift
- Confirm `0 sorry` and `0 custom axiom` across all `.lean` files.
- Confirm exported theorems match the runtime preconditions enforced in Go (`Validate()` bounds, finite-value checks, positive dimensions).
- Confirm default Go builds remain `CGO_ENABLED=0` and any Lean FFI code is gated behind `//go:build lean_ffi`.

## 4. Go `goja` Sandbox & CAD/ZIP Parser Hazards
- **`goja` JS Runtime:** Ensure interrupt/timeout watchdog is armed (`vm.Interrupt`), memory/call-stack depth is bounded, and no host filesystem/network/exec bindings are exposed to untrusted scripts.
- **CAD / STEP / ZIP / Gzip Parsers:** Check for zip-bomb expansion ratios, unbounded slice preallocation from untrusted length prefixes (`make([]T, headerLen)`), integer overflow on 32/64-bit conversions, and `NaN`/`Inf`/negative dimensions reaching physics or geometry kernels.
- **IPC (`appmesh` / Unix Sockets):** Verify socket permissions (`0600`), SHA-256 deduplication, sender guards, and bounded frame sizes.
