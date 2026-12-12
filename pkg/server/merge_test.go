package server

import (
	"encoding/json"
	"testing"
)

func TestMerge3WayNonConflictingFieldsAndKeyedArrays(t *testing.T) {
	base := []byte(`{
		"meta": {"name": "Vehicle", "rev": 1},
		"components": [
			{"id": "wing", "span": 10.0, "chord": 1.5},
			{"id": "tail", "span": 3.0, "chord": 0.8}
		]
	}`)
	ours := []byte(`{
		"meta": {"name": "Vehicle", "rev": 1},
		"components": [
			{"id": "wing", "span": 12.5, "chord": 1.5},
			{"id": "tail", "span": 3.0, "chord": 0.8}
		]
	}`)
	theirs := []byte(`{
		"meta": {"name": "Vehicle-Mk2", "rev": 1},
		"components": [
			{"id": "wing", "span": 10.0, "chord": 1.8},
			{"id": "tail", "span": 3.0, "chord": 0.8},
			{"id": "fin", "span": 1.2, "chord": 0.6}
		]
	}`)

	res, err := Merge3Way(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge3Way: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("expected 0 conflicts, got %+v", res.Conflicts)
	}

	var doc map[string]any
	if err := json.Unmarshal(res.Merged, &doc); err != nil {
		t.Fatalf("unmarshal merged: %v", err)
	}
	meta := doc["meta"].(map[string]any)
	if meta["name"] != "Vehicle-Mk2" {
		t.Fatalf("meta.name = %v, want Vehicle-Mk2", meta["name"])
	}
	comps := doc["components"].([]any)
	if len(comps) != 3 {
		t.Fatalf("expected 3 components, got %d", len(comps))
	}
	wing := comps[0].(map[string]any)
	if wing["span"] != 12.5 || wing["chord"] != 1.8 {
		t.Fatalf("wing = %+v, want span=12.5 chord=1.8", wing)
	}
}

func TestMerge3WayConflictsAndResolve(t *testing.T) {
	base := []byte(`{"a": 1, "b": "base", "revision": "r0", "custom_ts": 100}`)
	ours := []byte(`{"a": 2, "b": "ours", "revision": "r1", "custom_ts": 200}`)
	theirs := []byte(`{"a": 3, "b": "theirs", "revision": "r2", "custom_ts": 300}`)

	res, err := Merge3WayWithOptions(base, ours, theirs, MergeOptions{
		DerivedMetadataPaths: []string{"custom_ts"},
	})
	if err != nil {
		t.Fatalf("Merge3WayWithOptions: %v", err)
	}
	// revision and custom_ts are derived metadata so only a and b conflict.
	if len(res.Conflicts) != 2 {
		t.Fatalf("expected 2 conflicts, got %+v", res.Conflicts)
	}
	if res.Conflicts[0].Path != "a" || res.Conflicts[1].Path != "b" {
		t.Fatalf("unexpected conflict paths: %+v", res.Conflicts)
	}

	overrides, unresolved := ResolveConflicts(res.Conflicts, "theirs", map[string]json.RawMessage{
		"a": json.RawMessage(`99`),
	})
	if len(unresolved) != 0 {
		t.Fatalf("expected 0 unresolved conflicts, got %+v", unresolved)
	}
	finalDoc, err := ApplyResolutions(res.Merged, overrides)
	if err != nil {
		t.Fatalf("ApplyResolutions: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(finalDoc, &got); err != nil {
		t.Fatal(err)
	}
	if got["a"] != float64(99) || got["b"] != "theirs" {
		t.Fatalf("resolved doc = %+v, want a=99 b=theirs", got)
	}
}

func TestMerge3WayIndexedArraysAndMultiDeleteResolutions(t *testing.T) {
	base := []byte(`{"nums": [10, 20, 30]}`)
	ours := []byte(`{"nums": [11, 20, 30]}`)
	theirs := []byte(`{"nums": [10, 20, 35]}`)

	res, err := Merge3Way(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge3Way: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("expected 0 conflicts, got %+v", res.Conflicts)
	}
	// Delete indices 0 and 1 simultaneously; descending delete order must not shift index 1.
	trimmed, err := ApplyResolutions(res.Merged, map[string]json.RawMessage{
		"nums[0]": nil,
		"nums[1]": nil,
	})
	if err != nil {
		t.Fatalf("ApplyResolutions multi-delete: %v", err)
	}
	var got struct {
		Nums []int `json:"nums"`
	}
	if err := json.Unmarshal(trimmed, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Nums) != 1 || got.Nums[0] != 35 {
		t.Fatalf("nums = %v, want [35]", got.Nums)
	}
}

func TestDiffSnapshotsAndEscapedIDs(t *testing.T) {
	from := []byte(`{"items":[{"id":"part[1]\\a","v":1},{"id":"drop","v":2}]}`)
	to := []byte(`{"items":[{"id":"part[1]\\a","v":9},{"id":"added","v":3}]}`)

	diffs, err := DiffSnapshots(from, to)
	if err != nil {
		t.Fatalf("DiffSnapshots: %v", err)
	}
	if len(diffs) != 3 {
		t.Fatalf("expected 3 diffs, got %+v", diffs)
	}

	// Verify escaped ID path round-trips through ApplyResolutions.
	patched, err := ApplyResolutions(from, map[string]json.RawMessage{
		`items[id=part[1\]\\a].v`: json.RawMessage(`42`),
	})
	if err != nil {
		t.Fatalf("ApplyResolutions escaped id: %v", err)
	}
	var doc struct {
		Items []struct {
			ID string `json:"id"`
			V  int    `json:"v"`
		} `json:"items"`
	}
	if err := json.Unmarshal(patched, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Items[0].V != 42 {
		t.Fatalf("expected patched v=42, got %d", doc.Items[0].V)
	}
}

func TestMerge3WayNumberEquivalence(t *testing.T) {
	base := []byte(`{"x": 1.0}`)
	ours := []byte(`{"x": 1}`)
	theirs := []byte(`{"x": 1.00}`)

	res, err := Merge3Way(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge3Way: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("numerically equal values must not conflict: %+v", res.Conflicts)
	}
}
