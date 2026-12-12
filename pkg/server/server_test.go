package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

var testVaultFormat = vault.Format{
	Magic:         "TSTVLT01",
	HKDFInfo:      "test-server-vault-v1-aead",
	MinIterations: 1000,
	Iterations:    1000,
}

func newTestServer(t *testing.T, opts ...func(*Config)) (*Server, *httptest.Server) {
	t.Helper()
	cfg := Config{
		Users: []UserSeed{
			{Username: "alice", Password: "alice-pw", DisplayName: "Alice", Role: RoleEngineer},
			{Username: "bob", Password: "bob-pw", DisplayName: "Bob", Role: RoleEngineer},
			{Username: "viewer", Password: "viewer-pw", DisplayName: "Viewer", Role: RoleViewer},
		},
		VaultFormat: &testVaultFormat,
	}
	for _, fn := range opts {
		if fn != nil {
			fn(&cfg)
		}
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Close()
	})
	return srv, ts
}

func loginClient(t *testing.T, baseURL, user, pass string) *Client {
	t.Helper()
	c := NewClient(baseURL)
	c.SetVaultFormat(testVaultFormat)
	t.Cleanup(c.Close)
	if _, err := c.Login(context.Background(), user, pass); err != nil {
		t.Fatalf("Login(%s): %v", user, err)
	}
	return c
}

