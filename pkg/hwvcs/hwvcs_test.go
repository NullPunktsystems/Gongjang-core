package hwvcs

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type part struct {
	ID   string  `json:"id"`
	X    float64 `json:"x"`
	Note string  `json:"note,omitempty"`
}

type design struct {
	Name  string          `json:"name"`
	Parts map[string]part `json:"parts"`
}

func newDesign(name string, parts ...part) design {
	d := design{Name: name, Parts: map[string]part{}}
	for _, p := range parts {
		d.Parts[p.ID] = p
	}
	return d
}

func (d design) with(p part) design {
	out := newDesign(d.Name)
	for k, v := range d.Parts {
		out.Parts[k] = v
	}
	out.Parts[p.ID] = p
	return out
}

func (d design) without(id string) design {
	out := newDesign(d.Name)
	for k, v := range d.Parts {
		if k != id {
			out.Parts[k] = v
		}
	}
	return out
}

func mergeDesign(base *design, ours, theirs design) (design, []Conflict, int) {
	var baseParts map[string]part
	var baseName string
	if base != nil {
		baseParts, baseName = base.Parts, base.Name
	}
	vals, conflicts, applied := MergeByKey(baseParts, ours.Parts, theirs.Parts, KeyMerge[part]{
		Kind: "part",
		Reason: func(o, t part) (string, string) {
			if o.X != t.X {
				return "placement", "both branches moved " + o.ID
			}
			return "", ""
		},
	})
	name, c, took := MergeValue(baseName, base != nil, ours.Name, theirs.Name, "name", KeyMerge[string]{Kind: "name"})
	if c != nil {
		conflicts = append(conflicts, *c)
	}
	if took {
		applied++
	}
	out := newDesign(name)
	for _, v := range vals {
		out.Parts[v.ID] = v
	}
	return out, conflicts, applied
}

