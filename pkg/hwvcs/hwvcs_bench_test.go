package hwvcs

import (
	"strconv"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
)

func BenchmarkRepoCommit(b *testing.B) {
	base := newDesign("bench-assembly",
		part{ID: "p1", X: 1.0, Note: "frame"},
		part{ID: "p2", X: 2.0, Note: "bracket"},
		part{ID: "p3", X: 3.0, Note: "actuator"},
	)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r, err := Init(base, "bench", "init", Options[design]{})
		if err != nil {
			b.Fatal(err)
		}
		for i := range 10 {
			d := base.with(part{ID: "p" + strconv.Itoa(i+4), X: float64(i + 4)})
			if _, err := r.Commit(d, "bench", "update "+strconv.Itoa(i)); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkRepoLog_100Commits(b *testing.B) {
	base := newDesign("bench-assembly", part{ID: "p1", X: 1.0})
	r, err := Init(base, "bench", "init", Options[design]{})
	if err != nil {
		b.Fatal(err)
	}
	for i := range 99 {
		d := base.with(part{ID: "p" + strconv.Itoa(i+2), X: float64(i + 2)})
		if _, err := r.Commit(d, "bench", "step "+strconv.Itoa(i)); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		commits := r.Log(0)
		if len(commits) != 100 {
			b.Fatalf("got %d commits, want 100", len(commits))
		}
	}
}

func BenchmarkDiffJSON(b *testing.B) {
	partsA := make([]part, 40)
	partsB := make([]part, 40)
	for i := range 40 {
		p := part{ID: "p" + strconv.Itoa(i), X: float64(i) * 1.25, Note: "component_" + strconv.Itoa(i)}
		partsA[i] = p
		partsB[i] = p
	}
	partsB[7].X += 0.5
	partsB[19].Note = "revised_bracket"
	partsB[33].X -= 2.0
	partsB = append(partsB, part{ID: "p40", X: 50.0, Note: "new_sensor"})

	rawA, err := fastjson.Marshal(newDesign("bench-assembly", partsA...))
	if err != nil {
		b.Fatal(err)
	}
	rawB, err := fastjson.Marshal(newDesign("bench-assembly", partsB...))
	if err != nil {
		b.Fatal(err)
	}

	b.Run("SmallDiff_40Parts", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			d, err := DiffJSON(rawA, rawB)
			if err != nil {
				b.Fatal(err)
			}
			if len(d.Changes) == 0 {
				b.Fatal("expected changes")
			}
		}
	})
	b.Run("Identical_40Parts", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			d, err := DiffJSON(rawA, rawA)
			if err != nil {
				b.Fatal(err)
			}
			if len(d.Changes) != 0 {
				b.Fatalf("expected 0 changes, got %d", len(d.Changes))
			}
		}
	})
}
