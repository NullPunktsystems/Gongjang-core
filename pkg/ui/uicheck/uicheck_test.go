package uicheck_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/uicheck"
)

func TestCheckSource(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		src            string
		wantViolations int
	}{
		{
			name: "flags layout.Exact + Flex + direct material.Body2",
			src: `package sample

import (
	"image"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/widget/material"
)

func BadRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(320, 24))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(hgtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return material.Body2(th, "Pinned Top").Layout(gtx)
		}),
	)
}
`,
			wantViolations: 1,
		},
		{
			name: "flags Constraints.Min.Y assignment + Flex + material.Caption",
			src: `package sample

import (
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/widget/material"
)

func BadMinYRow(gtx layout.Context, th *material.Theme, h int) layout.Dimensions {
	gtx.Constraints.Min.Y = h
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return material.Caption(th, "Pinned").Layout(gtx)
		}),
	)
}
`,
			wantViolations: 1,
		},
		{
			name: "passes components.HRow + components.CenteredLabel",
			src: `package sample

import (
	"image"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget/material"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
)

func GoodHRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(320, 24))
	return components.HRow(hgtx, 24, unit.Dp(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th, "Centered")
			return components.CenteredLabel(gtx, 24, layout.W, lbl)
		}),
	)
}
`,
			wantViolations: 0,
		},
		{
			name: "passes layout.Exact + Flex when Constraints.Min.Y reset to 0",
			src: `package sample

import (
	"image"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/widget/material"
)

func GoodResetRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(320, 24))
	hgtx.Constraints.Min.Y = 0
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(hgtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return material.Body2(th, "Centered").Layout(gtx)
		}),
	)
}
`,
			wantViolations: 0,
		},
		{
			name: "passes layout.Exact + Flex when child uses CenteredLabel",
			src: `package sample

import (
	"image"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/widget/material"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
)

func GoodCenteredChild(gtx layout.Context, th *material.Theme) layout.Dimensions {
	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(320, 24))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(hgtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CenteredLabel(gtx, 24, layout.W, material.Body2(th, "OK"))
		}),
	)
}
`,
			wantViolations: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := uicheck.CheckSource("sample.go", tt.src)
			if err != nil {
				t.Fatalf("CheckSource error: %v", err)
			}
			if len(got) != tt.wantViolations {
				t.Fatalf("CheckSource violations = %d (%v), want %d", len(got), got, tt.wantViolations)
			}
		})
	}
}

func TestCheckDirWalksAndSkipsTests(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	badSrc := `package demo
import (
	"image"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/widget/material"
)
func Bad(gtx layout.Context, th *material.Theme) layout.Dimensions {
	gtx.Constraints = layout.Exact(image.Pt(200, 24))
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return material.Body1(th, "Bad").Layout(gtx)
		}),
	)
}
`
	if err := os.WriteFile(filepath.Join(dir, "bad.go"), []byte(badSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	// _test.go files must be skipped.
	if err := os.WriteFile(filepath.Join(dir, "bad_test.go"), []byte(badSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	got := uicheck.CheckDir(dir)
	if len(got) != 1 || got[0].File != "bad.go" {
		t.Fatalf("CheckDir = %+v, want single violation in bad.go", got)
	}
}
