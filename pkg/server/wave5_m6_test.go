package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func genEd25519KeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	return pub, priv
}

func TestWave5_RBACProtectedMainApprovalAndAuditExport(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	srv, ts := newTestServer(t, func(cfg *Config) {
		cfg.DataDir = t.TempDir()
		cfg.RequireProtectedMain = true
		cfg.Now = func() time.Time { return t0 }
		cfg.Users = []UserSeed{
			{Username: "lead", Password: "pw1", DisplayName: "Lead Reviewer", Role: Role("Lead-Reviewer")},
			{Username: "eng", Password: "pw2", DisplayName: "Engineer", Role: Role("Engineer")},
			{Username: "view", Password: "pw3", DisplayName: "Viewer", Role: Role("Viewer")},
		}
	})
	_ = srv
	ctx := context.Background()

	lead := loginClient(t, ts.URL, "lead", "pw1")
	eng := loginClient(t, ts.URL, "eng", "pw2")
	view := loginClient(t, ts.URL, "view", "pw3")

	// Viewer is strictly read-only.
	if _, err := view.CreateProject(ctx, CreateProjectRequest{Name: "Blocked"}); err == nil {
		t.Fatal("expected Viewer CreateProject to fail with 403")
	}

	// Engineer creates a project, then tries to mutate protected main directly -> must fail 403.
	snap, err := eng.CreateProject(ctx, CreateProjectRequest{
		ID:       "wing-assy",
		Name:     "Wing Assembly",
		Document: json.RawMessage(`{"meta":{"name":"Wing Assembly"},"span_m":11.0}`),
	})
	if err != nil {
		t.Fatalf("eng CreateProject: %v", err)
	}

	var ae *APIError
	_, err = eng.SubmitCommand(ctx, snap.ID, CommandEnvelope{
		BaseRevision: snap.Revision,
		Op:           "patch",
		Payload:      json.RawMessage(`{"span_m":12.5}`),
	})
	if !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Fatalf("expected 403 on Engineer direct live command to protected main, got %v", err)
	}

	branches, err := eng.ListBranches(ctx, snap.ID)
	if err != nil || len(branches) == 0 {
		t.Fatalf("ListBranches: %v", err)
	}
	mainHead := branches[0].HeadCommitID

	_, err = eng.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "main",
		ParentID: mainHead,
		Message:  "Unapproved direct push to main",
		Snapshot: json.RawMessage(`{"meta":{"name":"Wing Assembly"},"span_m":12.5}`),
	})
	if !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Fatalf("expected 403 on Engineer direct commit to protected main, got %v", err)
	}

	// Engineer pushes feature branch and opens a revision review request.
	if _, err := eng.CreateBranch(ctx, snap.ID, CreateBranchRequest{
		Name:       "feat/span-12m",
		FromBranch: "main",
	}); err != nil {
		t.Fatalf("eng CreateBranch: %v", err)
	}
	featCommit, err := eng.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "feat/span-12m",
		ParentID: mainHead,
		Message:  "Increase wingspan to 12.5 m",
		Snapshot: json.RawMessage(`{"meta":{"name":"Wing Assembly"},"span_m":12.5}`),
	})
	if err != nil {
		t.Fatalf("eng CreateCommit on feature branch: %v", err)
	}

	// Direct Engineer merge into main must also fail 403.
	_, err = eng.MergeBranch(ctx, snap.ID, MergeBranchRequest{
		SourceBranch: "feat/span-12m",
		TargetBranch: "main",
	})
	if !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Fatalf("expected 403 on Engineer direct merge into protected main, got %v", err)
	}

	rr, err := eng.CreateReview(ctx, snap.ID, CreateReviewRequestInput{
		SourceBranch: "feat/span-12m",
		TargetBranch: "main",
		Title:        "Approve 12.5 m wingspan revision",
	})
	if err != nil || rr.Status != ReviewStatusOpen || rr.SourceCommitID != featCommit.Commit.CommitID {
		t.Fatalf("CreateReview = %+v, err=%v", rr, err)
	}

	// Engineer cannot self-approve or merge the review request.
	if _, err := eng.DecideReview(ctx, snap.ID, rr.ID, ReviewDecisionInput{Decision: "approved"}); !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Fatalf("expected 403 on Engineer self-approval, got %v", err)
	}
	// Lead-Reviewer cannot merge an unapproved review request.
	if _, err := lead.MergeApprovedReview(ctx, snap.ID, rr.ID); !errors.As(err, &ae) || ae.Status != http.StatusConflict {
		t.Fatalf("expected 409 on merging unapproved review, got %v", err)
	}

	// Lead-Reviewer approves and merges into protected main.
	approved, err := lead.DecideReview(ctx, snap.ID, rr.ID, ReviewDecisionInput{
		Decision: "approved",
		Comment:  "Aero & structural loads verified",
	})
	if err != nil || approved.Status != ReviewStatusApproved {
		t.Fatalf("lead DecideReview: %+v, err=%v", approved, err)
	}
	merged, err := lead.MergeApprovedReview(ctx, snap.ID, rr.ID)
	if err != nil || merged.Status != ReviewStatusMerged || merged.MergeCommitID == "" {
		t.Fatalf("lead MergeApprovedReview: %+v, err=%v", merged, err)
	}

	updatedSnap, err := view.GetSnapshot(ctx, snap.ID)
	if err != nil || !strings.Contains(string(updatedSnap.Document), `"span_m":12.5`) {
		t.Fatalf("expected main document updated after Lead-Reviewer merge, got %s (err=%v)", string(updatedSnap.Document), err)
	}

	// Non-reviewer cannot export audit log; Lead-Reviewer exports deterministic JSON & CSV.
	if _, err := eng.ExportAuditLog(ctx, "json", ""); !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Fatalf("expected 403 on Engineer audit export, got %v", err)
	}

	jsonBytes, err := lead.ExportAuditLog(ctx, "json", "")
	if err != nil {
		t.Fatalf("ExportAuditLog json: %v", err)
	}
	var auditEnv AuditExportEnvelope
	if err := json.Unmarshal(jsonBytes, &auditEnv); err != nil {
		t.Fatalf("unmarshal audit export: %v", err)
	}
	if auditEnv.Schema != AuditExportSchema || !auditEnv.ChainValid || len(auditEnv.Events) < 6 {
		t.Fatalf("unexpected audit export envelope: %+v", auditEnv)
	}
	if err := VerifyAuditChain(auditEnv.Events); err != nil {
		t.Fatalf("VerifyAuditChain failed on clean export: %v", err)
	}
	// Mutating any field in the chain breaks verification.
	tampered := make([]AuditEvent, len(auditEnv.Events))
	copy(tampered, auditEnv.Events)
	tampered[1].Action = "tampered.action"
	if err := VerifyAuditChain(tampered); err == nil {
		t.Fatal("expected VerifyAuditChain to detect tampered event")
	}

	csvBytes, err := lead.ExportAuditLog(ctx, "csv", snap.ID)
	if err != nil {
		t.Fatalf("ExportAuditLog csv: %v", err)
	}
	rows, err := csv.NewReader(bytes.NewReader(csvBytes)).ReadAll()
	if err != nil || len(rows) < 5 || rows[0][0] != "seq" || rows[0][11] != "hash" {
		t.Fatalf("unexpected CSV audit rows (len=%d, err=%v)", len(rows), err)
	}
}