func newRepo(t *testing.T) *Repo[design] {
	t.Helper()
	r, err := Init(newDesign("bracket", part{ID: "p1", X: 1}), "ana", "init", Options[design]{
		Validate: func(d design) error {
			if d.Name == "" {
				return errors.New("name required")
			}
			return nil
		},
		Meta: func(d design) map[string]string { return map[string]string{"parts": strconv.Itoa(len(d.Parts))} },
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	return r
}

func mustCommit(t *testing.T, r *Repo[design], d design, msg string) *Commit {
	t.Helper()
	c, err := r.Commit(d, "ana", msg)
	if err != nil {
		t.Fatalf("Commit %q: %v", msg, err)
	}
	return c
}

func TestCommitLogResolveAndHooks(t *testing.T) {
	r := newRepo(t)
	d1 := newDesign("bracket", part{ID: "p1", X: 1}, part{ID: "p2", X: 2})
	c1 := mustCommit(t, r, d1, "add p2")
	c2 := mustCommit(t, r, d1.with(part{ID: "p3", X: 3}), "add p3")

	if len(c1.ID) != 64 || c1.ID == c2.ID {
		t.Fatalf("expected distinct sha256 ids, got %q %q", c1.ID, c2.ID)
	}
	if c2.Meta["parts"] != "3" {
		t.Fatalf("meta hook not applied: %v", c2.Meta)
	}
	if got := r.Head(); got.Branch != DefaultBranch || got.CommitID != c2.ID || got.Detached {
		t.Fatalf("unexpected head %+v", got)
	}
	log := r.Log(0)
	if len(log) != 3 || log[0].ID != c2.ID || log[1].ID != c1.ID {
		t.Fatalf("log order wrong: %d entries", len(log))
	}
	if got := r.Log(1); len(got) != 1 {
		t.Fatalf("log limit ignored: %d", len(got))
	}
	if id, err := r.Resolve(c1.ID[:8]); err != nil || id != c1.ID {
		t.Fatalf("prefix resolve: %q %v", id, err)
	}
	if _, err := r.Resolve("zzzz"); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("expected ErrRefNotFound, got %v", err)
	}
	if _, err := r.Commit(design{}, "ana", "bad"); err == nil {
		t.Fatal("validate hook should reject empty name")
	}

	// Returned commits are copies.
	c2.Tags = append(c2.Tags, "mutated")
	info, err := r.CommitInfo("HEAD")
	if err != nil || len(info.Tags) != 0 {
		t.Fatalf("commit copy leaked mutation: %v %v", info.Tags, err)
	}
}

func TestBranchCheckoutTagDelete(t *testing.T) {
	r := newRepo(t)
	base := newDesign("bracket", part{ID: "p1", X: 1})
	if err := r.CreateBranch("feature/rib"); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if err := r.CreateBranch("feature/rib"); !errors.Is(err, ErrBranchExists) {
		t.Fatalf("expected ErrBranchExists, got %v", err)
	}
	for _, bad := range []string{"", "HEAD", "../x", "a b", ".hidden", "x/"} {
		if err := r.CreateBranch(bad); !errors.Is(err, ErrInvalidRefName) {
			t.Fatalf("expected ErrInvalidRefName for %q, got %v", bad, err)
		}
	}
	if _, err := r.Checkout("feature/rib"); err != nil {
		t.Fatalf("Checkout: %v", err)
	}
	fc := mustCommit(t, r, base.with(part{ID: "rib", X: 5}), "rib")

	snap, err := r.Checkout(DefaultBranch)
	if err != nil {
		t.Fatalf("Checkout main: %v", err)
	}
	if _, ok := snap.Parts["rib"]; ok {
		t.Fatal("main must not contain feature work")
	}
	if err := r.Tag("v1", "feature/rib"); err != nil {
		t.Fatalf("Tag: %v", err)
	}
	if got := r.Tags()["v1"]; got != fc.ID {
		t.Fatalf("tag points at %q, want %q", got, fc.ID)
	}
	snap, err = r.Checkout("v1")
	if err != nil || !r.Head().Detached {
		t.Fatalf("tag checkout should detach: %v", err)
	}
	if _, ok := snap.Parts["rib"]; !ok {
		t.Fatal("tag snapshot missing rib")
	}
	// Moving a tag removes it from the previous commit.
	if err := r.Tag("v1", DefaultBranch); err != nil {
		t.Fatalf("move tag: %v", err)
	}
	if info, _ := r.CommitInfo(fc.ID); len(info.Tags) != 0 {
		t.Fatalf("stale tag left on old commit: %v", info.Tags)
	}

	if _, err := r.Checkout("feature/rib"); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteBranch("feature/rib"); !errors.Is(err, ErrBranchCheckedOut) {
		t.Fatalf("expected ErrBranchCheckedOut, got %v", err)
	}
	if _, err := r.Checkout(DefaultBranch); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteBranch("feature/rib"); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	if err := r.DeleteBranch("feature/rib"); !errors.Is(err, ErrBranchNotFound) {
		t.Fatalf("expected ErrBranchNotFound, got %v", err)
	}
}

func TestRollbackSoftAndHard(t *testing.T) {
	r := newRepo(t)
	root := r.Head().CommitID
	mustCommit(t, r, newDesign("bracket", part{ID: "p1", X: 9}), "move p1")

	snap, revert, err := r.Rollback(root[:10], false, "")
	if err != nil {
		t.Fatalf("soft rollback: %v", err)
	}
	if snap.Parts["p1"].X != 1 || !strings.HasPrefix(revert.Message, "revert to ") {
		t.Fatalf("unexpected soft rollback result %+v %q", snap, revert.Message)
	}
	if len(r.Log(0)) != 3 {
		t.Fatal("soft rollback must preserve history")
	}

	_, hardC, err := r.Rollback(root, true, "")
	if err != nil {
		t.Fatalf("hard rollback: %v", err)
	}
	if hardC.ID != root || r.Head().CommitID != root || r.Branches()[DefaultBranch] != root {
		t.Fatal("hard rollback must reset head and branch")
	}
	if len(r.Log(0)) != 1 {
		t.Fatalf("expected 1 reachable commit after hard reset, got %d", len(r.Log(0)))
	}
}

func TestMergeFastForwardCleanAndConflict(t *testing.T) {
	r := newRepo(t)
	base := newDesign("bracket", part{ID: "p1", X: 1})

	// Fast-forward.
	if err := r.CreateBranch("ff"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Checkout("ff"); err != nil {
		t.Fatal(err)
	}
	ffc := mustCommit(t, r, base.with(part{ID: "p2", X: 2}), "p2")
	if _, err := r.Checkout(DefaultBranch); err != nil {
		t.Fatal(err)
	}
	res, err := r.Merge("ff", "ana", mergeDesign)
	if err != nil || !res.FastForward || r.Head().CommitID != ffc.ID {
		t.Fatalf("fast-forward failed: %+v %v", res, err)
	}
	// Already merged.
	if res, err := r.Merge("ff", "ana", mergeDesign); err != nil || res.FastForward || res.CommitID != ffc.ID {
		t.Fatalf("already-merged should be a no-op: %+v %v", res, err)
	}

	// Clean 3-way: disjoint edits.
	cur := base.with(part{ID: "p2", X: 2})
	if err := r.CreateBranch("left"); err != nil {
		t.Fatal(err)
	}
	mustCommit(t, r, cur.with(part{ID: "main_only", X: 7}), "main edit")
	if _, err := r.Checkout("left"); err != nil {
		t.Fatal(err)
	}
	leftC := mustCommit(t, r, cur.without("p2").with(part{ID: "left_only", X: 3}), "left edit")
	if _, err := r.Checkout(DefaultBranch); err != nil {
		t.Fatal(err)
	}
	lca, err := r.FindLCA(DefaultBranch, "left")
	if err != nil || lca != ffc.ID {
		t.Fatalf("FindLCA = %q, want %q (%v)", lca, ffc.ID, err)
	}
	res, err = r.Merge("left", "ana", mergeDesign)
	if err != nil {
		t.Fatalf("clean merge: %v (%+v)", err, res.Conflicts)
	}
	got := res.Snapshot.Parts
	if _, ok := got["p2"]; ok {
		t.Fatal("theirs deletion of p2 not applied")
	}
	if _, ok := got["left_only"]; !ok {
		t.Fatal("theirs addition missing")
	}
	if _, ok := got["main_only"]; !ok {
		t.Fatal("ours addition missing")
	}
	if res.AppliedChanges != 2 || res.BaseCommitID != ffc.ID {
		t.Fatalf("applied=%d base=%q", res.AppliedChanges, res.BaseCommitID)
	}
	mc, _ := r.CommitInfo("HEAD")
	if len(mc.ParentIDs) != 2 || mc.ParentIDs[1] != leftC.ID {
		t.Fatalf("merge commit parents wrong: %v", mc.ParentIDs)
	}

	// Conflict: both sides move p1 differently.
	merged := res.Snapshot
	if err := r.CreateBranch("right"); err != nil {
		t.Fatal(err)
	}
	mustCommit(t, r, merged.with(part{ID: "p1", X: 10}), "ours move")
	if _, err := r.Checkout("right"); err != nil {
		t.Fatal(err)
	}
	mustCommit(t, r, merged.with(part{ID: "p1", X: 20}), "theirs move")
	if _, err := r.Checkout(DefaultBranch); err != nil {
		t.Fatal(err)
	}
	headBefore := r.Head().CommitID
	res, err = r.Merge("right", "ana", mergeDesign)
	if !errors.Is(err, ErrMergeConflict) {
		t.Fatalf("expected ErrMergeConflict, got %v", err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Kind != "placement" || res.Conflicts[0].ID != "p1" {
		t.Fatalf("unexpected conflicts %+v", res.Conflicts)
	}
	if r.Head().CommitID != headBefore {
		t.Fatal("conflicting merge must not move HEAD")
	}
	if _, err := r.Merge("right", "ana", nil); !errors.Is(err, ErrNoMergeFunc) {
		t.Fatalf("expected ErrNoMergeFunc, got %v", err)
	}
}

func TestMergeByKeyModifyDeleteAndSameChange(t *testing.T) {
	base := map[int]part{1: {ID: "a", X: 1}, 2: {ID: "b", X: 2}}
	ours := map[int]part{1: {ID: "a", X: 5}, 2: {ID: "b", X: 9}}
	theirs := map[int]part{2: {ID: "b", X: 9}, 3: {ID: "c", X: 3}}
	vals, conflicts, applied := MergeByKey(base, ours, theirs, KeyMerge[part]{Kind: "part"})
	if len(conflicts) != 1 || conflicts[0].ID != "1" || !strings.Contains(conflicts[0].Reason, "modify/delete") || conflicts[0].Theirs != "deleted" {
		t.Fatalf("expected modify/delete conflict on key 1, got %+v", conflicts)
	}
	if applied != 1 || len(vals) != 3 {
		t.Fatalf("applied=%d vals=%d", applied, len(vals))
	}

	v, c, took := MergeValue("x", true, "x", "y", "name", KeyMerge[string]{Kind: "name"})
	if c != nil || !took || v != "y" {
		t.Fatalf("MergeValue theirs-only change: %q %+v %v", v, c, took)
	}
	if _, c, _ := MergeValue("", false, "a", "b", "name", KeyMerge[string]{Kind: "name"}); c == nil {
		t.Fatal("divergent values without base must conflict")
	}
}

func TestDiffRefsHook(t *testing.T) {
	r := newRepo(t)
	root := r.Head().CommitID
	mustCommit(t, r, newDesign("bracket", part{ID: "p1", X: 1}, part{ID: "p2"}), "p2")
	added, err := DiffRefs(r, root, "HEAD", func(a, b design) []string {
		var out []string
		for k := range b.Parts {
			if _, ok := a.Parts[k]; !ok {
				out = append(out, k)
			}
		}
		return out
	})
	if err != nil || len(added) != 1 || added[0] != "p2" {
		t.Fatalf("DiffRefs = %v, %v", added, err)
	}
	if _, err := DiffRefs(r, "nope", "HEAD", func(a, b design) int { return 0 }); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("expected ErrRefNotFound, got %v", err)
	}
}

func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRepoPersistenceRoundTripAndIntegrity(t *testing.T) {
	r := newRepo(t)
	mustCommit(t, r, newDesign("bracket <&>", part{ID: "p1", X: 1.5, Note: "ünïcode"}), "second")
	if err := r.Tag("rel", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddComment(Comment{Target: Target{Kind: TargetPart, Ref: "p1"}, Body: "check fillet"}); err != nil {
		t.Fatal(err)
	}

	dir := tempDir(t)
	path := filepath.Join(dir, "nested", "design.hwvcs.json")
	if err := r.SaveToFile(path); err != nil {
		t.Fatalf("SaveToFile: %v", err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 file: %v %v", fi, err)
	}
	loaded, err := LoadFromFile(path, Options[design]{})
	if err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	if loaded.Head() != r.Head() || len(loaded.Log(0)) != 2 || loaded.Tags()["rel"] != r.Head().CommitID {
		t.Fatal("round trip lost history")
	}
	snap, err := loaded.SnapshotAt("rel")
	if err != nil || snap.Name != "bracket <&>" || snap.Parts["p1"].Note != "ünïcode" {
		t.Fatalf("snapshot mismatch: %+v %v", snap, err)
	}
	if loaded.Comments().Len() != 1 {
		t.Fatal("comments not persisted")
	}
	// Loaded repos keep working and re-save cleanly.
	if _, err := loaded.Commit(snap.with(part{ID: "p9"}), "bo", "after load"); err != nil {
		t.Fatal(err)
	}
	if err := loaded.SaveToFile(path); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFromFile(path, Options[design]{}); err != nil {
		t.Fatalf("reload after resave: %v", err)
	}

	// Tampering with a snapshot breaks the content hash.
	raw, _ := os.ReadFile(path)
	tampered := strings.Replace(string(raw), `"x": 1.5`, `"x": 2.5`, 1)
	if tampered == string(raw) {
		t.Fatal("tamper target not found in saved file")
	}
	if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFromFile(path, Options[design]{}); !errors.Is(err, ErrCorruptRepo) {
		t.Fatalf("expected ErrCorruptRepo, got %v", err)
	}

	if _, err := LoadFromFile(path, Options[design]{Schema: "other.v1"}); err == nil {
		t.Fatal("expected schema or integrity error")
	}
}

func TestRepoPathSafety(t *testing.T) {
	r := newRepo(t)
	dir := tempDir(t)
	if err := r.SaveToFile(dir + "/../escape.json"); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected traversal rejection, got %v", err)
	}
	if err := r.SaveToFile("bad\x00name"); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected NUL rejection, got %v", err)
	}
	target := filepath.Join(dir, "real.json")
	if err := r.SaveToFile(target); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := r.SaveToFile(link); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected symlink write rejection, got %v", err)
	}
	if _, err := LoadFromFile(link, Options[design]{}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected symlink read rejection, got %v", err)
	}
	linkDir := filepath.Join(dir, "linkdir")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveToFile(filepath.Join(linkDir, "x.json")); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected symlinked ancestor rejection, got %v", err)
	}
}

func TestCommentStoreCRUDThreadsAndFilters(t *testing.T) {
	s := NewCommentStore()
	if _, err := s.Add(Comment{Target: Target{Kind: TargetPart}, Body: "x"}); !errors.Is(err, ErrInvalidComment) {
		t.Fatalf("missing ref must fail: %v", err)
	}
	if _, err := s.Add(Comment{Target: Target{Kind: TargetRegion}, Body: "x"}); !errors.Is(err, ErrInvalidComment) {
		t.Fatalf("region without radius must fail: %v", err)
	}
	if _, err := s.Add(Comment{Target: Target{Kind: TargetPart, Ref: "a"}}); !errors.Is(err, ErrInvalidComment) {
		t.Fatalf("empty title/body must fail: %v", err)
	}
	if _, err := s.Add(Comment{Target: Target{Kind: TargetPart, Ref: "a"}, Body: "x", Severity: "LOL"}); !errors.Is(err, ErrInvalidComment) {
		t.Fatalf("bad severity must fail: %v", err)
	}

	spar, err := s.Add(Comment{Target: Target{Kind: TargetPart, Ref: "wing_spar"}, Anchor: Vec3{1, 2, 3}, Title: "Spar crack", Severity: SeverityBlocker, Author: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	if spar.ID != "CMT-0001" || spar.Status != StatusOpen || spar.Author != "ana" || spar.CreatedAt.IsZero() {
		t.Fatalf("defaults not applied: %+v", spar)
	}
	pin, err := s.Add(Comment{Target: Target{Kind: TargetPin, Ref: "U1.14"}, Anchor: Vec3{10, 10, 0}, Body: "  NC pin  ", CommitID: "abcdef12"})
	if err != nil {
		t.Fatal(err)
	}
	if pin.Body != "NC pin" || pin.Author != "engineer" || pin.Severity != SeverityInfo {
		t.Fatalf("normalization failed: %+v", pin)
	}
	region, err := s.Add(Comment{Target: Target{Kind: TargetRegion, Radius: 5}, Anchor: Vec3{100, 0, 0}, Body: "keep-out", Severity: SeverityWarn})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(Comment{ID: pin.ID, Target: Target{Kind: TargetNet, Ref: "GND"}, Body: "dup"}); !errors.Is(err, ErrInvalidComment) {
		t.Fatalf("duplicate id must fail: %v", err)
	}

	if _, err := s.Reply(spar.ID, "bo", "  "); !errors.Is(err, ErrInvalidComment) {
		t.Fatalf("empty reply must fail: %v", err)
	}
	rep, err := s.Reply(spar.ID, "bo", "Doubler added")
	if err != nil || rep.ID != spar.ID+"-R1" {
		t.Fatalf("reply: %+v %v", rep, err)
	}
	if _, err := s.Reply("missing", "bo", "x"); !errors.Is(err, ErrCommentNotFound) {
		t.Fatalf("expected ErrCommentNotFound, got %v", err)
	}
	if s.OpenBlockerCount() != 1 || len(s.OpenBlockers()) != 1 {
		t.Fatal("expected one open blocker")
	}
	if err := s.Resolve(spar.ID, "bo", "verified by FEA"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(spar.ID)
	if got.Status != StatusResolved || got.ResolvedBy != "bo" || got.ResolvedAt == nil || len(got.Replies) != 2 || got.Replies[1].Body != "RESOLVED: verified by FEA" {
		t.Fatalf("resolve state wrong: %+v", got)
	}
	if s.OpenBlockerCount() != 0 {
		t.Fatal("resolved blocker still counted")
	}
	if err := s.Reopen(spar.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(spar.ID); got.Status != StatusOpen || got.ResolvedAt != nil || got.ResolvedBy != "" {
		t.Fatalf("reopen state wrong: %+v", got)
	}

	// Copies are isolated from the store.
	got.Replies[0].Body = "mutated"
	if again, _ := s.Get(spar.ID); again.Replies[0].Body == "mutated" {
		t.Fatal("Get leaked internal slice")
	}

	list := s.List()
	if len(list) != 3 || list[0].ID != spar.ID || list[1].ID != region.ID {
		t.Fatalf("list order wrong: %v", ids(list))
	}
	if f := s.Filter(Filter{Kind: TargetPin, Ref: "u1.14"}); len(f) != 1 || f[0].ID != pin.ID {
		t.Fatalf("kind/ref filter: %v", ids(f))
	}
	if f := s.Filter(Filter{CommitID: "abcd"}); len(f) != 1 {
		t.Fatalf("commit prefix filter: %v", ids(f))
	}
	if f := s.Filter(Filter{Severity: SeverityWarn, Status: StatusOpen}); len(f) != 1 || f[0].ID != region.ID {
		t.Fatalf("severity/status filter: %v", ids(f))
	}

	if near := s.Near(Vec3{1, 2, 4}, 1.5); len(near) != 1 || near[0].ID != spar.ID {
		t.Fatalf("3D Near: %v", ids(near))
	}
	if near := s.Near(Vec3{1, 2, 10}, 1.5); len(near) != 0 {
		t.Fatalf("3D Near must respect Z: %v", ids(near))
	}
	if near := s.Near2D(1, 2, 0.1); len(near) != 1 {
		t.Fatalf("2D Near must ignore Z: %v", ids(near))
	}
	if near := s.Near(Vec3{106, 0, 0}, 1.5); len(near) != 1 || near[0].ID != region.ID {
		t.Fatalf("region radius should extend reach: %v", ids(near))
	}
	if near := s.Near(Vec3{0, 0, 0}, -1); len(near) != 0 {
		t.Fatal("negative radius must return nothing")
	}

	ft := region.Focus(2.2)
	if ft.Radius != 5 || ft.Label != region.ID {
		t.Fatalf("focus: %+v", ft)
	}
	if ft := spar.Focus(2.2); ft.Label != "Spar crack" || ft.Radius != 2.2 {
		t.Fatalf("focus: %+v", ft)
	}

	if err := s.Delete(pin.ID); err != nil || s.Len() != 2 {
		t.Fatalf("delete: %v len=%d", err, s.Len())
	}
	if err := s.Delete(pin.ID); !errors.Is(err, ErrCommentNotFound) {
		t.Fatalf("expected ErrCommentNotFound, got %v", err)
	}
	// IDs are never reused after deletion.
	next, err := s.Add(Comment{Target: Target{Kind: TargetNet, Ref: "GND"}, Body: "stitch vias"})
	if err != nil || next.ID != "CMT-0004" {
		t.Fatalf("expected fresh id CMT-0004, got %q %v", next.ID, err)
	}
}

func TestCommentStorePersistence(t *testing.T) {
	s := NewCommentStore()
	for i := range 3 {
		if _, err := s.Add(Comment{Target: Target{Kind: TargetPart, Ref: "p" + strconv.Itoa(i)}, Anchor: Vec3{float64(i), 0, 0}, Body: "note"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Resolve("CMT-0002", "ana", ""); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(tempDir(t), "comments.json")
	if err := s.SaveToFile(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadCommentsFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Len() != 3 {
		t.Fatalf("len=%d", loaded.Len())
	}
	if c, ok := loaded.Get("CMT-0002"); !ok || c.Status != StatusResolved || c.ResolvedAt == nil {
		t.Fatalf("resolved state lost: %+v", c)
	}
	if c, err := loaded.Add(Comment{Target: Target{Kind: TargetPart, Ref: "q"}, Body: "n"}); err != nil || c.ID != "CMT-0004" {
		t.Fatalf("sequence not restored: %q %v", c.ID, err)
	}

	// Bare-array form (legacy Aperture stores) is accepted and preserves high sequence numbers.
	arr := `[{"id":"cmt-0007","target":{"kind":"part","ref":"fuselage"},"anchor":{"x":1,"y":2,"z":3},"body":"b","severity":"WARN","status":"OPEN"}]`
	legacy := NewCommentStore()
	if err := json.Unmarshal([]byte(arr), legacy); err != nil {
		t.Fatal(err)
	}
	if c, ok := legacy.Get("cmt-0007"); !ok || c.Replies == nil || c.Anchor.Z != 3 {
		t.Fatalf("legacy load: %+v", c)
	}
	if next, err := legacy.Add(Comment{Target: Target{Kind: TargetPart, Ref: "wing"}, Body: "after legacy"}); err != nil || next.ID != "CMT-0008" {
		t.Fatalf("expected CMT-0008 after loading cmt-0007, got %q (err=%v)", next.ID, err)
	}
	if err := json.Unmarshal([]byte(`[{"id":"a"},{"id":"a"}]`), NewCommentStore()); !errors.Is(err, ErrInvalidComment) {
		t.Fatalf("duplicate ids must be rejected, got %v", err)
	}
}

func TestParseRepoRejectsDesyncedAttachedHead(t *testing.T) {
	r := newRepo(t)
	rootID := r.Head().CommitID
	c2 := mustCommit(t, r, newDesign("bracket", part{ID: "p1", X: 2}), "second")
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	// Desync attached HEAD from branches["main"] while keeping all commit hashes valid.
	st["head_commit_id"] = rootID
	branches := st["branches"].(map[string]any)
	branches[DefaultBranch] = c2.ID
	corruptRaw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseRepo(corruptRaw, Options[design]{}); !errors.Is(err, ErrCorruptRepo) {
		t.Fatalf("expected ErrCorruptRepo for desynced attached head, got %v", err)
	}
}

func TestConcurrentRepoAndComments(t *testing.T) {
	r := newRepo(t)
	store := r.Comments()
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20 {
				id := "w" + strconv.Itoa(w) + "_" + strconv.Itoa(i)
				if _, err := r.Commit(newDesign("bracket", part{ID: id}), "w", id); err != nil {
					t.Error(err)
					return
				}
				_ = r.Log(5)
				_, _ = r.SnapshotAt("HEAD")
				_ = r.Head()
				if _, err := store.Add(Comment{Target: Target{Kind: TargetPart, Ref: id}, Body: "c"}); err != nil {
					t.Error(err)
					return
				}
				_ = store.Near(Vec3{}, 1)
				_, _ = json.Marshal(r)
			}
		}()
	}
	wg.Wait()
	if n := len(r.Log(0)); n != 161 {
		t.Fatalf("expected 161 commits, got %d", n)
	}
	if store.Len() != 160 {
		t.Fatalf("expected 160 comments, got %d", store.Len())
	}
}

func ids(cs []Comment) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}
