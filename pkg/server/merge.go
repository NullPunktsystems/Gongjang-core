package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// MergeConflict describes a single field-level conflict encountered during a 3-way merge.
type MergeConflict struct {
	Path        string          `json:"path"`
	BaseValue   json.RawMessage `json:"base_value,omitempty"`
	OursValue   json.RawMessage `json:"ours_value,omitempty"`
	TheirsValue json.RawMessage `json:"theirs_value,omitempty"`
}

// MergeResult holds the merged JSON document and any unresolved field-level conflicts.
type MergeResult struct {
	Merged    []byte          `json:"merged,omitempty"`
	Conflicts []MergeConflict `json:"conflicts"`
}

// DiffEntry describes a single structural JSON-path difference between two snapshots.
type DiffEntry struct {
	Path string          `json:"path"`
	Op   string          `json:"op"` // "add", "remove", "replace"
	From json.RawMessage `json:"from,omitempty"`
	To   json.RawMessage `json:"to,omitempty"`
}

// MergeOptions configures domain-specific behavior for Merge3WayWithOptions.
type MergeOptions struct {
	// DerivedMetadataPaths lists dot-separated JSON paths that are auto-derived
	// on save (e.g. revision IDs or timestamps) and should silently prefer "ours"
	// rather than producing merge conflicts.
	DerivedMetadataPaths []string
}

var defaultDerivedPaths = map[string]struct{}{
	"revision":            {},
	"parent_rev":          {},
	"saved_at":            {},
	"manifest.active_rev": {},
}

// Merge3Way performs a recursive 3-way structural JSON merge of base, ours, and theirs.
// Arrays of objects with unique string "id" fields are merged by element ID;
// unnamed arrays fall back to index-based element-wise 3-way merging.
func Merge3Way(base, ours, theirs []byte) (*MergeResult, error) {
	return Merge3WayWithOptions(base, ours, theirs, MergeOptions{})
}

// Merge3WayWithOptions performs a 3-way structural JSON merge with custom MergeOptions.
func Merge3WayWithOptions(base, ours, theirs []byte, opts MergeOptions) (*MergeResult, error) {
	baseVal, err := decodeCanonicalValue(base)
	if err != nil {
		return nil, fmt.Errorf("merge3way: decode base: %w", err)
	}
	oursVal, err := decodeCanonicalValue(ours)
	if err != nil {
		return nil, fmt.Errorf("merge3way: decode ours: %w", err)
	}
	theirsVal, err := decodeCanonicalValue(theirs)
	if err != nil {
		return nil, fmt.Errorf("merge3way: decode theirs: %w", err)
	}

	derived := buildDerivedPathSet(opts.DerivedMetadataPaths)
	conflicts := make([]MergeConflict, 0)
	mergedVal := mergeValue("", baseVal, oursVal, theirsVal, derived, &conflicts)

	sort.Slice(conflicts, func(i, j int) bool {
		return conflicts[i].Path < conflicts[j].Path
	})

	mergedJSON, err := json.Marshal(mergedVal)
	if err != nil {
		return nil, fmt.Errorf("merge3way: marshal merged: %w", err)
	}
	return &MergeResult{
		Merged:    mergedJSON,
		Conflicts: conflicts,
	}, nil
}

// DiffSnapshots computes a deterministic structural JSON-path diff from fromJSON to toJSON.
func DiffSnapshots(fromJSON, toJSON []byte) ([]DiffEntry, error) {
	fromVal, err := decodeCanonicalValue(fromJSON)
	if err != nil {
		return nil, fmt.Errorf("diff: decode from: %w", err)
	}
	toVal, err := decodeCanonicalValue(toJSON)
	if err != nil {
		return nil, fmt.Errorf("diff: decode to: %w", err)
	}

	diffs := make([]DiffEntry, 0)
	diffValue("", fromVal, toVal, &diffs)
	sort.Slice(diffs, func(i, j int) bool {
		return diffs[i].Path < diffs[j].Path
	})
	return diffs, nil
}