func TestWave5_DesignSignOffContractB(t *testing.T) {
	signerPub, signerPriv := genEd25519KeyPair(t)
	roguePub, roguePriv := genEd25519KeyPair(t)
	ciPub, ciPriv := genEd25519KeyPair(t)

	dir := t.TempDir()
	stepFile := filepath.Join(dir, "wing_rev4.step")
	tdpZip := filepath.Join(dir, "wing_rev4_tdp.zip")
	tdpDir := filepath.Join(dir, "tdp_extracted")
	if err := os.MkdirAll(filepath.Join(tdpDir, "drawings"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stepFile, []byte("ISO-10303-21;\nHEADER;\nENDSEC;\nDATA;\n#1=CARTESIAN_POINT('',(0.,0.,0.));\nENDSEC;\nEND-ISO-10303-21;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tdpZip, []byte("PK-TDP-BUNDLE-BYTES-REV4"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tdpDir, "bom.csv"), []byte("part,qty\nspar,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tdpDir, "drawings", "sheet1.dxf"), []byte("0\nSECTION\n2\nHEADER\n0\nENDSEC\n0\nEOF\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Traversal rejection.
	if _, _, _, err := ComputeBundleDigests("../escape.step", tdpZip); err == nil {
		t.Fatal("expected '..' path traversal to be rejected")
	}

	// Deterministic directory TDP digest as well as archive TDP digest.
	_, dirTDPSHA1, _, err := ComputeBundleDigests(stepFile, tdpDir)
	if err != nil {
		t.Fatalf("ComputeBundleDigests dir: %v", err)
	}
	_, dirTDPSHA2, _, err := ComputeBundleDigests(stepFile, tdpDir)
	if err != nil || dirTDPSHA1 != dirTDPSHA2 {
		t.Fatalf("expected deterministic TDP directory digest, got %s vs %s (%v)", dirTDPSHA1, dirTDPSHA2, err)
	}

	stepSHA, tdpSHA, bundleSHA, err := ComputeBundleDigests(stepFile, tdpZip)
	if err != nil {
		t.Fatalf("ComputeBundleDigests: %v", err)
	}
	now := time.Date(2026, 12, 17, 13, 0, 0, 0, time.UTC)
	env, err := SignDesignBundle(signerPriv, SignDesignBundleInput{
		ProjectID:  "wing-assy",
		Revision:   "rev_0004",
		StepSHA256: stepSHA,
		TDPSHA256:  tdpSHA,
		SignerID:   "lead.aerostructures",
		SignerRole: string(RoleLeadReviewer),
		AuthMethod: SignOffAuthPasskeyEd25519,
		SignedAt:   now,
	})
	if err != nil {
		t.Fatalf("SignDesignBundle: %v", err)
	}
	if env.Schema != DesignSignOffSchema || env.Standard != DefaultSignOffStandard || env.BundleSHA256 != bundleSHA {
		t.Fatalf("unexpected sign-off envelope: %+v", env)
	}
	if err := VerifyDesignSignOffFiles(env, stepFile, tdpZip, signerPub); err != nil {
		t.Fatalf("VerifyDesignSignOffFiles valid: %v", err)
	}

	// Wrong trusted public key rejected.
	if err := VerifyDesignSignOffFiles(env, stepFile, tdpZip, roguePub); !errors.Is(err, ErrSignOffUntrustedSigner) {
		t.Fatalf("expected ErrSignOffUntrustedSigner, got %v", err)
	}

	// Forged signature rejected.
	forgedEnv, _ := SignDesignBundle(roguePriv, SignDesignBundleInput{
		ProjectID:  "wing-assy",
		Revision:   "rev_0004",
		StepSHA256: stepSHA,
		TDPSHA256:  tdpSHA,
		SignerID:   "lead.aerostructures",
		SignerRole: string(RoleLeadReviewer),
		SignedAt:   now,
	})
	forgedEnv.PublicKeyB64 = env.PublicKeyB64
	if err := VerifyDesignSignOff(forgedEnv, stepSHA, tdpSHA, signerPub); !errors.Is(err, ErrSignOffInvalidSignature) {
		t.Fatalf("expected ErrSignOffInvalidSignature, got %v", err)
	}

	// 1-byte tampered STEP rejected.
	tamperedStep := filepath.Join(dir, "tampered.step")
	if err := os.WriteFile(tamperedStep, []byte("ISO-10303-21;\nTAMPERED;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyDesignSignOffFiles(env, tamperedStep, tdpZip, signerPub); !errors.Is(err, ErrSignOffDigestMismatch) {
		t.Fatalf("expected ErrSignOffDigestMismatch on tampered STEP, got %v", err)
	}

	// Server HTTP sign-off recording & CI verification endpoint.
	_, ts := newTestServer(t, func(cfg *Config) {
		cfg.RequireProtectedMain = true
		cfg.Now = func() time.Time { return now }
		cfg.TrustedSignOffKeys = map[string]ed25519.PublicKey{
			"lead.aerostructures": signerPub,
		}
		cfg.CIServicePublicKeys = []ed25519.PublicKey{ciPub}
		cfg.Users = []UserSeed{
			{Username: "lead", Password: "pw1", Role: RoleLeadReviewer},
			{Username: "eng", Password: "pw2", Role: RoleEngineer},
		}
	})
	ctx := context.Background()
	lead := loginClient(t, ts.URL, "lead", "pw1")
	eng := loginClient(t, ts.URL, "eng", "pw2")

	if _, err := lead.CreateProject(ctx, CreateProjectRequest{ID: "wing-assy", Name: "Wing Assembly"}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.RecordDesignSignOff(ctx, "wing-assy", env); err == nil {
		t.Fatal("expected Engineer sign-off recording to fail 403")
	}
	rec, err := lead.RecordDesignSignOff(ctx, "wing-assy", env)
	if err != nil || rec.BundleSHA256 != bundleSHA {
		t.Fatalf("lead RecordDesignSignOff: %+v, err=%v", rec, err)
	}
	listed, err := eng.ListDesignSignOffs(ctx, "wing-assy")
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListDesignSignOffs: %+v, err=%v", listed, err)
	}

	// CI token with signoff:verify verifies via POST /api/v1/signoff/verify.
	ciTok, err := MintCIServiceToken(ciPriv, CIServiceTokenPayload{
		TokenID:   "cit_signoff_1",
		OrgID:     "org_aero",
		Scopes:    []string{CIScopeSignOffVerify},
		IssuedAt:  now.Add(-time.Minute).Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	bodyRaw, _ := json.Marshal(env)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/v1/signoff/verify", bytes.NewReader(bodyRaw))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+ciTok)
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/v1/signoff/verify, got %d", resp.StatusCode)
	}
}

func TestWave5_OrgComponentAirfoilAndTemplateLibrary(t *testing.T) {
	ciPub, ciPriv := genEd25519KeyPair(t)
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	_, ts := newTestServer(t, func(cfg *Config) {
		cfg.DataDir = t.TempDir()
		cfg.RequireProtectedMain = true
		cfg.Now = func() time.Time { return now }
		cfg.CIServicePublicKeys = []ed25519.PublicKey{ciPub}
		cfg.Users = []UserSeed{
			{Username: "lead", Password: "pw1", Role: RoleLeadReviewer},
			{Username: "eng", Password: "pw2", Role: RoleEngineer},
			{Username: "view", Password: "pw3", Role: RoleViewer},
		}
	})
	ctx := context.Background()
	lead := loginClient(t, ts.URL, "lead", "pw1")
	eng := loginClient(t, ts.URL, "eng", "pw2")
	view := loginClient(t, ts.URL, "view", "pw3")

	nacaDat := []byte("NACA 2412\n1.0000 0.0013\n0.5000 0.0480\n0.0000 0.0000\n0.5000 -0.0250\n1.0000 -0.0013\n")

	// Engineer cannot publish when RBAC governance is enabled.
	if _, err := eng.PublishLibraryItem(ctx, PublishLibraryItemRequest{
		Category: LibraryCategoryAirfoil,
		Slug:     "naca-2412",
		Name:     "NACA 2412",
		Version:  "1.0.0",
		Payload:  nacaDat,
	}); err == nil {
		t.Fatal("expected Engineer PublishLibraryItem to fail 403 under RequireProtectedMain")
	}

	// Lead-Reviewer publishes v1.0.0 and v1.2.0 airfoils, motor, battery, material, and ASME/ISO template.
	v1, err := lead.PublishLibraryItem(ctx, PublishLibraryItemRequest{
		Category: LibraryCategoryAirfoil,
		Slug:     "naca-2412",
		Name:     "NACA 2412 Baseline",
		Version:  "1.0.0",
		Payload:  nacaDat,
	})
	if err != nil {
		t.Fatalf("Publish airfoil 1.0.0: %v", err)
	}
	// Immutable: re-publishing 1.0.0 fails 409.
	var ae *APIError
	if _, err := lead.PublishLibraryItem(ctx, PublishLibraryItemRequest{
		Category: LibraryCategoryAirfoil,
		Slug:     "naca-2412",
		Name:     "NACA 2412 Duplicate",
		Version:  "1.0.0",
		Payload:  nacaDat,
	}); !errors.As(err, &ae) || ae.Status != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on immutable version overwrite, got %v", err)
	}

	nacaDatV2 := []byte("NACA 2412 Refined\n1.0000 0.0012\n0.5000 0.0482\n0.0000 0.0000\n0.5000 -0.0251\n1.0000 -0.0012\n")
	v2, err := lead.PublishLibraryItem(ctx, PublishLibraryItemRequest{
		Category: LibraryCategoryAirfoil,
		Slug:     "naca-2412",
		Name:     "NACA 2412 Refined",
		Version:  "1.2.0",
		Payload:  nacaDatV2,
	})
	if err != nil {
		t.Fatalf("Publish airfoil 1.2.0: %v", err)
	}

	for _, item := range []PublishLibraryItemRequest{
		{Category: LibraryCategoryMotor, Slug: "emrax-228", Name: "EMRAX 228", Version: "1.0.0", Payload: []byte(`{"kv":18.5,"max_kw":109}`)},
		{Category: LibraryCategoryBattery, Slug: "pack-400v", Name: "400V Li-Ion Pack", Version: "1.0.0", Payload: []byte(`{"wh_per_kg":245}`)},
		{Category: LibraryCategoryMaterial, Slug: "al-7075-t6", Name: "Al 7075-T6", Version: "1.0.0", Payload: []byte(`{"density_kg_m3":2810.0,"yield_mpa":503}`)},
		{Category: LibraryCategoryDrawingTemplate, Slug: "org-a3-titleblock", Name: "Org A3 Titleblock", Version: "2.0.0", Standard: "ASME Y14.5 / ISO 128", Payload: []byte(`{"sheet":"A3","projection":"third_angle"}`)},
	} {
		if _, err := lead.PublishLibraryItem(ctx, item); err != nil {
			t.Fatalf("Publish %s/%s: %v", item.Category, item.Slug, err)
		}
	}

	// Negative material density rejected.
	if _, err := lead.PublishLibraryItem(ctx, PublishLibraryItemRequest{
		Category: LibraryCategoryMaterial,
		Slug:     "bad-mat",
		Version:  "1.0.0",
		Payload:  []byte(`{"density_kg_m3":-10}`),
	}); err == nil {
		t.Fatal("expected negative material density to be rejected")
	}

	// Viewer fetches latest (1.2.0) and pinned (1.0.0) with SHA-256 integrity verification.
	gotLatest, err := view.GetLibraryItem(ctx, LibraryCategoryAirfoil, "naca-2412", "latest")
	if err != nil || gotLatest.Version != "1.2.0" || gotLatest.SHA256 != v2.SHA256 {
		t.Fatalf("GetLibraryItem latest = %+v, err=%v", gotLatest, err)
	}
	gotPinned, err := view.GetLibraryItem(ctx, LibraryCategoryAirfoil, "naca-2412", "1.0.0")
	if err != nil || gotPinned.Version != "1.0.0" || gotPinned.SHA256 != v1.SHA256 {
		t.Fatalf("GetLibraryItem pinned = %+v, err=%v", gotPinned, err)
	}

	// CI client with library:read scope can also list and fetch library items.
	ciTok, err := MintCIServiceToken(ciPriv, CIServiceTokenPayload{
		TokenID:   "cit_lib_1",
		OrgID:     "org_aero",
		Scopes:    []string{CIScopeLibraryRead},
		IssuedAt:  now.Add(-time.Minute).Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	ciClient := NewClient(ts.URL)
	ciClient.SetToken(ciTok)
	t.Cleanup(ciClient.Close)
	allItems, err := ciClient.ListLibraryItems(ctx, "")
	if err != nil || len(allItems) != 5 {
		t.Fatalf("CI ListLibraryItems = %d items, err=%v", len(allItems), err)
	}
}

func TestWave5_CIServiceTokensLTSPinningAndSSOSCIMHooks(t *testing.T) {
	_, ciPriv := genEd25519KeyPair(t)
	ssoPub, ssoPriv := genEd25519KeyPair(t)
	now := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)

	srv, ts := newTestServer(t, func(cfg *Config) {
		cfg.Now = func() time.Time { return now }
		cfg.CIServiceSigningKey = ciPriv
		cfg.LTSPolicy = LTSPolicy{
			CurrentVersion:    "1.29.0",
			LTSChannel:        "2026.1-lts",
			SupportedVersions: []string{"1.29"},
		}
		cfg.SSOAssertionVerifier = Ed25519SSOAssertionVerifier{
			ExpectedIssuer: "https://idp.example.internal",
			PublicKey:      ssoPub,
		}
		cfg.SSOExpectedAudience = "https://collab.example.internal"
		cfg.Users = []UserSeed{
			{Username: "lead", Password: "pw1", Role: RoleLeadReviewer},
		}
	})
	ctx := context.Background()

	// Mint pinned CI token for ci:sweep.
	tokSweep, err := srv.MintCIToken(CIServiceTokenPayload{
		TokenID:       "cit_sweep_1",
		OrgID:         "org_1",
		Scopes:        []string{CIScopeSweep},
		PinnedVersion: "1.29.0",
		IssuedAt:      now.Add(-time.Minute).Format(time.RFC3339),
		ExpiresAt:     now.Add(2 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("MintCIToken: %v", err)
	}

	callVerify := func(token, cliVer string) int {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/ci/verify", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if cliVer != "" {
			req.Header.Set(HeaderCIVersion, cliVer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET /api/v1/ci/verify: %v", err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// Matching LTS version succeeds (200).
	if code := callVerify(tokSweep, "1.29.0"); code != http.StatusOK {
		t.Fatalf("expected 200 OK with matching X-Nullpunkt-CI-Version, got %d", code)
	}
	// Version pin mismatch fails (409).
	if code := callVerify(tokSweep, "1.30.0"); code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on LTS pin mismatch, got %d", code)
	}

	// Wrong scope fails (403).
	tokLibOnly, _ := srv.MintCIToken(CIServiceTokenPayload{
		TokenID:   "cit_lib_only",
		OrgID:     "org_1",
		Scopes:    []string{CIScopeLibraryRead},
		IssuedAt:  now.Add(-time.Minute).Format(time.RFC3339),
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339),
	})
	if code := callVerify(tokLibOnly, "1.29.0"); code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden on missing ci:sweep scope, got %d", code)
	}

	// Expired token fails (401).
	tokExpired, _ := srv.MintCIToken(CIServiceTokenPayload{
		TokenID:   "cit_exp",
		OrgID:     "org_1",
		Scopes:    []string{CIScopeSweep},
		IssuedAt:  now.Add(-2 * time.Hour).Format(time.RFC3339),
		ExpiresAt: now.Add(-time.Hour).Format(time.RFC3339),
	})
	if code := callVerify(tokExpired, "1.29.0"); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized on expired token, got %d", code)
	}

	// Revoked token fails (401).
	srv.RevokeCIToken("cit_sweep_1")
	if code := callVerify(tokSweep, "1.29.0"); code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized after RevokeCIToken, got %d", code)
	}

	// SSO assertion login + SCIM deactivation hook + WebhookOIDCAdapter test.
	assertion, err := MintEd25519SSOAssertion(ssoPriv, OIDCClaims{
		Issuer:      "https://idp.example.internal",
		Subject:     "karl.mueller",
		Audience:    "https://collab.example.internal",
		Username:    "karl.mueller",
		DisplayName: "Karl Mueller",
		Role:        RoleLeadReviewer,
		IssuedAt:    now.Format(time.RFC3339),
		ExpiresAt:   now.Add(15 * time.Minute).Format(time.RFC3339),
		MFAVerified: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// SEC-CORE-001 regression: assertion for another audience must be rejected even if client sends matching audience field.
	wrongAudAssertion, err := MintEd25519SSOAssertion(ssoPriv, OIDCClaims{
		Issuer:    "https://idp.example.internal",
		Subject:   "karl.mueller",
		Audience:  "https://other-service.example",
		Username:  "karl.mueller",
		IssuedAt:  now.Format(time.RFC3339),
		ExpiresAt: now.Add(15 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	ssoClient := NewClient(ts.URL)
	t.Cleanup(ssoClient.Close)
	var loginResp LoginResponse
	if err := ssoClient.doJSON(ctx, http.MethodPost, "/api/v1/auth/sso", map[string]string{
		"assertion": string(wrongAudAssertion),
		"audience":  "https://other-service.example",
	}, &loginResp, false); err == nil {
		t.Fatal("SEC-CORE-001: SSO login must reject mismatched audience even when client passes matching audience")
	}
	if err := ssoClient.doJSON(ctx, http.MethodPost, "/api/v1/auth/sso", map[string]string{
		"assertion": string(assertion),
	}, &loginResp, false); err != nil {
		t.Fatalf("SSO login failed: %v", err)
	}
	ssoClient.SetToken(loginResp.Token)
	me, err := ssoClient.Me(ctx)
	if err != nil || me.Role != RoleLeadReviewer {
		t.Fatalf("SSO Me = %+v, err=%v", me, err)
	}

	// SCIM deactivation immediately invalidates active SSO sessions.
	lead := loginClient(t, ts.URL, "lead", "pw1")
	if err := lead.doJSON(ctx, http.MethodPatch, "/api/v1/scim/v2/Users/karl.mueller", map[string]any{"active": false}, nil, true); err != nil {
		t.Fatalf("SCIM deactivate: %v", err)
	}
	if _, err := ssoClient.Me(ctx); err == nil {
		t.Fatal("expected deactivated SCIM user session to be revoked")
	}

	// WebhookOIDCAdapter pure-Go stdlib contract check.
	mockIdP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, OIDCClaims{
			Issuer:    "https://oidc.example.internal",
			Subject:   "oidc-user-1",
			ExpiresAt: now.Add(time.Hour).Format(time.RFC3339),
		})
	}))
	defer mockIdP.Close()
	oidcAdapter := &WebhookOIDCAdapter{
		Issuer:       "https://oidc.example.internal",
		ClientID:     "nullpunkt-collab",
		RedirectURI:  "https://collab.example.internal/callback",
		AuthEndpoint: mockIdP.URL + "/authorize",
		VerifyURL:    mockIdP.URL + "/verify",
	}
	authURL, err := oidcAdapter.AuthorizationURL("st1", "nc1", "cc1")
	if err != nil || !strings.Contains(authURL, "code_challenge_method=S256") {
		t.Fatalf("AuthorizationURL = %q, err=%v", authURL, err)
	}
	claims, err := oidcAdapter.ExchangeAndVerify(ctx, "code123", "ver123", "nc1")
	if err != nil || claims.Subject != "oidc-user-1" {
		t.Fatalf("ExchangeAndVerify = %+v, err=%v", claims, err)
	}
}

func TestWave5_DelegatedEd25519SeatChainAndAllocator(t *testing.T) {
	rootPub, rootPriv := genEd25519KeyPair(t)
	orgPub, orgPriv := genEd25519KeyPair(t)
	_, forgedOrgPriv := genEd25519KeyPair(t)

	curNow := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	orgCert, err := IssueDelegatedOrgCert(
		rootPriv,
		"np-root-test-v1",
		"dcert_01",
		"org_airgap",
		"Airgap Aerospace GmbH",
		orgPub,
		2, // max_seats N = 2
		curNow.Add(-time.Hour),
		curNow.Add(30*24*time.Hour),
	)
	if err != nil {
		t.Fatalf("IssueDelegatedOrgCert: %v", err)
	}

	alloc, err := NewDelegatedSeatAllocator(orgCert, orgPriv, rootPub, func() time.Time { return curNow })
	if err != nil {
		t.Fatalf("NewDelegatedSeatAllocator: %v", err)
	}

	// 1. Valid leases for seat 1 and seat 2; idempotent renewal for seat 1.
	b1, err := alloc.AcquireLease("ws-01", 24*time.Hour)
	if err != nil {
		t.Fatalf("AcquireLease ws-01: %v", err)
	}
	if err := VerifyDelegatedSeatChain(b1, rootPub, curNow); err != nil {
		t.Fatalf("VerifyDelegatedSeatChain ws-01: %v", err)
	}
	b2, err := alloc.AcquireLease("ws-02", 12*time.Hour)
	if err != nil {
		t.Fatalf("AcquireLease ws-02: %v", err)
	}
	if b1.Lease.Claims.SeatIndex == b2.Lease.Claims.SeatIndex {
		t.Fatalf("expected distinct seat indices, got %d", b1.Lease.Claims.SeatIndex)
	}
	// Renewing ws-01 succeeds without consuming seat 3.
	if _, err := alloc.AcquireLease("ws-01", 24*time.Hour); err != nil {
		t.Fatalf("renew ws-01 failed: %v", err)
	}

	// 2. Over-seat (N+1 = 3rd seat) rejected!
	if _, err := alloc.AcquireLease("ws-03", 24*time.Hour); !errors.Is(err, ErrDelegatedSeatCapExceeded) {
		t.Fatalf("expected ErrDelegatedSeatCapExceeded on seat N+1, got %v", err)
	}

	// 3. Lease > 24h TTL rejected both by allocator and by direct offline verifier.
	if _, err := alloc.AcquireLease("ws-01", 25*time.Hour); !errors.Is(err, ErrDelegatedLeaseTTLTooLong) {
		t.Fatalf("expected ErrDelegatedLeaseTTLTooLong for 25h request, got %v", err)
	}
	if _, err := SignDelegatedSeatLease(orgPriv, orgCert, "lease_long", "ws-01", 1, curNow, curNow.Add(24*time.Hour+time.Second)); !errors.Is(err, ErrDelegatedLeaseTTLTooLong) {
		t.Fatalf("expected SignDelegatedSeatLease >24h to fail, got %v", err)
	}

	// 4. Expired lease rejected by offline verifier; slot freed for ws-03 once clock advances.
	if err := VerifyDelegatedSeatChain(b1, rootPub, curNow.Add(25*time.Hour)); !errors.Is(err, ErrExpiredSeatLease) {
		t.Fatalf("expected ErrExpiredSeatLease at +25h, got %v", err)
	}
	curNow = curNow.Add(25 * time.Hour)
	if _, err := alloc.AcquireLease("ws-03", 24*time.Hour); err != nil {
		t.Fatalf("expected ws-03 to acquire freed slot after expiry, got %v", err)
	}

	// 5. Expired Master Org Certificate rejected.
	if err := VerifyDelegatedSeatChain(b1, rootPub, curNow.Add(40*24*time.Hour)); !errors.Is(err, ErrExpiredOrgCert) {
		t.Fatalf("expected ErrExpiredOrgCert after org cert expiry, got %v", err)
	}

	// 6. Tampered seat cap in Master Org Certificate rejected by root signature verification.
	tamperedCapBundle := b1
	tamperedCapBundle.OrgCert.Claims.MaxSeats = 999
	if err := VerifyDelegatedSeatChain(tamperedCapBundle, rootPub, time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC)); !errors.Is(err, ErrInvalidOrgCertSignature) {
		t.Fatalf("expected ErrInvalidOrgCertSignature on tampered max_seats, got %v", err)
	}

	// 7. Forged intermediate org private key rejected.
	forgedClaims := b1.Lease.Claims
	forgedSig := ed25519.Sign(forgedOrgPriv, canonicalDelegatedSeatLeaseBytes(forgedClaims))
	forgedBundle := b1
	forgedBundle.Lease.OrgSignatureB64 = strings.TrimSpace(b1.Lease.OrgSignatureB64[:0]) + encodeStdB64(forgedSig)
	if err := VerifyDelegatedSeatChain(forgedBundle, rootPub, time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC)); !errors.Is(err, ErrInvalidLeaseSignature) {
		t.Fatalf("expected ErrInvalidLeaseSignature on forged intermediate key, got %v", err)
	}
}

func encodeStdB64(b []byte) string {
	const std = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	_ = std
	var out struct {
		B []byte `json:"b"`
	}
	out.B = b
	raw, _ := json.Marshal(out)
	var parsed struct {
		B string `json:"b"`
	}
	_ = json.Unmarshal(raw, &parsed)
	return parsed.B
}
