package components

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestFeatureTreePopupsAndHeadlessLayout(t *testing.T) {
	var st FeatureTreeState
	renamedTo := ""
	cb := FeatureTreeCallbacks{
		OnRename: func(key, next string) bool {
			renamedTo = key + "=" + next
			return true
		},
	}

	if !st.StartRename("p1", "Frame", cb) || !st.IsRenaming() {
		t.Fatal("StartRename failed")
	}
	st.renameEd.SetText("Main Frame")
	if !st.CommitRename(cb) || renamedTo != "p1=Main Frame" || st.IsRenaming() {
		t.Fatalf("CommitRename failed: renamedTo=%q", renamedTo)
	}

	st.OpenCommentInput("p1", cb)
	if !st.IsCommentInputOpen() {
		t.Fatal("expected comment input open")
	}
	if !st.DismissPopups(cb) || st.IsCommentInputOpen() {
		t.Fatal("DismissPopups should close comment input")
	}

	st.OpenContextMenu("p1", image.Pt(40, 60), cb)
	if !st.IsContextMenuOpen() {
		t.Fatal("expected context menu open")
	}

	rows := []FeatureTreeRow{
		{Key: "grp:asm", Label: "Assembly", IsGroup: true, Expanded: true},
		{Key: "p1", Label: "Main Frame", Depth: 1, Selected: true},
		{Key: "p2", Label: "Bracket", Depth: 1, Hidden: true},
	}
	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(280, 420)),
	}
	dims := FeatureTree(gtx, th, &st, rows, cb)
	if dims.Size.X == 0 || dims.Size.Y == 0 {
		t.Fatalf("unexpected FeatureTree dims: %v", dims.Size)
	}
}

func BenchmarkFeatureTree_32Rows(b *testing.B) {
	var st FeatureTreeState
	rows := make([]FeatureTreeRow, 32)
	for i := range rows {
		rows[i] = FeatureTreeRow{
			Key:      "row_" + string(rune('a'+i%26)),
			Label:    "Component " + string(rune('A'+i%26)),
			Depth:    i % 2,
			Selected: i == 3,
		}
	}
	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(280, 420)),
	}
	FeatureTree(gtx, th, &st, rows, FeatureTreeCallbacks{})

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ops.Reset()
		FeatureTree(gtx, th, &st, rows, FeatureTreeCallbacks{})
	}
}