// ApplyResolutions applies explicit path -> JSON value overrides onto a JSON document.
// Empty/whitespace values delete the target path. Paths match the format emitted by
// Merge3Way and DiffSnapshots (e.g. "components[id=main].sections[1].value").
func ApplyResolutions(doc []byte, resolutions map[string]json.RawMessage) ([]byte, error) {
	if len(resolutions) == 0 {
		return bytes.Clone(doc), nil
	}
	root, err := decodeCanonicalValue(doc)
	if err != nil {
		return nil, fmt.Errorf("apply resolutions: decode doc: %w", err)
	}

	type resOp struct {
		path     string
		segs     []pathSegment
		val      any
		isDelete bool
	}
	ops := make([]resOp, 0, len(resolutions))
	for p, rawVal := range resolutions {
		segs, err := parseJSONPath(p)
		if err != nil {
			return nil, fmt.Errorf("apply resolution %q: %w", p, err)
		}
		var val any
		isDelete := len(bytes.TrimSpace(rawVal)) == 0
		if !isDelete {
			val, err = decodeCanonicalValue(rawVal)
			if err != nil {
				return nil, fmt.Errorf("apply resolution %q: invalid json value: %w", p, err)
			}
		}
		ops = append(ops, resOp{path: p, segs: segs, val: val, isDelete: isDelete})
	}

	// Apply non-delete mutations first (sorted deterministically), then apply deletions
	// in descending depth and descending array-index order so multi-index deletes
	// (e.g. arr[0] + arr[1]) never shift indices before higher elements are removed.
	sort.Slice(ops, func(i, j int) bool {
		a, b := ops[i], ops[j]
		if a.isDelete != b.isDelete {
			return !a.isDelete
		}
		if !a.isDelete {
			return a.path < b.path
		}
		if len(a.segs) != len(b.segs) {
			return len(a.segs) > len(b.segs)
		}
		for k := range len(a.segs) {
			sa, sb := a.segs[k], b.segs[k]
			if sa.kind != sb.kind {
				return sa.kind > sb.kind
			}
			if sa.kind == segIndex {
				if sa.index != sb.index {
					return sa.index > sb.index
				}
			} else if sa.key != sb.key {
				return sa.key > sb.key
			}
		}
		return a.path > b.path
	})

	for _, op := range ops {
		root, err = setPathValue(root, op.segs, op.val, op.isDelete)
		if err != nil {
			return nil, fmt.Errorf("apply resolution %q: %w", op.path, err)
		}
	}

	out, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("apply resolutions: marshal: %w", err)
	}
	return out, nil
}

// ResolveConflicts applies explicit path resolutions and/or a fallback strategy
// ("ours" or "theirs") to a slice of MergeConflicts, returning the resolved path
// overrides and any remaining unresolved conflicts.
func ResolveConflicts(
	conflicts []MergeConflict,
	strategy string,
	resolutions map[string]json.RawMessage,
) (map[string]json.RawMessage, []MergeConflict) {
	overrides := make(map[string]json.RawMessage, len(conflicts))
	unresolved := make([]MergeConflict, 0)

	for _, c := range conflicts {
		if val, ok := resolutions[c.Path]; ok {
			overrides[c.Path] = val
			continue
		}
		switch strategy {
		case "ours":
			overrides[c.Path] = c.OursValue
		case "theirs":
			overrides[c.Path] = c.TheirsValue
		default:
			unresolved = append(unresolved, c)
		}
	}
	return overrides, unresolved
}

func buildDerivedPathSet(extra []string) map[string]struct{} {
	if len(extra) == 0 {
		return defaultDerivedPaths
	}
	set := make(map[string]struct{}, len(defaultDerivedPaths)+len(extra))
	for k := range defaultDerivedPaths {
		set[k] = struct{}{}
	}
	for _, p := range extra {
		if p != "" {
			set[p] = struct{}{}
		}
	}
	return set
}

func isDerivedMetadataPath(path string, derived map[string]struct{}) bool {
	_, ok := derived[path]
	return ok
}

func decodeCanonicalValue(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("trailing data after JSON value")
		}
		return nil, err
	}
	return v, nil
}

func mergeValue(path string, base, ours, theirs any, derived map[string]struct{}, conflicts *[]MergeConflict) any {
	if jsonEqual(ours, theirs) {
		return ours
	}
	if jsonEqual(base, ours) {
		return theirs
	}
	if jsonEqual(base, theirs) {
		return ours
	}
	if isDerivedMetadataPath(path, derived) {
		return ours
	}

	bMap, bIsMap := base.(map[string]any)
	oMap, oIsMap := ours.(map[string]any)
	tMap, tIsMap := theirs.(map[string]any)
	if oIsMap && tIsMap {
		if !bIsMap {
			bMap = map[string]any{}
		}
		return mergeObjects(path, bMap, oMap, tMap, derived, conflicts)
	}

	bArr, bIsArr := base.([]any)
	oArr, oIsArr := ours.([]any)
	tArr, tIsArr := theirs.([]any)
	if oIsArr && tIsArr {
		if !bIsArr {
			bArr = []any{}
		}
		return mergeArrays(path, bArr, oArr, tArr, derived, conflicts)
	}

	*conflicts = append(*conflicts, MergeConflict{
		Path:        path,
		BaseValue:   mustMarshalRaw(base),
		OursValue:   mustMarshalRaw(ours),
		TheirsValue: mustMarshalRaw(theirs),
	})
	return ours
}

