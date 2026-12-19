package hwvcs

import (
	"bytes"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"fmt"
	"math"
	"sort"
	"strings"
)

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
	if err := fastjson.Unmarshal(c.Snapshot, &out); err != nil {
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
	customEqual := spec.Equal
	describe := spec.Describe
	if describe == nil {
		describe = func(v V) string {
			raw, err := fastjson.Marshal(v)
			if err != nil {
				return fmt.Sprint(v)
			}
			return string(raw)
		}
	}

	keySet := make(map[K]struct{}, max(len(base), max(len(ours), len(theirs))))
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

		var bRaw, oRaw, tRaw []byte
		var bOK, oOK, tOK bool
		marshalBase := func() ([]byte, bool) {
			if !bOK {
				r, err := fastjson.Marshal(bVal)
				bRaw, bOK = r, err == nil
			}
			return bRaw, bOK
		}
		marshalOurs := func() ([]byte, bool) {
			if !oOK {
				r, err := fastjson.Marshal(oVal)
				oRaw, oOK = r, err == nil
			}
			return oRaw, oOK
		}
		marshalTheirs := func() ([]byte, bool) {
			if !tOK {
				r, err := fastjson.Marshal(tVal)
				tRaw, tOK = r, err == nil
			}
			return tRaw, tOK
		}
		eqVals := func(a, b V, mA, mB func() ([]byte, bool)) bool {
			if customEqual != nil {
				return customEqual(a, b)
			}
			ra, okA := mA()
			rb, okB := mB()
			return okA && okB && bytes.Equal(ra, rb)
		}

		theirsChanged := inTheirs != inBase || (inTheirs && !eqVals(bVal, tVal, marshalBase, marshalTheirs))
		if !theirsChanged {
			if inOurs {
				out = append(out, oVal)
			}
			continue
		}

		oursChanged := inOurs != inBase || (inOurs && !eqVals(bVal, oVal, marshalBase, marshalOurs))
		if !oursChanged {
			if inTheirs {
				out = append(out, tVal)
			}
			applied++
			continue
		}

		same := inOurs == inTheirs && (!inOurs || eqVals(oVal, tVal, marshalOurs, marshalTheirs))
		if same {
			if inOurs {
				out = append(out, oVal)
			}
			continue
		}

		c := Conflict{
			Kind:   spec.Kind,
			ID:     key.str,
			Reason: fmt.Sprintf("both branches modified %s %s", spec.Kind, key.str),
			Ours:   "deleted",
			Theirs: "deleted",
		}
		if inOurs {
			if customEqual == nil && oOK && spec.Describe == nil {
				c.Ours = string(oRaw)
			} else {
				c.Ours = describe(oVal)
			}
			out = append(out, oVal)
		}
		if inTheirs {
			if customEqual == nil && tOK && spec.Describe == nil {
				c.Theirs = string(tRaw)
			} else {
				c.Theirs = describe(tVal)
			}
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
	ab, errA := fastjson.Marshal(a)
	bb, errB := fastjson.Marshal(b)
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
