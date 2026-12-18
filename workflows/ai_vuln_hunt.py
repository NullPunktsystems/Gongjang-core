"""
5-Phase Antigravity Dynamic Security Workflow (ai_vuln_hunt.py).

Uses injected run_workflow primitives ONLY:
phase, parallel, pipeline, agent, call_tool, log, args, ToolError.
Zero stdout printing; zero top-level return.
"""

TARGET_PATH = args.get("target", ".")
MAX_SLICE_LOC = int(args.get("max_slice_loc", 3000))
AUTO_PATCH = bool(args.get("auto_patch", True))

SLICE_SCHEMA = {
    "type": "object",
    "properties": {
        "slices": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "name": {"type": "string"},
                    "files": {"type": "array", "items": {"type": "string"}},
                    "trust_boundary": {"type": "string"},
                },
                "required": ["name", "files", "trust_boundary"],
            },
        },
        "unicode_alerts": {"type": "array", "items": {"type": "string"}},
    },
    "required": ["slices", "unicode_alerts"],
}

TRIAGE_SCHEMA = {
    "type": "object",
    "properties": {
        "slice": {"type": "string"},
        "hypotheses": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "id": {"type": "string"},
                    "severity": {"type": "string", "enum": ["P0", "P1", "P2", "P3"]},
                    "cwe": {"type": "string"},
                    "location": {"type": "string"},
                    "summary": {"type": "string"},
                    "preconditions": {"type": "string"},
                },
                "required": ["id", "severity", "cwe", "location", "summary", "preconditions"],
            },
        },
        "discarded": {"type": "array", "items": {"type": "string"}},
    },
    "required": ["slice", "hypotheses", "discarded"],
}

VERIFY_SCHEMA = {
    "type": "object",
    "properties": {
        "id": {"type": "string"},
        "status": {
            "type": "string",
            "enum": ["VERIFIED", "FALSE_POSITIVE", "UNVERIFIABLE_STATIC"],
        },
        "pov_test": {"type": "string"},
        "evidence": {"type": "string"},
    },
    "required": ["id", "status", "pov_test", "evidence"],
}

PATCH_SCHEMA = {
    "type": "object",
    "properties": {
        "id": {"type": "string"},
        "red_to_green": {"type": "boolean"},
        "files_changed": {"type": "array", "items": {"type": "string"}},
        "variants_checked": {"type": "integer"},
        "gates_passed": {"type": "boolean"},
        "notes": {"type": "string"},
    },
    "required": [
        "id",
        "red_to_green",
        "files_changed",
        "variants_checked",
        "gates_passed",
        "notes",
    ],
}

REPORT_SCHEMA = {
    "type": "object",
    "properties": {
        "gate_pass": {"type": "boolean"},
        "blocking_count": {"type": "integer"},
        "summary": {"type": "string"},
    },
    "required": ["gate_pass", "blocking_count", "summary"],
}


async def run_security_audit():
    # Phase 1: Scope & Surface Mapping
    phase("1. Scope & Surface Mapping")
    log(f"Mapping attack surface for target={TARGET_PATH} (max {MAX_SLICE_LOC} LOC/slice)")
    scope = await agent(
        (
            f"Map security-relevant files under '{TARGET_PATH}' into disjoint review slices "
            f"of <= {MAX_SLICE_LOC} LOC each. Identify trust boundaries (parsers, crypto/PQC, "
            f"auth, IPC, web templates, Lean-4 proofs) and flag any zero-width/bidi Unicode."
        ),
        schema=SLICE_SCHEMA,
        role="Surface Mapper",
        type_name="security-triager",
        model="flash",
    )
    slices = scope.get("slices", [])
    log(f"Discovered {len(slices)} slices; unicode_alerts={len(scope.get('unicode_alerts', []))}")

    # Phase 2: Parallel Static Triage
    phase("2. Parallel Static Triage")
    triage_results = await parallel(
        slices,
        lambda s: agent(
            (
                f"Triage slice '{s['name']}' (boundary: {s['trust_boundary']}) covering files: "
                f"{', '.join(s['files'])}. Apply .agents/rules/security-audit-guardrails.md and "
                f"CWE/OWASP matrix. Check caller invariants; emit HYPOTHESIS or DISCARDED."
            ),
            schema=TRIAGE_SCHEMA,
            role=f"Triage: {s['name']}",
            type_name="security-triager",
            model="flash",
        ),
    )

    hypotheses = []
    for res in triage_results:
        for h in res.get("hypotheses", []):
            if h.get("severity") in ("P0", "P1", "P2"):
                hypotheses.append(h)
    log(f"Triaged {len(hypotheses)} actionable hypotheses (P0-P2)")

    # Phase 3: Sandboxed Defensive PoV Verification (isolated branch)
    phase("3. Defensive PoV Verification")
    verifications = await parallel(
        hypotheses,
        lambda h: agent(
            (
                f"Verify hypothesis {h['id']} ({h['severity']} {h['cwe']}) at {h['location']}: "
                f"{h['summary']}. Preconditions: {h['preconditions']}. "
                f"Write a minimal non-weaponized local regression/PoV test and classify as "
                f"VERIFIED, FALSE_POSITIVE, or UNVERIFIABLE_STATIC."
            ),
            schema=VERIFY_SCHEMA,
            role=f"Verify: {h['id']}",
            type_name="exploit-verifier",
            workspace="branch",
            model="pro",
        ),
    )

    verified = [v for v in verifications if v.get("status") == "VERIFIED"]
    log(f"Verified {len(verified)}/{len(hypotheses)} hypotheses")

    # Phase 4: Minimal Patch & Red-to-Green Validation (isolated branch)
    phase("4. Patch & Red-to-Green Validation")
    patch_results = []
    if AUTO_PATCH and verified:
        patch_results = await pipeline(
            verified,
            lambda v: agent(
                (
                    f"Implement minimal root-cause patch for VERIFIED finding {v['id']} "
                    f"(PoV: {v['pov_test']}, evidence: {v['evidence']}). Confirm Red-to-Green, "
                    f"sweep for variants, and run nix develop go vet / go test -race / archcheck."
                ),
                schema=PATCH_SCHEMA,
                role=f"Patch: {v['id']}",
                type_name="patch-validator",
                workspace="branch",
                model="pro",
            ),
        )
    else:
        log("Skipping auto-patch phase (no verified findings or auto_patch=False)")

    # Phase 5: Final Gate Report
    phase("5. Final Gate Report")
    report = await agent(
        (
            f"Synthesize final security gate decision for target '{TARGET_PATH}'. "
            f"Verified findings: {verified}. Patch results: {patch_results}. "
            f"Gate fails ONLY if any P0/P1 VERIFIED finding lacks a passing Red-to-Green patch."
        ),
        schema=REPORT_SCHEMA,
        role="Gate Synthesizer",
        model="flash",
    )
    log(
        f"Gate pass={report['gate_pass']} blocking={report['blocking_count']}: "
        f"{report['summary']}"
    )
    return report


import asyncio


def _dispatch():
    try:
        loop = asyncio.get_running_loop()
        return loop.create_task(run_security_audit())
    except RuntimeError:
        return asyncio.run(run_security_audit())
    except ToolError as exc:
        log(f"Workflow aborted by ToolError in {exc.tool}: {exc.message}")
        raise


_task = _dispatch()