func mergeObjects(prefix string, base, ours, theirs map[string]any, derived map[string]struct{}, conflicts *[]MergeConflict) map[string]any {
	keySet := make(map[string]struct{}, len(base)+len(ours)+len(theirs))
	for k := range base {
		keySet[k] = struct{}{}
	}
	for k := range ours {
		keySet[k] = struct{}{}
	}
	for k := range theirs {
		keySet[k] = struct{}{}
	}

	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	merged := make(map[string]any, len(keys))
	for _, k := range keys {
		childPath := joinFieldPath(prefix, k)
		bv, bOK := base[k]
		ov, oOK := ours[k]
		tv, tOK := theirs[k]

		switch {
		case oOK && tOK:
			if bOK {
				merged[k] = mergeValue(childPath, bv, ov, tv, derived, conflicts)
			} else if jsonEqual(ov, tv) {
				merged[k] = ov
			} else if isDerivedMetadataPath(childPath, derived) {
				merged[k] = ov
			} else {
				oSub, oIsMap := ov.(map[string]any)
				tSub, tIsMap := tv.(map[string]any)
				if oIsMap && tIsMap {
					merged[k] = mergeObjects(childPath, map[string]any{}, oSub, tSub, derived, conflicts)
				} else {
					*conflicts = append(*conflicts, MergeConflict{
						Path:        childPath,
						OursValue:   mustMarshalRaw(ov),
						TheirsValue: mustMarshalRaw(tv),
					})
					merged[k] = ov
				}
			}
		case oOK && !tOK:
			if !bOK {
				merged[k] = ov
			} else if jsonEqual(bv, ov) {
				// Unchanged in ours, deleted in theirs -> delete cleanly.
			} else if isDerivedMetadataPath(childPath, derived) {
				merged[k] = ov
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:      childPath,
					BaseValue: mustMarshalRaw(bv),
					OursValue: mustMarshalRaw(ov),
				})
				merged[k] = ov
			}
		case !oOK && tOK:
			if !bOK {
				merged[k] = tv
			} else if jsonEqual(bv, tv) {
				// Unchanged in theirs, deleted in ours -> delete cleanly.
			} else if isDerivedMetadataPath(childPath, derived) {
				merged[k] = tv
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:        childPath,
					BaseValue:   mustMarshalRaw(bv),
					TheirsValue: mustMarshalRaw(tv),
				})
			}
		}
	}
	return merged
}

func mergeArrays(prefix string, base, ours, theirs []any, derived map[string]struct{}, conflicts *[]MergeConflict) []any {
	bByID, bOrder, bKeyed := indexArrayByID(base)
	oByID, oOrder, oKeyed := indexArrayByID(ours)
	tByID, tOrder, tKeyed := indexArrayByID(theirs)

	hasAnyElem := len(base) > 0 || len(ours) > 0 || len(theirs) > 0
	if hasAnyElem && bKeyed && oKeyed && tKeyed {
		return mergeKeyedArrays(prefix, bByID, bOrder, oByID, oOrder, tByID, tOrder, derived, conflicts)
	}
	return mergeIndexedArrays(prefix, base, ours, theirs, derived, conflicts)
}

