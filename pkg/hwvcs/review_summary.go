package hwvcs

import "sort"

// ReviewSummary aggregates open review-thread and diagnostic signals from a
// CommentStore so downstream copilot, CI, or release gates can consume VCS
// health metrics in a domain-agnostic format.
type ReviewSummary struct {
	TotalComments   int            `json:"total_comments"`
	OpenComments    int            `json:"open_comments"`
	OpenBlockers    int            `json:"open_blockers"`
	OpenBugs        int            `json:"open_bugs"`
	OpenWarnings    int            `json:"open_warnings"`
	OpenInfo        int            `json:"open_info"`
	ResolvedCount   int            `json:"resolved_count"`
	ByTarget        map[string]int `json:"by_target,omitempty"`
	HotspotTargetID string         `json:"hotspot_target_id,omitempty"`
	ReleaseReady    bool           `json:"release_ready"`
}

// SummarizeReview computes a deterministic ReviewSummary from cs (nil-safe).
func SummarizeReview(cs *CommentStore) ReviewSummary {
	if cs == nil {
		return ReviewSummary{ReleaseReady: true}
	}
	all := cs.List()
	out := ReviewSummary{
		TotalComments: len(all),
		ByTarget:      make(map[string]int),
	}
	for _, c := range all {
		if c.Status == StatusResolved {
			out.ResolvedCount++
			continue
		}
		out.OpenComments++
		switch c.Severity {
		case SeverityBlocker:
			out.OpenBlockers++
		case SeverityBug:
			out.OpenBugs++
		case SeverityWarn:
			out.OpenWarnings++
		default:
			out.OpenInfo++
		}
		if c.Target.Ref != "" {
			out.ByTarget[c.Target.Ref]++
		}
	}
	if len(out.ByTarget) > 0 {
		keys := make([]string, 0, len(out.ByTarget))
		for k := range out.ByTarget {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		bestK := ""
		bestN := 0
		for _, k := range keys {
			if out.ByTarget[k] > bestN {
				bestN = out.ByTarget[k]
				bestK = k
			}
		}
		out.HotspotTargetID = bestK
	}
	out.ReleaseReady = out.OpenBlockers == 0 && out.OpenBugs == 0
	return out
}
