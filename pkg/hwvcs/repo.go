// Package hwvcs is a domain-agnostic, Git-style hardware version control
// engine: content-addressed SHA-256 snapshot commits of any JSON-serializable
// design type, branches, tags, checkout/rollback, lowest-common-ancestor
// discovery, generic 3-way structured merges, and spatial review comments.
package hwvcs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultSchema identifies the serialized repository format.
	DefaultSchema = "gongjang.hwvcs.v1"

	// MaxRepoFileBytes bounds repository reads, writes, and snapshots to 32 MiB.
	MaxRepoFileBytes = 32 << 20

	// DefaultBranch is the initial branch created by Init.
	DefaultBranch = "main"

	minCommitPrefixLen = 4
	detachedBranch     = "detached"
)

var (
	ErrEmptyRepo        = errors.New("hwvcs: empty repository")
	ErrRefNotFound      = errors.New("hwvcs: reference not found")
	ErrAmbiguousRef     = errors.New("hwvcs: ambiguous commit prefix")
	ErrBranchExists     = errors.New("hwvcs: branch already exists")
	ErrBranchNotFound   = errors.New("hwvcs: branch not found")
	ErrBranchCheckedOut = errors.New("hwvcs: cannot delete the checked-out branch")
	ErrInvalidRefName   = errors.New("hwvcs: invalid reference name")
	ErrMergeConflict    = errors.New("hwvcs: merge conflict detected")
	ErrNoMergeFunc      = errors.New("hwvcs: nil merge function")
	ErrRepoTooLarge     = errors.New("hwvcs: repository exceeds 32 MiB limit")
	ErrUnsafePath       = errors.New("hwvcs: unsafe file path")
	ErrCorruptRepo      = errors.New("hwvcs: corrupt repository")
	ErrSchemaMismatch   = errors.New("hwvcs: repository schema mismatch")
)

// Commit is an immutable, content-addressed SHA-256 design snapshot.
type Commit struct {
	ID        string            `json:"id"`
	ParentIDs []string          `json:"parent_ids"`
	Branch    string            `json:"branch"`
	Author    string            `json:"author"`
	Timestamp time.Time         `json:"timestamp"`
	Message   string            `json:"message"`
	Tags      []string          `json:"tags"`
	Meta      map[string]string `json:"meta,omitempty"`
	Snapshot  json.RawMessage   `json:"snapshot"`
}

// Conflict describes one semantic 3-way merge conflict.
type Conflict struct {
	Kind   string `json:"entity_kind"`
	ID     string `json:"entity_id"`
	Reason string `json:"reason"`
	Ours   string `json:"ours_desc"`
	Theirs string `json:"theirs_desc"`
}

// MergeResult reports the outcome of a 3-way merge.
type MergeResult[T any] struct {
	Merged         bool       `json:"merged"`
	FastForward    bool       `json:"fast_forward,omitempty"`
	CommitID       string     `json:"commit_id,omitempty"`
	BaseCommitID   string     `json:"base_commit_id,omitempty"`
	SourceCommitID string     `json:"source_commit_id,omitempty"`
	Snapshot       T          `json:"-"`
	Conflicts      []Conflict `json:"conflicts"`
	AppliedChanges int        `json:"applied_changes"`
}

// MergeFunc merges ours and theirs relative to base (nil when the histories
// share no ancestor), returning the merged design, conflicts, and the number
// of changes taken from theirs.
type MergeFunc[T any] func(base *T, ours, theirs T) (merged T, conflicts []Conflict, applied int)

// Options customizes a Repo. All fields are optional.
type Options[T any] struct {
	// Schema overrides DefaultSchema; LoadFromFile rejects other schemas.
	Schema string
	// Validate is called on every snapshot before it is committed.
	Validate func(T) error
	// Meta derives commit metadata (e.g. part counts, DRC totals) for history views.
	Meta func(T) map[string]string
	// Now overrides the commit clock (tests).
	Now func() time.Time
}