func mergeKeyedArrays(
	prefix string,
	bByID map[string]any, bOrder []string,
	oByID map[string]any, oOrder []string,
	tByID map[string]any, tOrder []string,
	derived map[string]struct{},
	conflicts *[]MergeConflict,
) []any {
	seen := make(map[string]struct{}, len(bOrder)+len(oOrder)+len(tOrder))
	orderedIDs := make([]string, 0, len(bOrder)+len(oOrder)+len(tOrder))
	for _, list := range [][]string{bOrder, oOrder, tOrder} {
		for _, id := range list {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				orderedIDs = append(orderedIDs, id)
			}
		}
	}

	merged := make([]any, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		elemPath := fmt.Sprintf("%s[id=%s]", prefix, escapePathID(id))
		bv, bOK := bByID[id]
		ov, oOK := oByID[id]
		tv, tOK := tByID[id]

		switch {
		case oOK && tOK:
			if bOK {
				merged = append(merged, mergeValue(elemPath, bv, ov, tv, derived, conflicts))
			} else if jsonEqual(ov, tv) {
				merged = append(merged, ov)
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:        elemPath,
					OursValue:   mustMarshalRaw(ov),
					TheirsValue: mustMarshalRaw(tv),
				})
				merged = append(merged, ov)
			}
		case oOK && !tOK:
			if !bOK {
				merged = append(merged, ov)
			} else if jsonEqual(bv, ov) {
				// Deleted cleanly in theirs.
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:      elemPath,
					BaseValue: mustMarshalRaw(bv),
					OursValue: mustMarshalRaw(ov),
				})
				merged = append(merged, ov)
			}
		case !oOK && tOK:
			if !bOK {
				merged = append(merged, tv)
			} else if jsonEqual(bv, tv) {
				// Deleted cleanly in ours.
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:        elemPath,
					BaseValue:   mustMarshalRaw(bv),
					TheirsValue: mustMarshalRaw(tv),
				})
			}
		}
	}
	return merged
}

func mergeIndexedArrays(prefix string, base, ours, theirs []any, derived map[string]struct{}, conflicts *[]MergeConflict) []any {
	maxLen := max(len(base), max(len(ours), len(theirs)))
	merged := make([]any, 0, maxLen)
	for i := range maxLen {
		elemPath := fmt.Sprintf("%s[%d]", prefix, i)
		bOK := i < len(base)
		oOK := i < len(ours)
		tOK := i < len(theirs)

		switch {
		case oOK && tOK:
			if bOK {
				merged = append(merged, mergeValue(elemPath, base[i], ours[i], theirs[i], derived, conflicts))
			} else if jsonEqual(ours[i], theirs[i]) {
				merged = append(merged, ours[i])
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:        elemPath,
					OursValue:   mustMarshalRaw(ours[i]),
					TheirsValue: mustMarshalRaw(theirs[i]),
				})
				merged = append(merged, ours[i])
			}
		case oOK && !tOK:
			if !bOK {
				merged = append(merged, ours[i])
			} else if jsonEqual(base[i], ours[i]) {
				// Truncated cleanly in theirs.
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:      elemPath,
					BaseValue: mustMarshalRaw(base[i]),
					OursValue: mustMarshalRaw(ours[i]),
				})
				merged = append(merged, ours[i])
			}
		case !oOK && tOK:
			if !bOK {
				merged = append(merged, theirs[i])
			} else if jsonEqual(base[i], theirs[i]) {
				// Truncated cleanly in ours.
			} else {
				*conflicts = append(*conflicts, MergeConflict{
					Path:        elemPath,
					BaseValue:   mustMarshalRaw(base[i]),
					TheirsValue: mustMarshalRaw(theirs[i]),
				})
			}
		}
	}
	return merged
}

func indexArrayByID(arr []any) (map[string]any, []string, bool) {
	byID := make(map[string]any, len(arr))
	order := make([]string, 0, len(arr))
	for _, elem := range arr {
		m, ok := elem.(map[string]any)
		if !ok {
			return nil, nil, false
		}
		rawID, exists := m["id"]
		if !exists {
			return nil, nil, false
		}
		id, ok := rawID.(string)
		if !ok || strings.TrimSpace(id) == "" {
			return nil, nil, false
		}
		if _, dup := byID[id]; dup {
			return nil, nil, false
		}
		byID[id] = elem
		order = append(order, id)
	}
	return byID, order, true
}

