// Package report generates machine-readable JSON (gongjang.vv.report.v1) and
// publication-ready Markdown NASA-STD-7009B V&V Certification Dossiers.
package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/vv"
)

// RenderJSON serializes a SuiteReport into deterministic indented JSON.
func RenderJSON(rep vv.SuiteReport) ([]byte, error) {
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// RenderMarkdown renders a NASA-STD-7009B & AIAA G-077-1998 V&V Certification Dossier.
func RenderMarkdown(rep vv.SuiteReport) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# V&V Certification Dossier: %s\n\n", rep.SuiteName)
	fmt.Fprintf(&b, "- **Schema:** `%s`\n", rep.Schema)
	fmt.Fprintf(&b, "- **Generated (UTC):** `%s`\n", rep.GeneratedUTC)
	fmt.Fprintf(&b, "- **Overall Verdict:** **%s** (`%d` passed, `%d` warned, `%d` failed of `%d` cases)\n\n",
		rep.Verdict, rep.Passed, rep.Warned, rep.Failed, rep.TotalCases)

	b.WriteString("## Executive Scorecard\n\n")
	b.WriteString("| Case ID | Subsystem | Category | Target CAS | Checks | Duration (ms) | Verdict |\n")
	b.WriteString("| :--- | :--- | :--- | :---: | :---: | ---: | :---: |\n")
	for _, c := range rep.Cases {
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | Level %d | %d | %.2f | **%s** |\n",
			c.ID, c.Subsystem, c.Category, c.TargetCAS, len(c.Checks), c.DurationMs, c.Verdict)
	}
	b.WriteByte('\n')

	b.WriteString("## Detailed Verification & Validation Evidence\n\n")
	for _, c := range rep.Cases {
		fmt.Fprintf(&b, "### %s — %s (%s)\n\n", c.ID, c.Name, c.Verdict)
		if c.ReferenceDOI != "" {
			fmt.Fprintf(&b, "- **Primary Reference:** %s\n", c.ReferenceDOI)
		}
		if c.Diagnostics != nil {
			fmt.Fprintf(&b, "- **Diagnostics:** converged=`%v`, iterations=`%d`, residual=`%.3e`, provenance=`%s`\n",
				c.Diagnostics.Converged, c.Diagnostics.Iterations, c.Diagnostics.FinalResidual, c.Diagnostics.ProvenanceHash)
		}
		if c.Error != "" {
			fmt.Fprintf(&b, "- **Error:** `%s`\n", strings.ReplaceAll(c.Error, "\n", " "))
		}
		if len(c.Checks) > 0 {
			b.WriteString("\n| Metric | Unit | Expected | Actual | Abs Err | Rel Err | Allowed Tol | Verdict |\n")
			b.WriteString("| :--- | :--- | ---: | ---: | ---: | ---: | ---: | :---: |\n")
			for _, ch := range c.Checks {
				fmt.Fprintf(&b, "| %s | %s | %.6g | %.6g | %.3e | %.3e | %.3e | **%s** |\n",
					ch.Name, ch.Unit, ch.Expected, ch.Actual, ch.AbsErr, ch.RelErr, ch.AllowedTol, ch.Verdict)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