// Head describes the current HEAD position.
type Head struct {
	Branch   string `json:"branch"`
	CommitID string `json:"commit_id"`
	Detached bool   `json:"detached,omitempty"`
}

type repoState struct {
	Schema       string             `json:"schema"`
	HeadBranch   string             `json:"head_branch"`
	HeadCommitID string             `json:"head_commit_id"`
	Detached     bool               `json:"detached,omitempty"`
	Branches     map[string]string  `json:"branches"`
	Tags         map[string]string  `json:"tags"`
	Commits      map[string]*Commit `json:"commits"`
	CommitOrder  []string           `json:"commit_order"`
	Comments     *CommentStore      `json:"comments,omitempty"`
}

// Repo is a self-contained, concurrency-safe version control store for
// snapshots of type T. T must round-trip through encoding/json.
type Repo[T any] struct {
	mu   sync.RWMutex
	opts Options[T]
	st   repoState
}

// Init creates a repository whose first commit on DefaultBranch is snapshot.
func Init[T any](snapshot T, author, msg string, opts Options[T]) (*Repo[T], error) {
	if opts.Schema == "" {
		opts.Schema = DefaultSchema
	}
	if strings.TrimSpace(msg) == "" {
		msg = "initial snapshot"
	}
	r := &Repo[T]{
		opts: opts,
		st: repoState{
			Schema:      opts.Schema,
			HeadBranch:  DefaultBranch,
			Branches:    map[string]string{},
			Tags:        map[string]string{},
			Commits:     map[string]*Commit{},
			CommitOrder: []string{},
			Comments:    NewCommentStore(),
		},
	}
	c, err := r.buildCommit(snapshot, nil, DefaultBranch, author, msg)
	if err != nil {
		return nil, err
	}
	r.storeCommit(c)
	r.st.Branches[DefaultBranch] = c.ID
	r.st.HeadCommitID = c.ID
	return r, nil
}

// Commit records snapshot as a new commit on the current branch (or detached HEAD).
func (r *Repo[T]) Commit(snapshot T, author, msg string) (*Commit, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.st.HeadCommitID == "" {
		return nil, ErrEmptyRepo
	}
	if strings.TrimSpace(msg) == "" {
		msg = "revision"
	}
	return r.commitLocked(snapshot, []string{r.st.HeadCommitID}, author, msg)
}

func (r *Repo[T]) commitLocked(snapshot T, parents []string, author, msg string) (*Commit, error) {
	branch := r.st.HeadBranch
	if r.st.Detached {
		branch = detachedBranch
	}
	c, err := r.buildCommit(snapshot, parents, branch, author, msg)
	if err != nil {
		return nil, err
	}
	r.storeCommit(c)
	r.moveHeadLocked(c.ID)
	return cloneCommit(c), nil
}

// moveHeadLocked points HEAD (and the attached branch) at id.
func (r *Repo[T]) moveHeadLocked(id string) {
	r.st.HeadCommitID = id
	if !r.st.Detached && r.st.HeadBranch != "" {
		r.st.Branches[r.st.HeadBranch] = id
	}
}

func (r *Repo[T]) storeCommit(c *Commit) {
	r.st.Commits[c.ID] = c
	r.st.CommitOrder = append(r.st.CommitOrder, c.ID)
}

// Head returns the current HEAD position.
func (r *Repo[T]) Head() Head {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return Head{Branch: r.st.HeadBranch, CommitID: r.st.HeadCommitID, Detached: r.st.Detached}
}

// Schema returns the repository schema identifier.
func (r *Repo[T]) Schema() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.st.Schema
}

// Branches returns a copy of the branch -> commit ID map.
func (r *Repo[T]) Branches() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return copyMap(r.st.Branches)
}

// Tags returns a copy of the tag -> commit ID map.
func (r *Repo[T]) Tags() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return copyMap(r.st.Tags)
}

