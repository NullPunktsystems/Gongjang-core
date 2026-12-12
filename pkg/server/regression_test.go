package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

func TestVCSPushAndMergeToMainBroadcastSSE(t *testing.T) {
	_, ts := newTestServer(t)
	ctx := context.Background()
	alice := loginClient(t, ts.URL, "alice", "alice-pw")
	viewer := loginClient(t, ts.URL, "viewer", "viewer-pw")

	snap, err := alice.CreateProject(ctx, CreateProjectRequest{
		ID:       "sse-vcs-proj",
		Name:     "SSE VCS",
		Document: json.RawMessage(`{"meta":{"name":"SSE VCS"},"k":1}`),
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	_, rootID, err := alice.ListCommits(ctx, snap.ID, "main", 5)
	if err != nil || rootID == "" {
		t.Fatalf("ListCommits: head=%q err=%v", rootID, err)
	}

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

	awaitRevisionEvent := func(step string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-evCh:
				if ev.Type == EventRevisionApplied {
					return
				}
			case <-deadline:
				t.Fatalf("%s: timed out waiting for EventRevisionApplied SSE event", step)
			}
		}
	}

	c1, err := alice.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "main",
		ParentID: rootID,
		Message:  "k=2",
		Snapshot: json.RawMessage(`{"meta":{"name":"SSE VCS"},"k":2}`),
	})
	if err != nil {
		t.Fatalf("PushCommit(main): %v", err)
	}
	awaitRevisionEvent("PushCommit(main)")

	if _, err := alice.CreateBranch(ctx, snap.ID, CreateBranchRequest{
		Name:       "feat/sse",
		FromBranch: "main",
	}); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if _, err := alice.PushCommit(ctx, snap.ID, CreateCommitRequest{
		Branch:   "feat/sse",
		ParentID: c1.Commit.CommitID,
		Message:  "k=3",
		Snapshot: json.RawMessage(`{"meta":{"name":"SSE VCS"},"k":3}`),
	}); err != nil {
		t.Fatalf("PushCommit(feat/sse): %v", err)
	}
	if _, err := alice.MergeBranch(ctx, snap.ID, MergeBranchRequest{
		SourceBranch: "feat/sse",
		TargetBranch: "main",
	}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	awaitRevisionEvent("MergeBranch(feat/sse -> main)")

	cur, err := viewer.GetSnapshot(ctx, snap.ID)
	if err != nil || !bytes.Contains(cur.Document, []byte(`"k":3`)) {
		t.Fatalf("GetSnapshot after merge = %s, err=%v", cur.Document, err)
	}
}

