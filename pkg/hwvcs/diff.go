package hwvcs

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
)

// ChangeKind classifies a structural snapshot field difference.
type ChangeKind string

const (
	ChangeAdded    ChangeKind = "added"
	ChangeRemoved  ChangeKind = "removed"
	ChangeModified ChangeKind = "modified"
)

// FieldChange describes one leaf-level difference between two JSON snapshots.
type FieldChange struct {
	Path   string     `json:"path"`
	Kind   ChangeKind `json:"kind"`
	Before string     `json:"before,omitempty"`
	After  string     `json:"after,omitempty"`
}

// SnapshotDiff summarizes all structural field differences between two snapshots.
type SnapshotDiff struct {
	FromRef  string        `json:"from_ref,omitempty"`
	ToRef    string        `json:"to_ref,omitempty"`
	Added    int           `json:"added"`
	Removed  int           `json:"removed"`
	Modified int           `json:"modified"`
	Changes  []FieldChange `json:"changes"`
}

// DiffJSON computes a deterministic structural diff between two JSON documents.
func DiffJSON(fromRaw, toRaw []byte) (*SnapshotDiff, error) {
	if bytes.Equal(fromRaw, toRaw) && json.Valid(fromRaw) {
		return &SnapshotDiff{Changes: []FieldChange{}}, nil
	}
	var a, b any
	if err := fastjson.Unmarshal(fromRaw, &a); err != nil {
		return nil, fmt.Errorf("hwvcs: unmarshal from snapshot: %w", err)
	}
	if err := fastjson.Unmarshal(toRaw, &b); err != nil {
		return nil, fmt.Errorf("hwvcs: unmarshal to snapshot: %w", err)
	}

	diff := &SnapshotDiff{Changes: []FieldChange{}}
	walkDiff("", a, b, &diff.Changes)
	slices.SortFunc(diff.Changes, func(x, y FieldChange) int {
		return cmp.Compare(x.Path, y.Path)
	})
	for i := range diff.Changes {
		switch diff.Changes[i].Kind {
		case ChangeAdded:
			diff.Added++
		case ChangeRemoved:
			diff.Removed++
		case ChangeModified:
			diff.Modified++
		}
	}
	return diff, nil
}

// DiffCommitSnapshots resolves fromRef and toRef in r and computes the
// structural SnapshotDiff between their stored JSON snapshots.
func DiffCommitSnapshots[T any](r *Repo[T], fromRef, toRef string) (*SnapshotDiff, error) {
	cFrom, err := r.CommitInfo(fromRef)
	if err != nil {
		return nil, fmt.Errorf("hwvcs: resolve from ref %q: %w", fromRef, err)
	}
	cTo, err := r.CommitInfo(toRef)
	if err != nil {
		return nil, fmt.Errorf("hwvcs: resolve to ref %q: %w", toRef, err)
	}
	d, err := DiffJSON(cFrom.Snapshot, cTo.Snapshot)
	if err != nil {
		return nil, err
	}
	d.FromRef = cFrom.ID
	d.ToRef = cTo.ID
	return d, nil
}

func equalScalar(a, b any) bool {
	if a == nil {
		return b == nil
	}
	switch av := a.(type) {
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	default:
		return false
	}
}

func walkDiff(prefix string, a, b any, out *[]FieldChange) {
	if equalScalar(a, b) {
		return
	}
	switch av := a.(type) {
	case map[string]any:
		if bm, ok := b.(map[string]any); ok {
			for k, subA := range av {
				subB, exists := bm[k]
				if !exists {
					p := k
					if prefix != "" {
						p = prefix + "." + k
					}
					*out = append(*out, FieldChange{Path: p, Kind: ChangeRemoved, Before: formatLeaf(subA)})
				} else if !equalScalar(subA, subB) {
					p := k
					if prefix != "" {
						p = prefix + "." + k
					}
					walkDiff(p, subA, subB, out)
				}
			}
			for k, subB := range bm {
				if _, exists := av[k]; !exists {
					p := k
					if prefix != "" {
						p = prefix + "." + k
					}
					*out = append(*out, FieldChange{Path: p, Kind: ChangeAdded, After: formatLeaf(subB)})
				}
			}
			return
		}
	case []any:
		if bs, ok := b.([]any); ok {
			n := max(len(av), len(bs))
			for i := 0; i < n; i++ {
				switch {
				case i >= len(av):
					p := prefix + "[" + strconv.Itoa(i) + "]"
					*out = append(*out, FieldChange{Path: p, Kind: ChangeAdded, After: formatLeaf(bs[i])})
				case i >= len(bs):
					p := prefix + "[" + strconv.Itoa(i) + "]"
					*out = append(*out, FieldChange{Path: p, Kind: ChangeRemoved, Before: formatLeaf(av[i])})
				default:
					if !equalScalar(av[i], bs[i]) {
						p := prefix + "[" + strconv.Itoa(i) + "]"
						walkDiff(p, av[i], bs[i], out)
					}
				}
			}
			return
		}
	case string, float64, bool, nil:
		// Already known unequal via equalScalar above.
	default:
		if reflect.DeepEqual(a, b) {
			return
		}
	}

	p := prefix
	if p == "" {
		p = "$"
	}
	*out = append(*out, FieldChange{
		Path:   p,
		Kind:   ChangeModified,
		Before: formatLeaf(a),
		After:  formatLeaf(b),
	})
}

func formatLeaf(v any) string {
	switch tv := v.(type) {
	case nil:
		return "null"
	case bool:
		if tv {
			return "true"
		}
		return "false"
	case string:
		simple := true
		for i := 0; i < len(tv); i++ {
			c := tv[i]
			if c < 0x20 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' || c >= 0x80 {
				simple = false
				break
			}
		}
		if simple {
			return `"` + tv + `"`
		}
	}
	raw, err := fastjson.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}