// CreateBranch creates a branch pointing at the current HEAD commit.
func (r *Repo[T]) CreateBranch(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.st.HeadCommitID == "" {
		return ErrEmptyRepo
	}
	name = strings.TrimSpace(name)
	if !isValidRefName(name) {
		return fmt.Errorf("%w: %q", ErrInvalidRefName, name)
	}
	if _, exists := r.st.Branches[name]; exists {
		return fmt.Errorf("%w: %q", ErrBranchExists, name)
	}
	r.st.Branches[name] = r.st.HeadCommitID
	return nil
}

// DeleteBranch removes a branch pointer. Commits remain in the store.
func (r *Repo[T]) DeleteBranch(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	name = strings.TrimSpace(name)
	if _, ok := r.st.Branches[name]; !ok {
		return fmt.Errorf("%w: %q", ErrBranchNotFound, name)
	}
	if !r.st.Detached && r.st.HeadBranch == name {
		return fmt.Errorf("%w: %q", ErrBranchCheckedOut, name)
	}
	delete(r.st.Branches, name)
	return nil
}

// Checkout moves HEAD to a branch (attached), or to a tag, full commit ID,
// unambiguous ID prefix, or "HEAD" (detached), returning the restored snapshot.
func (r *Repo[T]) Checkout(ref string) (T, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var zero T
	if r.st.HeadCommitID == "" {
		return zero, ErrEmptyRepo
	}
	ref = strings.TrimSpace(ref)
	if id, ok := r.st.Branches[ref]; ok {
		snap, err := r.snapshotLocked(id)
		if err != nil {
			return zero, err
		}
		r.st.HeadBranch = ref
		r.st.HeadCommitID = id
		r.st.Detached = false
		return snap, nil
	}
	id, err := r.resolveLocked(ref)
	if err != nil {
		return zero, err
	}
	snap, err := r.snapshotLocked(id)
	if err != nil {
		return zero, err
	}
	r.st.HeadCommitID = id
	r.st.Detached = true
	return snap, nil
}

// Rollback restores the design at ref. When hard is false a non-destructive
// revert commit is appended; when hard is true HEAD (and the attached branch)
// is reset directly to ref.
func (r *Repo[T]) Rollback(ref string, hard bool, author string) (T, *Commit, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var zero T
	if r.st.HeadCommitID == "" {
		return zero, nil, ErrEmptyRepo
	}
	id, err := r.resolveLocked(ref)
	if err != nil {
		return zero, nil, err
	}
	snap, err := r.snapshotLocked(id)
	if err != nil {
		return zero, nil, err
	}
	if hard {
		r.moveHeadLocked(id)
		return snap, cloneCommit(r.st.Commits[id]), nil
	}
	if strings.TrimSpace(author) == "" {
		author = r.st.Commits[id].Author
	}
	c, err := r.commitLocked(snap, []string{r.st.HeadCommitID}, author, "revert to "+shortID(id))
	if err != nil {
		return zero, nil, err
	}
	return snap, c, nil
}

// Tag attaches (or moves) a tag to ref, or to HEAD when ref is empty.
func (r *Repo[T]) Tag(name, ref string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.st.HeadCommitID == "" {
		return ErrEmptyRepo
	}
	name = strings.TrimSpace(name)
	if !isValidRefName(name) {
		return fmt.Errorf("%w: %q", ErrInvalidRefName, name)
	}
	if strings.TrimSpace(ref) == "" {
		ref = r.st.HeadCommitID
	}
	id, err := r.resolveLocked(ref)
	if err != nil {
		return err
	}
	if prev, ok := r.st.Tags[name]; ok && prev != id {
		if pc, ok := r.st.Commits[prev]; ok {
			pc.Tags = slices.DeleteFunc(pc.Tags, func(s string) bool { return s == name })
		}
	}
	r.st.Tags[name] = id
	c := r.st.Commits[id]
	if !slices.Contains(c.Tags, name) {
		c.Tags = append(c.Tags, name)
		sort.Strings(c.Tags)
	}
	return nil
}