func TestMergeDottedBracketedAndEscapedJSONKeys(t *testing.T) {
	base := json.RawMessage(`{"meta":{"name":"Keys"},"plugins":{"builtin.stealth":1,"bus[0]":2,"slash\\key":3}}`)
	ours := json.RawMessage(`{"meta":{"name":"Keys"},"plugins":{"builtin.stealth":10,"bus[0]":2,"slash\\key":3}}`)
	theirs := json.RawMessage(`{"meta":{"name":"Keys"},"plugins":{"builtin.stealth":20,"bus[0]":22,"slash\\key":33}}`)

	diff, err := DiffSnapshots(base, theirs)
	if err != nil || len(diff) != 3 {
		t.Fatalf("DiffSnapshots = %+v, err=%v", diff, err)
	}

	res, err := Merge3Way(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge3Way: %v", err)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict on builtin.stealth, got %+v", res.Conflicts)
	}

	resolved, err := ApplyResolutions(res.Merged, map[string]json.RawMessage{
		res.Conflicts[0].Path: json.RawMessage(`15`),
	})
	if err != nil {
		t.Fatalf("ApplyResolutions(%q): %v", res.Conflicts[0].Path, err)
	}

	var doc struct {
		Plugins map[string]float64 `json:"plugins"`
	}
	if err := json.Unmarshal(resolved, &doc); err != nil {
		t.Fatalf("Unmarshal resolved: %v", err)
	}
	if doc.Plugins["builtin.stealth"] != 15 || doc.Plugins["bus[0]"] != 22 || doc.Plugins[`slash\key`] != 33 {
		t.Fatalf("unexpected resolved plugins map: %+v", doc.Plugins)
	}

	// Verify server-side MergeBranch Strategy="theirs" also unescapes conflicting dotted keys.
	_, ts := newTestServer(t)
	ctx := context.Background()
	alice := loginClient(t, ts.URL, "alice", "alice-pw")
	snap, err := alice.CreateProject(ctx, CreateProjectRequest{
		ID:       "dotted-merge",
		Name:     "Keys",
		Document: base,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	_, rootID, err := alice.ListCommits(ctx, snap.ID, "main", 5)
	if err != nil {
		t.Fatalf("ListCommits: %v", err)
	}
	if _, err := alice.CreateBranch(ctx, snap.ID, CreateBranchRequest{Name: "feat/dots", FromBranch: "main"}); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if _, err := alice.PushCommit(ctx, snap.ID, CreateCommitRequest{Branch: "main", ParentID: rootID, Snapshot: ours}); err != nil {
		t.Fatalf("PushCommit main: %v", err)
	}
	if _, err := alice.PushCommit(ctx, snap.ID, CreateCommitRequest{Branch: "feat/dots", ParentID: rootID, Snapshot: theirs}); err != nil {
		t.Fatalf("PushCommit feat/dots: %v", err)
	}
	merged, err := alice.MergeBranch(ctx, snap.ID, MergeBranchRequest{
		SourceBranch: "feat/dots",
		TargetBranch: "main",
		Strategy:     "theirs",
	})
	if err != nil {
		t.Fatalf("MergeBranch(strategy=theirs): %v", err)
	}
	if err := json.Unmarshal(merged.Commit.SnapshotJSON, &doc); err != nil {
		t.Fatalf("Unmarshal merged commit: %v", err)
	}
	if doc.Plugins["builtin.stealth"] != 20 || doc.Plugins["bus[0]"] != 22 {
		t.Fatalf("unexpected merged commit plugins: %+v", doc.Plugins)
	}
}

func TestLegacyPersistedVaultSynthesizedRootSurvivesSubsequentRestart(t *testing.T) {
	dataDir := t.TempDir()
	ctx := context.Background()

	secret, err := vault.NewSecretBufFromString("legacy-vault-passphrase")
	if err != nil {
		t.Fatalf("NewSecretBufFromString: %v", err)
	}
	defer secret.Destroy()

	s1, ts1 := newTestServer(t, func(c *Config) { c.DataDir = dataDir })
	alice1 := loginClient(t, ts1.URL, "alice", "alice-pw")
	created, err := alice1.CreateEncryptedVaultWithSecret(ctx, []byte(`{"wing":10,"tail":4}`), secret)
	if err != nil {
		t.Fatalf("CreateEncryptedVaultWithSecret: %v", err)
	}
	vaultsDir := s1.vaultsDir()
	commitsDir := s1.vaultCommitsDir(created.VaultID)
	ts1.Close()
	_ = s1.Close()

	// Strip DAG commit files and metadata to simulate a legacy pre-DAG persisted vault.
	if err := os.RemoveAll(commitsDir); err != nil {
		t.Fatalf("RemoveAll commitsDir: %v", err)
	}
	metaPath := filepath.Join(vaultsDir, created.VaultID+".meta.json")
	rawMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("ReadFile meta: %v", err)
	}
	var diskMeta map[string]any
	if err := json.Unmarshal(rawMeta, &diskMeta); err != nil {
		t.Fatalf("Unmarshal meta: %v", err)
	}
	delete(diskMeta, "commits")
	delete(diskMeta, "branches")
	delete(diskMeta, "head_commit_id")
	strippedMeta, err := json.Marshal(diskMeta)
	if err != nil {
		t.Fatalf("Marshal stripped meta: %v", err)
	}
	if err := os.WriteFile(metaPath, strippedMeta, 0o600); err != nil {
		t.Fatalf("WriteFile stripped meta: %v", err)
	}

	// Boot Server #2: loadPersistedVaults synthesizes and persists the root commit, then Alice pushes a child commit.
	s2, ts2 := newTestServer(t, func(c *Config) { c.DataDir = dataDir })
	alice2 := loginClient(t, ts2.URL, "alice", "alice-pw")
	_, synthRootID, err := alice2.ListVaultCommits(ctx, created.VaultID, "main", 5)
	if err != nil || synthRootID == "" {
		t.Fatalf("ListVaultCommits on s2: head=%q err=%v", synthRootID, err)
	}
	if _, err := alice2.PushEncryptedVaultWithAutoMerge(
		ctx,
		created.VaultID,
		"main",
		synthRootID,
		[]byte(`{"wing":14,"tail":4}`),
		secret,
		nil,
	); err != nil {
		t.Fatalf("PushEncryptedVaultWithAutoMerge on s2: %v", err)
	}
	ts2.Close()
	_ = s2.Close()

	// Boot Server #3: both the synthesized root commit and child commit must reload intact so LCA auto-merge works.
	_, ts3 := newTestServer(t, func(c *Config) { c.DataDir = dataDir })
	alice3 := loginClient(t, ts3.URL, "alice", "alice-pw")
	commits3, head3, err := alice3.ListVaultCommits(ctx, created.VaultID, "main", 10)
	if err != nil || len(commits3) != 2 || head3 == "" {
		t.Fatalf("expected 2 reloaded commits on s3, got len=%d head=%q err=%v", len(commits3), head3, err)
	}
	mergedPush, err := alice3.PushEncryptedVaultWithAutoMerge(
		ctx,
		created.VaultID,
		"main",
		synthRootID,
		[]byte(`{"wing":10,"tail":9}`),
		secret,
		nil,
	)
	if err != nil || !mergedPush.AutoMerged {
		t.Fatalf("expected LCA auto-merge from synthesized root on s3, got %+v err=%v", mergedPush, err)
	}
}