func TestAuthRBACProjectsOCCUndoRedoAndSSE(t *testing.T) {
	srv, ts := newTestServer(t)
	ctx := context.Background()

	// Register a custom domain command to verify pluggable CommandHandler dispatch.
	if err := srv.RegisterCommand("bump_counter", func(_ context.Context, current json.RawMessage, _ CommandEnvelope) (json.RawMessage, DiffSummary, error) {
		var m map[string]any
		if err := json.Unmarshal(current, &m); err != nil {
			return nil, DiffSummary{}, err
		}
		cur, _ := m["counter"].(float64)
		m["counter"] = cur + 1
		out, err := json.Marshal(m)
		return out, DiffSummary{ChangedPaths: []string{"counter"}, HumanSummary: "Bump counter"}, err
	}); err != nil {
		t.Fatalf("RegisterCommand: %v", err)
	}

	alice := loginClient(t, ts.URL, "alice", "alice-pw")
	viewer := loginClient(t, ts.URL, "viewer", "viewer-pw")

	health, err := alice.Health(ctx)
	if err != nil || health.Status != "ok" || health.Mode != "enterprise" {
		t.Fatalf("Health = %+v, err=%v", health, err)
	}
	me, err := alice.Me(ctx)
	if err != nil || me.Username != "alice" || me.Role != RoleEngineer {
		t.Fatalf("Me = %+v, err=%v", me, err)
	}

	// Viewer cannot create projects.
	if _, err := viewer.CreateProject(ctx, CreateProjectRequest{Name: "Denied"}); err == nil {
		t.Fatal("expected viewer CreateProject to fail")
	}

	snap, err := alice.CreateProject(ctx, CreateProjectRequest{
		ID:       "demo-proj",
		Name:     "Demo Project",
		Document: json.RawMessage(`{"meta":{"name":"Demo Project"},"counter":0}`),
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// Subscribe to SSE events before mutating.
	sseCtx, sseCancel := context.WithCancel(ctx)
	defer sseCancel()
	readyCh := make(chan struct{})
	evCh := make(chan SSEEvent, 16)
	go func() {
		_ = viewer.SubscribeEventsReady(sseCtx, snap.ID, readyCh, func(ev SSEEvent) {
			evCh <- ev
		})
	}()
	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE stream ready")
	}

	// Apply custom command with valid OCC BaseRevision.
	res1, err := alice.SubmitCommand(ctx, snap.ID, CommandEnvelope{
		BaseRevision: snap.Revision,
		Op:           "bump_counter",
	})
	if err != nil {
		t.Fatalf("SubmitCommand bump_counter: %v", err)
	}

	// Stale BaseRevision must return *ConflictError.
	_, err = alice.SubmitCommand(ctx, snap.ID, CommandEnvelope{
		BaseRevision: snap.Revision,
		Op:           "bump_counter",
	})
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.CurrentRevision != res1.Revision {
		t.Fatalf("expected *ConflictError with current rev %s, got %v", res1.Revision, err)
	}

	// Built-in patch command.
	res2, err := alice.SubmitCommand(ctx, snap.ID, CommandEnvelope{
		BaseRevision: res1.Revision,
		Op:           "patch",
		Payload:      json.RawMessage(`{"meta.name":"Renamed"}`),
	})
	if err != nil {
		t.Fatalf("SubmitCommand patch: %v", err)
	}

	// Undo -> returns to res1.Revision; Redo -> returns to res2.Revision.
	undone, err := alice.Undo(ctx, snap.ID)
	if err != nil || undone.Revision != res1.Revision {
		t.Fatalf("Undo = %+v, err=%v", undone, err)
	}
	redone, err := alice.Redo(ctx, snap.ID)
	if err != nil || redone.Revision != res2.Revision {
		t.Fatalf("Redo = %+v, err=%v", redone, err)
	}

	// Presence update & query.
	if _, err := alice.UpdatePresence(ctx, snap.ID, Presence{ActiveMode: "cad", SelectedComp: "wing"}); err != nil {
		t.Fatalf("UpdatePresence: %v", err)
	}
	pres, err := viewer.GetPresence(ctx, snap.ID)
	if err != nil || pres["usr_alice"].SelectedComp != "wing" {
		t.Fatalf("GetPresence = %+v, err=%v", pres, err)
	}

	// Confirm we received at least one EventRevisionApplied over SSE.
	gotRevEvent := false
	deadline := time.After(3 * time.Second)
	for !gotRevEvent {
		select {
		case ev := <-evCh:
			if ev.Type == EventRevisionApplied {
				gotRevEvent = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for EventRevisionApplied SSE event")
		}
	}

	// Logout revokes token.
	if err := alice.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := alice.Me(ctx); err == nil {
		t.Fatal("expected Me after Logout to fail")
	}
}

func TestVCSBranchesTagsAutoMergeAndConflicts(t *testing.T) {
	_, ts := newTestServer(t)
	ctx := context.Background()
	alice := loginClient(t, ts.URL, "alice", "alice-pw")
	bob := loginClient(t, ts.URL, "bob", "bob-pw")

	snap, err := alice.CreateProject(ctx, CreateProjectRequest{
		ID:       "vcs-proj",
		Name:     "VCS Project",
		Document: json.RawMessage(`{"meta":{"name":"VCS Project"},"a":1,"b":2}`),
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	commits, rootID, err := alice.ListCommits(ctx, snap.ID, "main", 10)
	if err != nil || len(commits) != 1 || rootID == "" {
		t.Fatalf("ListCommits initial: len=%d head=%s err=%v", len(commits), rootID, err)
	}

	// Tag root commit.
	tag, err := alice.CreateTag(ctx, snap.ID, CreateTagRequest{Name: "v0.1.0", Branch: "main", Message: "Initial"})
	if err != nil || tag.CommitID != rootID {
		t.Fatalf("CreateTag: %+v err=%v", tag, err)
	}
	tags, err := alice.ListTags(ctx, snap.ID)
	if err != nil || len(tags) != 1 {
		t.Fatalf("ListTags: %+v err=%v", tags, err)
	}

	// Alice fast-forwards main changing "a".
	c1, err := alice.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "main",
		ParentID: rootID,
		Message:  "Set a=10",
		Snapshot: json.RawMessage(`{"meta":{"name":"VCS Project"},"a":10,"b":2}`),
	})
	if err != nil || c1.AutoMerged {
		t.Fatalf("Alice PushCommit: %+v err=%v", c1, err)
	}

	// Bob concurrently pushes from rootID changing "b" -> automatic 3-way merge!
	c2, err := bob.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "main",
		ParentID: rootID,
		Message:  "Set b=20",
		Snapshot: json.RawMessage(`{"meta":{"name":"VCS Project"},"a":1,"b":20}`),
	})
	if err != nil || !c2.AutoMerged || len(c2.Commit.ParentIDs) != 2 {
		t.Fatalf("Bob auto-merge PushCommit: %+v err=%v", c2, err)
	}

	// Diff from tag v0.1.0 to main must show both a=10 and b=20.
	diffResp, err := alice.DiffCommits(ctx, snap.ID, "v0.1.0", "main")
	if err != nil || len(diffResp.Changes) != 2 {
		t.Fatalf("DiffCommits(v0.1.0..main): %+v err=%v", diffResp, err)
	}

	// Branch workflow with conflicting field resolved via MergeBranch.
	if _, err := alice.CreateBranch(ctx, snap.ID, CreateBranchRequest{Name: "feat/x", FromBranch: "main"}); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if _, err := alice.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "main",
		ParentID: c2.Commit.CommitID,
		Message:  "main a=100",
		Snapshot: json.RawMessage(`{"meta":{"name":"VCS Project"},"a":100,"b":20}`),
	}); err != nil {
		t.Fatalf("main commit: %v", err)
	}
	if _, err := bob.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "feat/x",
		ParentID: c2.Commit.CommitID,
		Message:  "feat a=200",
		Snapshot: json.RawMessage(`{"meta":{"name":"VCS Project"},"a":200,"b":20}`),
	}); err != nil {
		t.Fatalf("feat commit: %v", err)
	}

	_, err = alice.MergeBranch(ctx, snap.ID, MergeBranchRequest{SourceBranch: "feat/x", TargetBranch: "main"})
	var mce *MergeConflictError
	if !errors.As(err, &mce) || len(mce.Conflicts) != 1 || mce.Conflicts[0].Path != "a" {
		t.Fatalf("expected *MergeConflictError on 'a', got %v", err)
	}

	merged, err := alice.MergeBranch(ctx, snap.ID, MergeBranchRequest{
		SourceBranch: "feat/x",
		TargetBranch: "main",
		Strategy:     "manual",
		Resolutions:  map[string]json.RawMessage{"a": json.RawMessage(`150`)},
	})
	if err != nil {
		t.Fatalf("MergeBranch manual resolve: %v", err)
	}
	if !bytes.Contains(merged.Commit.SnapshotJSON, []byte(`"a":150`)) {
		t.Fatalf("expected merged a=150, got %s", merged.Commit.SnapshotJSON)
	}

	if err := alice.DeleteBranch(ctx, snap.ID, "feat/x"); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	if err := alice.DeleteTag(ctx, snap.ID, "v0.1.0"); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
}

