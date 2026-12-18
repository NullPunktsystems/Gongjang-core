package gpuvk

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func readProcessRSSMB() float64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.ParseFloat(fields[1], 64); err == nil {
					return kb / 1024.0
				}
			}
			break
		}
	}
	return 0
}

func percentileNS(sorted []int64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return float64(sorted[idx]) / 1e6
}

func reportFrameMetrics(b *testing.B, durs []int64) {
	b.StopTimer()
	if len(durs) > 0 {
		slices.Sort(durs)
		p50 := percentileNS(durs, 0.50)
		p95 := percentileNS(durs, 0.95)
		p99 := percentileNS(durs, 0.99)
		b.ReportMetric(p50, "p50_ms")
		b.ReportMetric(p95, "p95_ms")
		b.ReportMetric(p99, "p99_ms")
		var sum int64
		for _, d := range durs {
			sum += d
		}
		if sum > 0 {
			meanMS := (float64(sum) / float64(len(durs))) / 1e6
			if meanMS > 0 {
				b.ReportMetric(1000.0/meanMS, "fps")
			}
		}
	}
	if rss := readProcessRSSMB(); rss > 0 {
		b.ReportMetric(rss, "rss_mb")
	}
}