func diffValue(path string, fromVal, toVal any, diffs *[]DiffEntry) {
	if jsonEqual(fromVal, toVal) {
		return
	}

	fMap, fIsMap := fromVal.(map[string]any)
	tMap, tIsMap := toVal.(map[string]any)
	if fIsMap && tIsMap {
		keys := make(map[string]struct{}, len(fMap)+len(tMap))
		for k := range fMap {
			keys[k] = struct{}{}
		}
		for k := range tMap {
			keys[k] = struct{}{}
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			childPath := joinFieldPath(path, k)
			fv, fOK := fMap[k]
			tv, tOK := tMap[k]
			switch {
			case fOK && tOK:
				diffValue(childPath, fv, tv, diffs)
			case !fOK && tOK:
				*diffs = append(*diffs, DiffEntry{Path: childPath, Op: "add", To: mustMarshalRaw(tv)})
			case fOK && !tOK:
				*diffs = append(*diffs, DiffEntry{Path: childPath, Op: "remove", From: mustMarshalRaw(fv)})
			}
		}
		return
	}

	fArr, fIsArr := fromVal.([]any)
	tArr, tIsArr := toVal.([]any)
	if fIsArr && tIsArr {
		fByID, fOrder, fKeyed := indexArrayByID(fArr)
		tByID, tOrder, tKeyed := indexArrayByID(tArr)
		if (len(fArr) > 0 || len(tArr) > 0) && fKeyed && tKeyed {
			seen := make(map[string]struct{}, len(fOrder)+len(tOrder))
			for _, list := range [2][]string{fOrder, tOrder} {
				for _, id := range list {
					if _, ok := seen[id]; ok {
						continue
					}
					seen[id] = struct{}{}
					elemPath := fmt.Sprintf("%s[id=%s]", path, escapePathID(id))
					fv, fOK := fByID[id]
					tv, tOK := tByID[id]
					switch {
					case fOK && tOK:
						diffValue(elemPath, fv, tv, diffs)
					case !fOK && tOK:
						*diffs = append(*diffs, DiffEntry{Path: elemPath, Op: "add", To: mustMarshalRaw(tv)})
					case fOK && !tOK:
						*diffs = append(*diffs, DiffEntry{Path: elemPath, Op: "remove", From: mustMarshalRaw(fv)})
					}
				}
			}
			return
		}
		maxLen := max(len(fArr), len(tArr))
		for i := range maxLen {
			elemPath := fmt.Sprintf("%s[%d]", path, i)
			switch {
			case i < len(fArr) && i < len(tArr):
				diffValue(elemPath, fArr[i], tArr[i], diffs)
			case i >= len(fArr):
				*diffs = append(*diffs, DiffEntry{Path: elemPath, Op: "add", To: mustMarshalRaw(tArr[i])})
			default:
				*diffs = append(*diffs, DiffEntry{Path: elemPath, Op: "remove", From: mustMarshalRaw(fArr[i])})
			}
		}
		return
	}

	*diffs = append(*diffs, DiffEntry{
		Path: path,
		Op:   "replace",
		From: mustMarshalRaw(fromVal),
		To:   mustMarshalRaw(toVal),
	})
}

func jsonEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	switch av := a.(type) {
	case json.Number:
		bv, ok := b.(json.Number)
		if !ok {
			return false
		}
		if av.String() == bv.String() {
			return true
		}
		if ai, aErr := av.Int64(); aErr == nil {
			if bi, bErr := bv.Int64(); bErr == nil {
				return ai == bi
			}
		}
		if ar, aOK := new(big.Rat).SetString(av.String()); aOK {
			if br, bOK := new(big.Rat).SetString(bv.String()); bOK {
				return ar.Cmp(br) == 0
			}
		}
		af, aErr := av.Float64()
		bf, bErr := bv.Float64()
		return aErr == nil && bErr == nil && af == bf
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && av == bv
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			ov, exists := bv[k]
			if !exists || !jsonEqual(v, ov) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !jsonEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	default:
		return bytes.Equal(mustMarshalRaw(a), mustMarshalRaw(b))
	}
}