func TestBlindVaultCRUDPersistenceAndZeroKnowledgeAutoMerge(t *testing.T) {
	dataDir := t.TempDir()
	_, ts := newTestServer(t, func(c *Config) { c.DataDir = dataDir })
	ctx := context.Background()

	alice := loginClient(t, ts.URL, "alice", "alice-pw")
	bob := loginClient(t, ts.URL, "bob", "bob-pw")

	secret, err := vault.NewSecretBufFromString("shared-team-passphrase")
	if err != nil {
		t.Fatalf("NewSecretBufFromString: %v", err)
	}
	defer secret.Destroy()

	baseJSON := []byte(`{"name":"classified","wing":10,"tail":4}`)
	created, err := alice.CreateEncryptedVaultWithSecret(ctx, baseJSON, secret)
	if err != nil || created.Revision != 1 || created.HeadCommitID == "" {
		t.Fatalf("CreateEncryptedVaultWithSecret: %+v err=%v", created, err)
	}

	// Bob cannot access until Alice adds him as collaborator.
	if _, _, err := bob.LoadEncryptedVaultWithSecret(ctx, created.VaultID, secret); err == nil {
		t.Fatal("expected unauthorized collaborator access to fail")
	}
	if _, err := alice.SetVaultCollaborators(ctx, created.VaultID, []string{"usr_bob"}); err != nil {
		t.Fatalf("SetVaultCollaborators: %v", err)
	}

	// Alice pushes fast-forward commit changing "wing".
	aliceJSON := []byte(`{"name":"classified","wing":14,"tail":4}`)
	p1, err := alice.PushEncryptedVaultWithAutoMerge(ctx, created.VaultID, "main", created.HeadCommitID, aliceJSON, secret, nil)
	if err != nil || p1.AutoMerged {
		t.Fatalf("Alice vault push: %+v err=%v", p1, err)
	}

	// Bob pushes concurrently from root changing "tail" -> local zero-knowledge 3-way auto-merge!
	bobJSON := []byte(`{"name":"classified","wing":10,"tail":7}`)
	p2, err := bob.PushEncryptedVaultWithAutoMerge(ctx, created.VaultID, "main", created.HeadCommitID, bobJSON, secret, nil)
	if err != nil || !p2.AutoMerged || len(p2.Commit.ParentIDs) != 2 {
		t.Fatalf("Bob vault auto-merge: %+v err=%v", p2, err)
	}

	// Decrypt head and verify both edits survived without server ever seeing plaintext.
	plain, rev, err := alice.LoadEncryptedVaultWithSecret(ctx, created.VaultID, secret)
	if err != nil || rev < 3 {
		t.Fatalf("LoadEncryptedVaultWithSecret: rev=%d err=%v", rev, err)
	}
	var merged map[string]any
	if err := json.Unmarshal(plain, &merged); err != nil {
		t.Fatal(err)
	}
	if merged["wing"] != float64(14) || merged["tail"] != float64(7) {
		t.Fatalf("merged vault payload = %+v, want wing=14 tail=7", merged)
	}

	// Restart a fresh server against the same DataDir and verify persisted vault reloads cleanly.
	_, ts2 := newTestServer(t, func(c *Config) { c.DataDir = dataDir })
	alice2 := loginClient(t, ts2.URL, "alice", "alice-pw")
	plain2, _, err := alice2.LoadEncryptedVaultWithSecret(ctx, created.VaultID, secret)
	if err != nil || !bytes.Equal(plain2, plain) {
		t.Fatalf("persisted vault reload mismatch: err=%v", err)
	}
}

