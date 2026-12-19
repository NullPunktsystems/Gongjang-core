package hwvcs

import (
	"strconv"
	"testing"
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