func escapeFieldKey(key string) string {
	if !strings.ContainsAny(key, `.\[`) {
		return key
	}
	var b strings.Builder
	b.Grow(len(key) + 4)
	for i := range len(key) {
		c := key[i]
		if c == '\\' || c == '.' || c == '[' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

func joinFieldPath(prefix, key string) string {
	esc := escapeFieldKey(key)
	if prefix == "" {
		return esc
	}
	return prefix + "." + esc
}

func mustMarshalRaw(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return json.RawMessage(raw)
}

type pathSegmentKind int

const (
	segField pathSegmentKind = iota
	segIndex
	segID
)

type pathSegment struct {
	kind  pathSegmentKind
	key   string
	index int
}

func escapePathID(id string) string {
	id = strings.ReplaceAll(id, `\`, `\\`)
	return strings.ReplaceAll(id, `]`, `\]`)
}

func parseJSONPath(path string) ([]pathSegment, error) {
	if path == "" {
		return []pathSegment{}, nil
	}
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("empty path")
	}
	segs := make([]pathSegment, 0, 4)
	i := 0
	for i < len(path) {
		switch path[i] {
		case '.':
			i++
			continue
		case '[':
			var innerBuf strings.Builder
			foundClose := false
			j := i + 1
			for j < len(path) {
				if path[j] == '\\' && j+1 < len(path) && (path[j+1] == ']' || path[j+1] == '\\') {
					innerBuf.WriteByte(path[j+1])
					j += 2
					continue
				}
				if path[j] == ']' {
					foundClose = true
					j++
					break
				}
				innerBuf.WriteByte(path[j])
				j++
			}
			if !foundClose {
				return nil, fmt.Errorf("unterminated '[' in path %q", path)
			}
			inner := innerBuf.String()
			if strings.HasPrefix(inner, "id=") {
				id := strings.TrimPrefix(inner, "id=")
				if id == "" {
					return nil, fmt.Errorf("empty id selector in path %q", path)
				}
				segs = append(segs, pathSegment{kind: segID, key: id})
			} else {
				idx, err := strconv.Atoi(inner)
				if err != nil || idx < 0 {
					return nil, fmt.Errorf("invalid array index %q in path %q", inner, path)
				}
				segs = append(segs, pathSegment{kind: segIndex, index: idx})
			}
			i = j
		default:
			var fieldBuf strings.Builder
			for i < len(path) && path[i] != '.' && path[i] != '[' {
				if path[i] == '\\' && i+1 < len(path) && (path[i+1] == '.' || path[i+1] == '[' || path[i+1] == '\\') {
					fieldBuf.WriteByte(path[i+1])
					i += 2
					continue
				}
				fieldBuf.WriteByte(path[i])
				i++
			}
			segs = append(segs, pathSegment{kind: segField, key: fieldBuf.String()})
		}
	}
	if len(segs) == 0 {
		return nil, fmt.Errorf("no segments parsed from %q", path)
	}
	return segs, nil
}

func setPathValue(node any, segs []pathSegment, val any, isDelete bool) (any, error) {
	if len(segs) == 0 {
		if isDelete {
			return nil, nil
		}
		return val, nil
	}
	seg := segs[0]
	rest := segs[1:]

	switch seg.kind {
	case segField:
		m, ok := node.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("expected object at field %q", seg.key)
		}
		if len(rest) == 0 {
			if isDelete {
				delete(m, seg.key)
			} else {
				m[seg.key] = val
			}
			return m, nil
		}
		next, ok := m[seg.key]
		if !ok {
			return nil, fmt.Errorf("field %q not found", seg.key)
		}
		updated, err := setPathValue(next, rest, val, isDelete)
		if err != nil {
			return nil, err
		}
		m[seg.key] = updated
		return m, nil

	case segIndex:
		arr, ok := node.([]any)
		if !ok {
			return nil, fmt.Errorf("expected array at index [%d]", seg.index)
		}
		if len(rest) == 0 {
			if isDelete {
				if seg.index < len(arr) {
					return append(arr[:seg.index:seg.index], arr[seg.index+1:]...), nil
				}
				return arr, nil
			}
			if seg.index == len(arr) {
				return append(arr, val), nil
			}
			if seg.index > len(arr) {
				return nil, fmt.Errorf("index [%d] out of range (len=%d)", seg.index, len(arr))
			}
			arr[seg.index] = val
			return arr, nil
		}
		if seg.index >= len(arr) {
			return nil, fmt.Errorf("index [%d] out of range (len=%d)", seg.index, len(arr))
		}
		updated, err := setPathValue(arr[seg.index], rest, val, isDelete)
		if err != nil {
			return nil, err
		}
		arr[seg.index] = updated
		return arr, nil

	case segID:
		arr, ok := node.([]any)
		if !ok {
			return nil, fmt.Errorf("expected array at [id=%s]", seg.key)
		}
		matchIdx := -1
		for idx, elem := range arr {
			if em, ok := elem.(map[string]any); ok {
				if id, ok := em["id"].(string); ok && id == seg.key {
					matchIdx = idx
					break
				}
			}
		}
		if len(rest) == 0 {
			if isDelete {
				if matchIdx >= 0 {
					return append(arr[:matchIdx:matchIdx], arr[matchIdx+1:]...), nil
				}
				return arr, nil
			}
			if matchIdx >= 0 {
				arr[matchIdx] = val
				return arr, nil
			}
			return append(arr, val), nil
		}
		if matchIdx < 0 {
			return nil, fmt.Errorf("element [id=%s] not found", seg.key)
		}
		updated, err := setPathValue(arr[matchIdx], rest, val, isDelete)
		if err != nil {
			return nil, err
		}
		arr[matchIdx] = updated
		return arr, nil

	default:
		return nil, errors.New("unknown path segment kind")
	}
}