func TestClientDeleteBranchAndTagRejectPathTraversalAndFragment(t *testing.T) {
	_, ts := newTestServer(t)
	ctx := context.Background()
	alice := loginClient(t, ts.URL, "alice", "alice-pw")

	proj, err := alice.CreateProject(ctx, CreateProjectRequest{ID: "ref-sec", Name: "Ref Sec"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	vlt, err := alice.CreateEncryptedVault(ctx, []byte(`{"secret":true}`), "vault-pass-123")
	if err != nil {
		t.Fatalf("CreateEncryptedVault: %v", err)
	}

	malicious := []string{
		"../../vaults/" + vlt.VaultID,
		"../" + proj.ID,
		"main#frag",
		"feat?force=1",
	}
	for _, bad := range malicious {
		err := alice.DeleteBranch(ctx, proj.ID, bad)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
			t.Fatalf("DeleteBranch(%q) = %v, want 400 *APIError", bad, err)
		}
		err = alice.DeleteTag(ctx, proj.ID, bad)
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
			t.Fatalf("DeleteTag(%q) = %v, want 400 *APIError", bad, err)
		}
	}

	if _, err := alice.GetBlindVault(ctx, vlt.VaultID); err != nil {
		t.Fatalf("vault %s must still exist after rejected traversal attempts: %v", vlt.VaultID, err)
	}
}

func TestServerCloseBeforeStartAndConcurrentAddrRead(t *testing.T) {
	ctx := context.Background()

	srvClosed, err := New(Config{ListenAddr: "127.0.0.1:0", Integrated: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := srvClosed.Close(); err != nil {
		t.Fatalf("Close before Start: %v", err)
	}
	if err := srvClosed.Start(ctx); !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Start after Close = %v, want http.ErrServerClosed", err)
	}

	srvRace, err := New(Config{ListenAddr: "127.0.0.1:0", Integrated: true})
	if err != nil {
		t.Fatalf("New(srvRace): %v", err)
	}
	defer srvRace.Close()

	stopReaders := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					_ = srvRace.Addr()
					_ = srvRace.URL()
				}
			}
		}()
	}

	if err := srvRace.Start(ctx); err != nil {
		close(stopReaders)
		wg.Wait()
		t.Fatalf("srvRace.Start: %v", err)
	}
	if srvRace.Addr() == "" || srvRace.URL() == "" {
		close(stopReaders)
		wg.Wait()
		t.Fatalf("expected non-empty Addr/URL after Start, got %q / %q", srvRace.Addr(), srvRace.URL())
	}
	close(stopReaders)
	wg.Wait()
}
