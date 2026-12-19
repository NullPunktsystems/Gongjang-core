package hwvcs

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"fmt"
	"reflect"
	"sort"
	"strconv"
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
	var a, b any
	if err := fastjson.Unmarshal(fromRaw, &a); err != nil {
		return nil, fmt.Errorf("hwvcs: unmarshal from snapshot: %w", err)
	}
	if err := fastjson.Unmarshal(toRaw, &b); err != nil {
		return nil, fmt.Errorf("hwvcs: unmarshal to snapshot: %w", err)
	}

	diff := &SnapshotDiff{Changes: []FieldChange{}}
	walkDiff("", a, b, &diff.Changes)
	sort.Slice(diff.Changes, func(i, j int) bool {
		return diff.Changes[i].Path < diff.Changes[j].Path
	})
	for _, ch := range diff.Changes {
		switch ch.Kind {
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

func walkDiff(prefix string, a, b any, out *[]FieldChange) {
	if reflect.DeepEqual(a, b) {
		return
	}

	am, aIsMap := a.(map[string]any)
	bm, bIsMap := b.(map[string]any)
	if aIsMap && bIsMap {
		keys := make(map[string]struct{}, len(am)+len(bm))
		for k := range am {
			keys[k] = struct{}{}
		}
		for k := range bm {
			keys[k] = struct{}{}
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			av, aOK := am[k]
			bv, bOK := bm[k]
			switch {
			case !aOK && bOK:
				*out = append(*out, FieldChange{Path: p, Kind: ChangeAdded, After: formatLeaf(bv)})
			case aOK && !bOK:
				*out = append(*out, FieldChange{Path: p, Kind: ChangeRemoved, Before: formatLeaf(av)})
			default:
				walkDiff(p, av, bv, out)
			}
		}
		return
	}

	as, aIsSlice := a.([]any)
	bs, bIsSlice := b.([]any)
	if aIsSlice && bIsSlice {
		n := max(len(as), len(bs))
		for i := 0; i < n; i++ {
			p := prefix + "[" + strconv.Itoa(i) + "]"
			switch {
			case i >= len(as):
				*out = append(*out, FieldChange{Path: p, Kind: ChangeAdded, After: formatLeaf(bs[i])})
			case i >= len(bs):
				*out = append(*out, FieldChange{Path: p, Kind: ChangeRemoved, Before: formatLeaf(as[i])})
			default:
				walkDiff(p, as[i], bs[i], out)
			}
		}
		return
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
	raw, err := fastjson.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}