// Resolve resolves a branch, tag, "HEAD", full commit ID, or unambiguous
// prefix (>= 4 hex chars) to a full commit ID.
func (r *Repo[T]) Resolve(ref string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.resolveLocked(ref)
}

// CommitInfo returns a copy of the commit that ref resolves to.
func (r *Repo[T]) CommitInfo(ref string) (*Commit, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, err := r.resolveLocked(ref)
	if err != nil {
		return nil, err
	}
	return cloneCommit(r.st.Commits[id]), nil
}

// SnapshotAt decodes the design stored at ref without moving HEAD.
func (r *Repo[T]) SnapshotAt(ref string) (T, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, err := r.resolveLocked(ref)
	if err != nil {
		var zero T
		return zero, err
	}
	return r.snapshotLocked(id)
}

// Log returns commits reachable from HEAD, newest first. limit <= 0 returns all.
func (r *Repo[T]) Log(limit int) []*Commit {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []*Commit{}
	if r.st.HeadCommitID == "" {
		return out
	}
	visited := map[string]bool{}
	queue := []string{r.st.HeadCommitID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if visited[id] {
			continue
		}
		visited[id] = true
		c, ok := r.st.Commits[id]
		if !ok {
			continue
		}
		out = append(out, cloneCommit(c))
		queue = append(queue, c.ParentIDs...)
	}
	order := make(map[string]int, len(r.st.CommitOrder))
	for i, id := range r.st.CommitOrder {
		order[id] = i
	}
	sort.Slice(out, func(i, j int) bool {
		oi, okI := order[out[i].ID]
		oj, okJ := order[out[j].ID]
		if okI && okJ && oi != oj {
			return oi > oj
		}
		if !out[i].Timestamp.Equal(out[j].Timestamp) {
			return out[i].Timestamp.After(out[j].Timestamp)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// FindLCA returns the nearest common ancestor commit ID of two refs, or ""
// when their histories are disjoint.
func (r *Repo[T]) FindLCA(refA, refB string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, err := r.resolveLocked(refA)
	if err != nil {
		return "", err
	}
	b, err := r.resolveLocked(refB)
	if err != nil {
		return "", err
	}
	return r.findLCALocked(a, b), nil
}

// DiffRefs decodes the snapshots at from and to and hands them to diff, so
// domain packages can plug in their own structural diff engine.
func DiffRefs[T, D any](r *Repo[T], from, to string, diff func(a, b T) D) (D, error) {
	var zero D
	if diff == nil {
		return zero, errors.New("hwvcs: nil diff function")
	}
	a, err := r.SnapshotAt(from)
	if err != nil {
		return zero, fmt.Errorf("hwvcs: resolve from ref %q: %w", from, err)
	}
	b, err := r.SnapshotAt(to)
	if err != nil {
		return zero, fmt.Errorf("hwvcs: resolve to ref %q: %w", to, err)
	}
	return diff(a, b), nil
}

// Merge 3-way merges sourceRef into HEAD using mergeFn. Fast-forwards and
// already-merged histories are handled without calling mergeFn. On conflict,
// the result carries the conflicts and the error wraps ErrMergeConflict.
func (r *Repo[T]) Merge(sourceRef, author string, mergeFn MergeFunc[T]) (MergeResult[T], error) {
	res := MergeResult[T]{Conflicts: []Conflict{}}
	if mergeFn == nil {
		return res, ErrNoMergeFunc
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.st.HeadCommitID == "" {
		return res, ErrEmptyRepo
	}
	sourceRef = strings.TrimSpace(sourceRef)
	sourceID, err := r.resolveLocked(sourceRef)
	if err != nil {
		return res, err
	}
	oursID := r.st.HeadCommitID
	res.SourceCommitID = sourceID

	lca := r.findLCALocked(oursID, sourceID)
	res.BaseCommitID = lca
	switch {
	case oursID == sourceID || lca == sourceID:
		snap, err := r.snapshotLocked(oursID)
		if err != nil {
			return res, err
		}
		res.Merged, res.CommitID, res.Snapshot = true, oursID, snap
		return res, nil
	case lca == oursID:
		snap, err := r.snapshotLocked(sourceID)
		if err != nil {
			return res, err
		}
		r.moveHeadLocked(sourceID)
		res.Merged, res.FastForward, res.CommitID, res.Snapshot = true, true, sourceID, snap
		return res, nil
	}

	var base *T
	if lca != "" {
		b, err := r.snapshotLocked(lca)
		if err != nil {
			return res, err
		}
		base = &b
	}
	ours, err := r.snapshotLocked(oursID)
	if err != nil {
		return res, err
	}
	theirs, err := r.snapshotLocked(sourceID)
	if err != nil {
		return res, err
	}
	merged, conflicts, applied := mergeFn(base, ours, theirs)
	res.AppliedChanges = applied
	if len(conflicts) > 0 {
		res.Conflicts = sortConflicts(conflicts)
		return res, fmt.Errorf("%w: %d conflict(s) merging %q", ErrMergeConflict, len(conflicts), sourceRef)
	}

	into := r.st.HeadBranch
	if r.st.Detached {
		into = detachedBranch
	}
	c, err := r.commitLocked(merged, []string{oursID, sourceID}, author,
		fmt.Sprintf("merge %q into %q", sourceRef, into))
	if err != nil {
		return res, err
	}
	res.Merged, res.CommitID, res.Snapshot = true, c.ID, merged
	return res, nil
}

// Comments returns the repository's review comment store.
func (r *Repo[T]) Comments() *CommentStore {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.st.Comments == nil {
		r.st.Comments = NewCommentStore()
	}
	return r.st.Comments
}

// AddComment pins a review comment to the repository, defaulting CommitID to HEAD.
func (r *Repo[T]) AddComment(c Comment) (Comment, error) {
	if c.CommitID == "" {
		c.CommitID = r.Head().CommitID
	}
	return r.Comments().Add(c)
}

// MarshalJSON serializes the full repository state.
func (r *Repo[T]) MarshalJSON() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return json.Marshal(&r.st)
}

// SaveToFile atomically writes the repository to path (0600, <= 32 MiB),
// rejecting traversal segments and symlinked paths.
func (r *Repo[T]) SaveToFile(path string) error {
	r.mu.RLock()
	data, err := json.MarshalIndent(&r.st, "", "  ")
	r.mu.RUnlock()
	if err != nil {
		return fmt.Errorf("hwvcs: marshal repo: %w", err)
	}
	return writeFileSafe(path, data)
}

// LoadFromFile reads a repository written by SaveToFile, verifying schema,
// references, and every commit's content hash.
func LoadFromFile[T any](path string, opts Options[T]) (*Repo[T], error) {
	data, err := readFileSafe(path)
	if err != nil {
		return nil, err
	}
	return ParseRepo(data, opts)
}

// ParseRepo decodes and integrity-checks a serialized repository.
func ParseRepo[T any](data []byte, opts Options[T]) (*Repo[T], error) {
	if len(data) > MaxRepoFileBytes {
		return nil, ErrRepoTooLarge
	}
	if opts.Schema == "" {
		opts.Schema = DefaultSchema
	}
	var st repoState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("hwvcs: parse repo: %w", err)
	}
	if st.Schema == "" {
		st.Schema = opts.Schema
	}
	if st.Schema != opts.Schema {
		return nil, fmt.Errorf("%w: got %q, want %q", ErrSchemaMismatch, st.Schema, opts.Schema)
	}
	if st.Branches == nil {
		st.Branches = map[string]string{}
	}
	if st.Tags == nil {
		st.Tags = map[string]string{}
	}
	if st.Commits == nil {
		st.Commits = map[string]*Commit{}
	}
	if st.CommitOrder == nil {
		st.CommitOrder = []string{}
	}
	if st.Comments == nil {
		st.Comments = NewCommentStore()
	}
	if err := verifyState(&st); err != nil {
		return nil, err
	}
	return &Repo[T]{opts: opts, st: st}, nil
}

func verifyState(st *repoState) error {
	for key, c := range st.Commits {
		if c == nil || c.ID != key {
			return fmt.Errorf("%w: commit key %q mismatch", ErrCorruptRepo, key)
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, c.Snapshot); err != nil {
			return fmt.Errorf("%w: commit %s snapshot: %v", ErrCorruptRepo, shortID(key), err)
		}
		c.Snapshot = json.RawMessage(buf.Bytes())
		if c.ParentIDs == nil {
			c.ParentIDs = []string{}
		}
		if c.Tags == nil {
			c.Tags = []string{}
		}
		if hashCommit(c.ParentIDs, c.Author, c.Timestamp, c.Message, c.Snapshot) != c.ID {
			return fmt.Errorf("%w: commit %s content hash mismatch", ErrCorruptRepo, shortID(key))
		}
		for _, p := range c.ParentIDs {
			if _, ok := st.Commits[p]; !ok {
				return fmt.Errorf("%w: commit %s has missing parent %s", ErrCorruptRepo, shortID(key), shortID(p))
			}
		}
	}
	if st.HeadCommitID != "" {
		if _, ok := st.Commits[st.HeadCommitID]; !ok {
			return fmt.Errorf("%w: head commit %q missing", ErrCorruptRepo, st.HeadCommitID)
		}
	}
	for kind, refs := range map[string]map[string]string{"branch": st.Branches, "tag": st.Tags} {
		for name, id := range refs {
			if _, ok := st.Commits[id]; !ok {
				return fmt.Errorf("%w: %s %q points at missing commit %q", ErrCorruptRepo, kind, name, id)
			}
		}
	}
	return nil
}

func (r *Repo[T]) buildCommit(snapshot T, parents []string, branch, author, msg string) (*Commit, error) {
	if r.opts.Validate != nil {
		if err := r.opts.Validate(snapshot); err != nil {
			return nil, fmt.Errorf("hwvcs: validate snapshot: %w", err)
		}
	}
	snap, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("hwvcs: marshal snapshot: %w", err)
	}
	if len(snap) > MaxRepoFileBytes {
		return nil, fmt.Errorf("%w: snapshot %d bytes", ErrRepoTooLarge, len(snap))
	}
	now := time.Now
	if r.opts.Now != nil {
		now = r.opts.Now
	}
	ts := now().UTC()
	author = normalizeAuthor(author)
	msg = strings.TrimSpace(msg)
	parentCopy := append([]string{}, parents...)

	id := hashCommit(parentCopy, author, ts, msg, snap)
	for r.st.Commits[id] != nil {
		ts = ts.Add(time.Nanosecond)
		id = hashCommit(parentCopy, author, ts, msg, snap)
	}

	var meta map[string]string
	if r.opts.Meta != nil {
		meta = copyMap(r.opts.Meta(snapshot))
	}
	return &Commit{
		ID:        id,
		ParentIDs: parentCopy,
		Branch:    branch,
		Author:    author,
		Timestamp: ts,
		Message:   msg,
		Tags:      []string{},
		Meta:      meta,
		Snapshot:  snap,
	}, nil
}

func hashCommit(parents []string, author string, ts time.Time, msg string, snap []byte) string {
	h := sha256.New()
	for _, part := range []string{strings.Join(parents, ","), author, ts.UTC().Format(time.RFC3339Nano), msg} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	h.Write(snap)
	return hex.EncodeToString(h.Sum(nil))
}

func (r *Repo[T]) resolveLocked(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("%w: empty ref", ErrRefNotFound)
	}
	if ref == "HEAD" {
		if r.st.HeadCommitID == "" {
			return "", ErrEmptyRepo
		}
		return r.st.HeadCommitID, nil
	}
	if id, ok := r.st.Branches[ref]; ok {
		return id, nil
	}
	if id, ok := r.st.Tags[ref]; ok {
		return id, nil
	}
	if _, ok := r.st.Commits[ref]; ok {
		return ref, nil
	}
	if len(ref) >= minCommitPrefixLen {
		lower := strings.ToLower(ref)
		var match string
		n := 0
		for id := range r.st.Commits {
			if strings.HasPrefix(id, lower) {
				match = id
				n++
			}
		}
		switch {
		case n == 1:
			return match, nil
		case n > 1:
			return "", fmt.Errorf("%w: %q matches %d commits", ErrAmbiguousRef, ref, n)
		}
	}
	return "", fmt.Errorf("%w: %q", ErrRefNotFound, ref)
}

func (r *Repo[T]) snapshotLocked(id string) (T, error) {
	var out T
	c, ok := r.st.Commits[id]
	if !ok {
		return out, fmt.Errorf("%w: %q", ErrRefNotFound, id)
	}
	if err := json.Unmarshal(c.Snapshot, &out); err != nil {
		return out, fmt.Errorf("hwvcs: decode snapshot %s: %w", shortID(id), err)
	}
	return out, nil
}

type lcaNode struct {
	id   string
	dist int
}

func (r *Repo[T]) findLCALocked(a, b string) string {
	distA := map[string]int{}
	queue := []lcaNode{{a, 0}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if prev, seen := distA[cur.id]; seen && prev <= cur.dist {
			continue
		}
		distA[cur.id] = cur.dist
		if c, ok := r.st.Commits[cur.id]; ok {
			for _, p := range c.ParentIDs {
				queue = append(queue, lcaNode{p, cur.dist + 1})
			}
		}
	}

	best, bestScore := "", math.MaxInt
	visited := map[string]bool{}
	queue = []lcaNode{{b, 0}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur.id] {
			continue
		}
		visited[cur.id] = true
		if da, ok := distA[cur.id]; ok {
			if score := da + cur.dist; score < bestScore || (score == bestScore && cur.id < best) {
				best, bestScore = cur.id, score
			}
		}
		if c, ok := r.st.Commits[cur.id]; ok {
			for _, p := range c.ParentIDs {
				if !visited[p] {
					queue = append(queue, lcaNode{p, cur.dist + 1})
				}
			}
		}
	}
	return best
}

