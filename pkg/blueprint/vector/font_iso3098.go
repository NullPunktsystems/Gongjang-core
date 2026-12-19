package vector

import (
	"math"
	"strconv"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// strokeGlyph defines a single ISO-3098-B uppercase/numeric/symbol technical
// stroke glyph in normalized [0..0.6] x [0..1.0] coordinates so PDF/A-1b files
// are 100% self-contained archival vector paths with zero external font files.
type strokeGlyph [][][2]float64

var iso3098Glyphs = map[rune]strokeGlyph{
	'0': {{{0.1, 0.0}, {0.5, 0.0}, {0.6, 0.15}, {0.6, 0.85}, {0.5, 1.0}, {0.1, 1.0}, {0.0, 0.85}, {0.0, 0.15}, {0.1, 0.0}}, {{0.05, 0.15}, {0.55, 0.85}}},
	'1': {{{0.15, 0.75}, {0.35, 1.0}, {0.35, 0.0}}, {{0.15, 0.0}, {0.55, 0.0}}},
	'2': {{{0.0, 0.8}, {0.15, 1.0}, {0.45, 1.0}, {0.6, 0.8}, {0.6, 0.6}, {0.0, 0.0}, {0.6, 0.0}}},
	'3': {{{0.0, 0.85}, {0.15, 1.0}, {0.45, 1.0}, {0.6, 0.85}, {0.6, 0.65}, {0.4, 0.5}, {0.2, 0.5}}, {{0.4, 0.5}, {0.6, 0.35}, {0.6, 0.15}, {0.45, 0.0}, {0.15, 0.0}, {0.0, 0.15}}},
	'4': {{{0.45, 0.0}, {0.45, 1.0}, {0.0, 0.35}, {0.6, 0.35}}},
	'5': {{{0.55, 1.0}, {0.05, 1.0}, {0.05, 0.55}, {0.45, 0.55}, {0.6, 0.4}, {0.6, 0.15}, {0.45, 0.0}, {0.1, 0.0}, {0.0, 0.15}}},
	'6': {{{0.55, 0.9}, {0.4, 1.0}, {0.15, 1.0}, {0.0, 0.75}, {0.0, 0.15}, {0.15, 0.0}, {0.45, 0.0}, {0.6, 0.15}, {0.6, 0.4}, {0.45, 0.55}, {0.0, 0.55}}},
	'7': {{{0.0, 1.0}, {0.6, 1.0}, {0.2, 0.0}}},
	'8': {{{0.15, 0.5}, {0.0, 0.65}, {0.0, 0.85}, {0.15, 1.0}, {0.45, 1.0}, {0.6, 0.85}, {0.6, 0.65}, {0.45, 0.5}, {0.15, 0.5}, {0.0, 0.35}, {0.0, 0.15}, {0.15, 0.0}, {0.45, 0.0}, {0.6, 0.15}, {0.6, 0.35}, {0.45, 0.5}}},
	'9': {{{0.6, 0.45}, {0.15, 0.45}, {0.0, 0.6}, {0.0, 0.85}, {0.15, 1.0}, {0.45, 1.0}, {0.6, 0.85}, {0.6, 0.2}, {0.45, 0.0}, {0.15, 0.0}, {0.05, 0.1}}},
	'A': {{{0.0, 0.0}, {0.3, 1.0}, {0.6, 0.0}}, {{0.1, 0.35}, {0.5, 0.35}}},
	'B': {{{0.0, 0.0}, {0.0, 1.0}, {0.45, 1.0}, {0.58, 0.85}, {0.58, 0.65}, {0.45, 0.52}, {0.0, 0.52}}, {{0.45, 0.52}, {0.6, 0.38}, {0.6, 0.15}, {0.45, 0.0}, {0.0, 0.0}}},
	'C': {{{0.6, 0.85}, {0.45, 1.0}, {0.15, 1.0}, {0.0, 0.85}, {0.0, 0.15}, {0.15, 0.0}, {0.45, 0.0}, {0.6, 0.15}}},
	'D': {{{0.0, 0.0}, {0.0, 1.0}, {0.4, 1.0}, {0.6, 0.8}, {0.6, 0.2}, {0.4, 0.0}, {0.0, 0.0}}},
	'E': {{{0.55, 1.0}, {0.0, 1.0}, {0.0, 0.0}, {0.55, 0.0}}, {{0.0, 0.52}, {0.45, 0.52}}},
	'F': {{{0.55, 1.0}, {0.0, 1.0}, {0.0, 0.0}}, {{0.0, 0.52}, {0.45, 0.52}}},
	'G': {{{0.6, 0.85}, {0.45, 1.0}, {0.15, 1.0}, {0.0, 0.85}, {0.0, 0.15}, {0.15, 0.0}, {0.45, 0.0}, {0.6, 0.15}, {0.6, 0.45}, {0.35, 0.45}}},
	'H': {{{0.0, 0.0}, {0.0, 1.0}}, {{0.6, 0.0}, {0.6, 1.0}}, {{0.0, 0.5}, {0.6, 0.5}}},
	'I': {{{0.15, 1.0}, {0.45, 1.0}}, {{0.3, 1.0}, {0.3, 0.0}}, {{0.15, 0.0}, {0.45, 0.0}}},
	'J': {{{0.55, 1.0}, {0.55, 0.2}, {0.4, 0.0}, {0.15, 0.0}, {0.0, 0.2}}},
	'K': {{{0.0, 0.0}, {0.0, 1.0}}, {{0.6, 1.0}, {0.0, 0.45}}, {{0.2, 0.62}, {0.6, 0.0}}},
	'L': {{{0.0, 1.0}, {0.0, 0.0}, {0.55, 0.0}}},
	'M': {{{0.0, 0.0}, {0.0, 1.0}, {0.3, 0.45}, {0.6, 1.0}, {0.6, 0.0}}},
	'N': {{{0.0, 0.0}, {0.0, 1.0}, {0.6, 0.0}, {0.6, 1.0}}},
	'O': {{{0.15, 0.0}, {0.45, 0.0}, {0.6, 0.15}, {0.6, 0.85}, {0.45, 1.0}, {0.15, 1.0}, {0.0, 0.85}, {0.0, 0.15}, {0.15, 0.0}}},
	'P': {{{0.0, 0.0}, {0.0, 1.0}, {0.45, 1.0}, {0.6, 0.85}, {0.6, 0.65}, {0.45, 0.5}, {0.0, 0.5}}},
	'Q': {{{0.15, 0.0}, {0.45, 0.0}, {0.6, 0.15}, {0.6, 0.85}, {0.45, 1.0}, {0.15, 1.0}, {0.0, 0.85}, {0.0, 0.15}, {0.15, 0.0}}, {{0.35, 0.25}, {0.62, -0.05}}},
	'R': {{{0.0, 0.0}, {0.0, 1.0}, {0.45, 1.0}, {0.6, 0.85}, {0.6, 0.65}, {0.45, 0.5}, {0.0, 0.5}}, {{0.35, 0.5}, {0.6, 0.0}}},
	'S': {{{0.6, 0.85}, {0.45, 1.0}, {0.15, 1.0}, {0.0, 0.85}, {0.0, 0.65}, {0.15, 0.52}, {0.45, 0.48}, {0.6, 0.35}, {0.6, 0.15}, {0.45, 0.0}, {0.15, 0.0}, {0.0, 0.15}}},
	'T': {{{0.0, 1.0}, {0.6, 1.0}}, {{0.3, 1.0}, {0.3, 0.0}}},
	'U': {{{0.0, 1.0}, {0.0, 0.15}, {0.15, 0.0}, {0.45, 0.0}, {0.6, 0.15}, {0.6, 1.0}}},
	'V': {{{0.0, 1.0}, {0.3, 0.0}, {0.6, 1.0}}},
	'W': {{{0.0, 1.0}, {0.15, 0.0}, {0.3, 0.55}, {0.45, 0.0}, {0.6, 1.0}}},
	'X': {{{0.0, 1.0}, {0.6, 0.0}}, {{0.6, 1.0}, {0.0, 0.0}}},
	'Y': {{{0.0, 1.0}, {0.3, 0.5}, {0.6, 1.0}}, {{0.3, 0.5}, {0.3, 0.0}}},
	'Z': {{{0.0, 1.0}, {0.6, 1.0}, {0.0, 0.0}, {0.6, 0.0}}},
	'.': {{{0.25, 0.0}, {0.35, 0.0}, {0.35, 0.1}, {0.25, 0.1}, {0.25, 0.0}}},
	',': {{{0.3, 0.1}, {0.2, -0.1}}},
	':': {{{0.25, 0.65}, {0.35, 0.65}}, {{0.25, 0.15}, {0.35, 0.15}}},
	'-': {{{0.08, 0.5}, {0.52, 0.5}}},
	'+': {{{0.08, 0.5}, {0.52, 0.5}}, {{0.3, 0.25}, {0.3, 0.75}}},
	'/': {{{0.05, 0.0}, {0.55, 1.0}}},
	'_': {{{0.0, 0.0}, {0.6, 0.0}}},
	'|': {{{0.3, 0.0}, {0.3, 1.0}}},
	'(': {{{0.45, 1.0}, {0.2, 0.75}, {0.2, 0.25}, {0.45, 0.0}}},
	')': {{{0.15, 1.0}, {0.4, 0.75}, {0.4, 0.25}, {0.15, 0.0}}},
	'[': {{{0.45, 1.0}, {0.2, 1.0}, {0.2, 0.0}, {0.45, 0.0}}},
	']': {{{0.15, 1.0}, {0.4, 1.0}, {0.4, 0.0}, {0.15, 0.0}}},
	'=': {{{0.08, 0.62}, {0.52, 0.62}}, {{0.08, 0.38}, {0.52, 0.38}}},
	'%': {{{0.05, 0.0}, {0.55, 1.0}}, {{0.1, 0.8}, {0.2, 0.8}}, {{0.4, 0.2}, {0.5, 0.2}}},
}

var iso3098ASCII [128]strokeGlyph

func init() {
	for r, g := range iso3098Glyphs {
		if r >= 0 && r < 128 {
			iso3098ASCII[r] = g
		}
	}
}

func lookupISO3098Glyph(r rune) (strokeGlyph, bool) {
	if r >= 'a' && r <= 'z' {
		r -= 'a' - 'A'
	}
	if r >= 0 && r < 128 {
		g := iso3098ASCII[r]
		return g, g != nil
	}
	g, ok := iso3098Glyphs[r]
	return g, ok
}

// StrokeText converts a Text annotation into 2D polylines in sheet millimeters.
func StrokeText(t Text) [][]math3d.Vec2 {
	s := strings.ToUpper(t.Content)
	advance := t.HeightMM * 0.72
	totalW := float64(len(s)) * advance
	ox := 0.0
	switch t.Align {
	case AlignCenter:
		ox = -totalW * 0.5
	case AlignRight:
		ox = -totalW
	}
	sinA, cosA := math.Sincos(t.AngleRad)
	var out [][]math3d.Vec2
	for i, r := range s {
		glyph, ok := lookupISO3098Glyph(r)
		if !ok {
			continue
		}
		gx := ox + float64(i)*advance
		for _, poly := range glyph {
			pts := make([]math3d.Vec2, len(poly))
			for j, p := range poly {
				lx := gx + p[0]*t.HeightMM
				ly := p[1] * t.HeightMM
				pts[j] = math3d.Vec2{
					X: t.Pos.X + lx*cosA - ly*sinA,
					Y: t.Pos.Y + lx*sinA + ly*cosA,
				}
			}
			out = append(out, pts)
		}
	}
	return out
}

// appendPDFStrokedText streams ISO-3098 vector strokes directly into a PDF/A
// content stream buffer with zero intermediate slice/string allocations.
func appendPDFStrokedText(dst []byte, t Text, restoreWidthMM float64) []byte {
	s := t.Content
	if len(s) == 0 {
		return dst
	}
	// Fast check: verify at least one glyph produces strokes before changing line width.
	hasGlyph := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 128 {
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			if iso3098ASCII[c] != nil {
				hasGlyph = true
				break
			}
		} else {
			for _, r := range strings.ToUpper(s) {
				if _, ok := lookupISO3098Glyph(r); ok {
					hasGlyph = true
					break
				}
			}
			break
		}
	}
	if !hasGlyph {
		return dst
	}

	// Preserve exact StrokeText byte-index advance semantics (matching strings.ToUpper).
	upper := s
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			upper = strings.ToUpper(s)
			break
		}
	}
	advance := t.HeightMM * 0.72
	totalW := float64(len(upper)) * advance
	ox := 0.0
	switch t.Align {
	case AlignCenter:
		ox = -totalW * 0.5
	case AlignRight:
		ox = -totalW
	}
	sinA, cosA := math.Sincos(t.AngleRad)

	strokeW := math.Max(0.16, t.HeightMM*0.09) * mmToPt
	dst = strconv.AppendFloat(dst, strokeW, 'f', 4, 64)
	dst = append(dst, " w [] 0 d\n"...)

	for i, r := range upper {
		glyph, ok := lookupISO3098Glyph(r)
		if !ok {
			continue
		}
		gx := ox + float64(i)*advance
		for _, poly := range glyph {
			if len(poly) < 2 {
				continue
			}
			for j, p := range poly {
				lx := gx + p[0]*t.HeightMM
				ly := p[1] * t.HeightMM
				x := (t.Pos.X + lx*cosA - ly*sinA) * mmToPt
				y := (t.Pos.Y + lx*sinA + ly*cosA) * mmToPt
				dst = strconv.AppendFloat(dst, x, 'f', 3, 64)
				dst = append(dst, ' ')
				dst = strconv.AppendFloat(dst, y, 'f', 3, 64)
				if j == 0 {
					dst = append(dst, " m\n"...)
				} else {
					dst = append(dst, " l\n"...)
				}
			}
			dst = append(dst, "S\n"...)
		}
	}
	dst = strconv.AppendFloat(dst, restoreWidthMM*mmToPt, 'f', 4, 64)
	dst = append(dst, " w\n"...)
	return dst
}