func TestPluggableComputeSchedulerAndConcurrency(t *testing.T) {
	srv, ts := newTestServer(t, func(c *Config) { c.MaxConcurrentCompute = 2 })
	ctx := context.Background()

	if err := srv.RegisterCompute("sim", ComputeRunnerFunc(func(ctx context.Context, job ComputeJobContext) (map[string]any, error) {
		job.ReportProgress("solving", 0.5)
		scale, _ := job.Params["scale"].(float64)
		return map[string]any{
			"job_id": job.JobID,
			"scale":  scale * 2,
		}, nil
	})); err != nil {
		t.Fatalf("RegisterCompute: %v", err)
	}
	if err := srv.RegisterComputeWithRole("gpu", true, ComputeRunnerFunc(func(_ context.Context, _ ComputeJobContext) (map[string]any, error) {
		return map[string]any{"ok": true}, nil
	})); err != nil {
		t.Fatalf("RegisterComputeWithRole: %v", err)
	}

	alice := loginClient(t, ts.URL, "alice", "alice-pw")
	viewer := loginClient(t, ts.URL, "viewer", "viewer-pw")
	snap, err := alice.CreateProject(ctx, CreateProjectRequest{ID: "comp-proj", Name: "Compute"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// Viewer cannot invoke mutate-restricted compute domain.
	if _, err := viewer.Compute(ctx, snap.ID, "gpu", nil); err == nil {
		t.Fatal("expected viewer Compute(gpu) to be forbidden")
	}

	// Concurrent compute fan-out to verify race safety under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := alice.Compute(ctx, snap.ID, "sim", map[string]any{"scale": float64(idx)})
			if err != nil {
				errs <- err
				return
			}
			if res.Status != "completed" || res.Data["scale"] != float64(idx*2) {
				errs <- errors.New("unexpected compute result")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent compute error: %v", err)
	}

	jobs, domains, err := alice.ListComputeJobs(ctx, snap.ID)
	if err != nil || len(jobs) != 8 || len(domains) != 2 {
		t.Fatalf("ListComputeJobs: jobs=%d domains=%v err=%v", len(jobs), domains, err)
	}
	jobRec, err := alice.GetComputeJob(ctx, snap.ID, jobs[0].JobID)
	if err != nil || jobRec.Status != "completed" {
		t.Fatalf("GetComputeJob: %+v err=%v", jobRec, err)
	}
}

func TestStartIntegratedLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := StartIntegrated(ctx, func(c *Config) {
		c.InitialProjects = []ProjectSeed{{ID: "starter", Name: "Starter"}}
	})
	if err != nil {
		t.Fatalf("StartIntegrated: %v", err)
	}
	defer srv.Close()

	client := srv.NewIntegratedClient()
	defer client.Close()

	projs, err := client.ListProjects(ctx)
	if err != nil || len(projs) != 1 || projs[0].ID != "starter" {
		t.Fatalf("ListProjects = %+v err=%v", projs, err)
	}
}