// KeyMerge configures MergeByKey for one entity collection.
type KeyMerge[V any] struct {
	// Kind labels conflicts (e.g. "component", "trace", "part").
	Kind string
	// Describe renders a value for conflict reports; nil uses compact JSON.
	Describe func(V) string
	// Reason optionally refines the conflict kind/reason when both sides
	// modified an entity; return reason == "" to keep the default.
	Reason func(ours, theirs V) (kind, reason string)
	// Equal compares values; nil uses canonical JSON equality.
	Equal func(a, b V) bool
}

// MergeByKey performs a 3-way merge of keyed entity maps. Entities changed on
// only one side are taken from that side; identical changes on both sides
// merge cleanly; divergent changes (including modify/delete) are reported as
// conflicts and keep ours. Output and conflicts are ordered by key.
func MergeByKey[K comparable, V any](base, ours, theirs map[K]V, spec KeyMerge[V]) ([]V, []Conflict, int) {
	equal := spec.Equal
	if equal == nil {
		equal = func(a, b V) bool { return equalJSON(a, b) }
	}
	describe := spec.Describe
	if describe == nil {
		describe = func(v V) string {
			raw, err := json.Marshal(v)
			if err != nil {
				return fmt.Sprint(v)
			}
			return string(raw)
		}
	}

	keySet := map[K]struct{}{}
	for _, m := range []map[K]V{base, ours, theirs} {
		for k := range m {
			keySet[k] = struct{}{}
		}
	}
	type keyed struct {
		k   K
		str string
	}
	keys := make([]keyed, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, keyed{k, fmt.Sprint(k)})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].str < keys[j].str })

	out := make([]V, 0, len(keys))
	conflicts := []Conflict{}
	applied := 0
	for _, key := range keys {
		bVal, inBase := base[key.k]
		oVal, inOurs := ours[key.k]
		tVal, inTheirs := theirs[key.k]

		oursChanged := inOurs != inBase || (inOurs && !equal(bVal, oVal))
		theirsChanged := inTheirs != inBase || (inTheirs && !equal(bVal, tVal))
		same := inOurs == inTheirs && (!inOurs || equal(oVal, tVal))

		switch {
		case !theirsChanged || same:
			if inOurs {
				out = append(out, oVal)
			}
		case !oursChanged:
			if inTheirs {
				out = append(out, tVal)
			}
			applied++
		default:
			c := Conflict{
				Kind:   spec.Kind,
				ID:     key.str,
				Reason: fmt.Sprintf("both branches modified %s %s", spec.Kind, key.str),
				Ours:   "deleted",
				Theirs: "deleted",
			}
			if inOurs {
				c.Ours = describe(oVal)
				out = append(out, oVal)
			}
			if inTheirs {
				c.Theirs = describe(tVal)
			}
			if inOurs != inTheirs {
				c.Reason = fmt.Sprintf("modify/delete conflict on %s %s", spec.Kind, key.str)
			} else if spec.Reason != nil {
				if kind, reason := spec.Reason(oVal, tVal); reason != "" {
					c.Reason = reason
					if kind != "" {
						c.Kind = kind
					}
				}
			}
			conflicts = append(conflicts, c)
		}
	}
	return out, conflicts, applied
}

// MergeValue 3-way merges a single value (e.g. an outline or stackup).
// hasBase is false when there is no common ancestor, in which case ours wins
// unless the sides differ, which is a conflict.
func MergeValue[V any](base V, hasBase bool, ours, theirs V, id string, spec KeyMerge[V]) (V, *Conflict, bool) {
	var baseMap map[string]V
	if hasBase {
		baseMap = map[string]V{id: base}
	}
	vals, conflicts, applied := MergeByKey(baseMap, map[string]V{id: ours}, map[string]V{id: theirs}, spec)
	merged := ours
	if len(vals) == 1 {
		merged = vals[0]
	}
	if len(conflicts) > 0 {
		return merged, &conflicts[0], false
	}
	return merged, nil, applied > 0
}

func sortConflicts(c []Conflict) []Conflict {
	out := append([]Conflict{}, c...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func equalJSON(a, b any) bool {
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ab, bb)
}

func cloneCommit(c *Commit) *Commit {
	if c == nil {
		return nil
	}
	cp := *c
	cp.ParentIDs = append([]string{}, c.ParentIDs...)
	cp.Tags = append([]string{}, c.Tags...)
	cp.Meta = copyMap(c.Meta)
	cp.Snapshot = append(json.RawMessage(nil), c.Snapshot...)
	return &cp
}

func copyMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func normalizeAuthor(author string) string {
	author = strings.TrimSpace(author)
	if author == "" {
		return "engineer"
	}
	return author
}

func isValidRefName(name string) bool {
	if name == "" || len(name) > 128 || name == "HEAD" || strings.Contains(name, "..") {
		return false
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.HasPrefix(name, ".") {
		return false
	}
	for _, r := range name {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '/'
		if !ok {
			return false
		}
	}
	return true
}
