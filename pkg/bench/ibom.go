package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"sort"
	"strings"
)

// AssemblyStage orders hand-soldering and rework steps from lowest-profile SMD
// passives up to fine-pitch ICs and tall through-hole connectors.
type AssemblyStage string

const (
	StageSMDLowProfile AssemblyStage = "1_SMD_LOW_PROFILE"
	StageSMDIC         AssemblyStage = "2_SMD_IC"
	StageSMDPowerTall  AssemblyStage = "3_SMD_POWER_TALL"
	StageTHTConnector  AssemblyStage = "4_THT_CONNECTOR"
)

// IBOMPad is a domain-agnostic pad descriptor relative to an IBOMPart center.
type IBOMPad struct {
	Number   string  `json:"number"`
	Net      string  `json:"net,omitempty"`
	LocalXMM float64 `json:"local_x_mm"`
	LocalYMM float64 `json:"local_y_mm"`
	WidthMM  float64 `json:"width_mm"`
	HeightMM float64 `json:"height_mm"`
	DrillMM  float64 `json:"drill_mm,omitempty"`
}

// IBOMPart is a domain-agnostic component placed on an IBOMBoard.
type IBOMPart struct {
	RefDes      string    `json:"refdes"`
	MPN         string    `json:"mpn,omitempty"`
	Value       string    `json:"value,omitempty"`
	Footprint   string    `json:"footprint,omitempty"`
	Side        string    `json:"side,omitempty"` // "F.Cu" or "B.Cu"
	XMM         float64   `json:"x_mm"`
	YMM         float64   `json:"y_mm"`
	WidthMM     float64   `json:"width_mm"`
	HeightMM    float64   `json:"height_mm"`
	HeightZMM   float64   `json:"height_z_mm,omitempty"`
	RotationDeg float64   `json:"rotation_deg,omitempty"`
	Pads        []IBOMPad `json:"pads,omitempty"`
}

// IBOMMountingHole describes a mechanical mounting hole on an IBOMBoard.
type IBOMMountingHole struct {
	LocalXMM   float64 `json:"local_x_mm"`
	LocalYMM   float64 `json:"local_y_mm"`
	DrillDiaMM float64 `json:"drill_dia_mm"`
}

// IBOMBoard is the domain-agnostic board/panel input for interactive BOM export.
type IBOMBoard struct {
	ID            string             `json:"id"`
	Name          string             `json:"name,omitempty"`
	Revision      string             `json:"revision,omitempty"`
	LengthMM      float64            `json:"length_mm"`
	WidthMM       float64            `json:"width_mm"`
	MountingHoles []IBOMMountingHole `json:"mounting_holes,omitempty"`
	Parts         []IBOMPart         `json:"parts"`
}

// AssemblyGroup collects identical MPN/footprint components installed in the
// same soldering stage and board side.
type AssemblyGroup struct {
	Stage       AssemblyStage `json:"stage"`
	StageLabel  string        `json:"stage_label"`
	Side        string        `json:"side"`
	Footprint   string        `json:"footprint"`
	MPN         string        `json:"mpn"`
	Value       string        `json:"value"`
	HeightZMM   float64       `json:"height_z_mm"`
	Quantity    int           `json:"quantity"`
	RefDesList  []string      `json:"refdes_list"`
	SolderNotes string        `json:"solder_notes"`
}

// AssemblyChecklist is a structured, height-ordered soldering & rework guide.
type AssemblyChecklist struct {
	BoardID         string          `json:"board_id"`
	BoardName       string          `json:"board_name"`
	Revision        string          `json:"revision"`
	TotalComponents int             `json:"total_components"`
	TotalGroups     int             `json:"total_groups"`
	Groups          []AssemblyGroup `json:"groups"`
}

// BuildAssemblyChecklist groups board.Parts by assembly stage (SMD low-profile
// -> SMD ICs -> SMD power/tall -> THT/connectors), side, footprint, and MPN.
func BuildAssemblyChecklist(board *IBOMBoard) (*AssemblyChecklist, error) {
	if board == nil {
		return nil, errors.New("bench: nil ibom board")
	}

	type groupKey struct {
		stage     AssemblyStage
		side      string
		footprint string
		mpn       string
		value     string
	}

	buckets := make(map[groupKey]*AssemblyGroup)
	for _, c := range board.Parts {
		stage := classifyAssemblyStage(c)
		side := normalizeSide(c.Side)
		key := groupKey{
			stage:     stage,
			side:      side,
			footprint: strings.TrimSpace(c.Footprint),
			mpn:       strings.TrimSpace(c.MPN),
			value:     strings.TrimSpace(c.Value),
		}
		grp, ok := buckets[key]
		if !ok {
			grp = &AssemblyGroup{
				Stage:       stage,
				StageLabel:  stageDisplayName(stage),
				Side:        side,
				Footprint:   key.footprint,
				MPN:         key.mpn,
				Value:       key.value,
				HeightZMM:   c.HeightZMM,
				RefDesList:  []string{},
				SolderNotes: solderNotesForPart(stage, c),
			}
			buckets[key] = grp
		}
		grp.Quantity++
		grp.RefDesList = append(grp.RefDesList, c.RefDes)
		if c.HeightZMM > grp.HeightZMM {
			grp.HeightZMM = c.HeightZMM
		}
	}

	groups := make([]AssemblyGroup, 0, len(buckets))
	for _, grp := range buckets {
		sort.Strings(grp.RefDesList)
		groups = append(groups, *grp)
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Stage != groups[j].Stage {
			return groups[i].Stage < groups[j].Stage
		}
		if groups[i].Side != groups[j].Side {
			return groups[i].Side < groups[j].Side
		}
		if math.Abs(groups[i].HeightZMM-groups[j].HeightZMM) > 1e-6 {
			return groups[i].HeightZMM < groups[j].HeightZMM
		}
		if groups[i].Footprint != groups[j].Footprint {
			return groups[i].Footprint < groups[j].Footprint
		}
		if groups[i].MPN != groups[j].MPN {
			return groups[i].MPN < groups[j].MPN
		}
		if groups[i].Value != groups[j].Value {
			return groups[i].Value < groups[j].Value
		}
		return strings.Join(groups[i].RefDesList, ",") < strings.Join(groups[j].RefDesList, ",")
	})

	return &AssemblyChecklist{
		BoardID:         board.ID,
		BoardName:       board.Name,
		Revision:        board.Revision,
		TotalComponents: len(board.Parts),
		TotalGroups:     len(groups),
		Groups:          groups,
	}, nil
}

// ExportInteractiveBOMHTML generates a 100% self-contained, zero-CDN offline
// HTML5/SVG visual assembly and repair sheet styled with Precision Dark
// (#141619) and Signal Orange (#E86F3A). All dynamic strings are escaped with
// html.EscapeString to prevent XSS injection.
func ExportInteractiveBOMHTML(board *IBOMBoard) (string, error) {
	checklist, err := BuildAssemblyChecklist(board)
	if err != nil {
		return "", err
	}

	boardW := board.LengthMM
	boardH := board.WidthMM
	if boardW <= 0 {
		boardW = 100
	}
	if boardH <= 0 {
		boardH = 80
	}
	margin := 6.0
	vbX := -boardW/2.0 - margin
	vbY := -boardH/2.0 - margin
	vbW := boardW + 2*margin
	vbH := boardH + 2*margin

	var svg strings.Builder
	fmt.Fprintf(
		&svg,
		`<svg id="pcb-svg" viewBox="%.2f %.2f %.2f %.2f" xmlns="http://www.w3.org/2000/svg" role="img" aria-label="Assembly Map">`,
		vbX, vbY, vbW, vbH,
	)
	fmt.Fprintf(
		&svg,
		`<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="1.5" fill="#1C2026" stroke="#E86F3A" stroke-width="0.45"/>`,
		-boardW/2.0, -boardH/2.0, boardW, boardH,
	)

	for _, mh := range board.MountingHoles {
		r := mh.DrillDiaMM / 2.0
		if r <= 0 {
			r = 1.6
		}
		fmt.Fprintf(
			&svg,
			`<circle cx="%.2f" cy="%.2f" r="%.2f" fill="#141619" stroke="#6E7681" stroke-width="0.35"/>`,
			mh.LocalXMM, -mh.LocalYMM, r,
		)
	}

	for _, c := range board.Parts {
		escRef := html.EscapeString(c.RefDes)
		escSide := html.EscapeString(normalizeSide(c.Side))
		w := c.WidthMM
		h := c.HeightMM
		if w <= 0 {
			w = 2.0
		}
		if h <= 0 {
			h = 2.0
		}
		fmt.Fprintf(
			&svg,
			`<g class="comp" data-ref="%s" data-side="%s">`,
			escRef, escSide,
		)
		fmt.Fprintf(
			&svg,
			`<rect class="body" x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="0.3" fill="#232931" stroke="#4D5766" stroke-width="0.28"/>`,
			c.XMM-w/2.0, -c.YMM-h/2.0, w, h,
		)
		for _, pad := range c.Pads {
			wx, wy := padWorldPos(c.XMM, c.YMM, c.RotationDeg, pad.LocalXMM, pad.LocalYMM)
			pw := pad.WidthMM
			ph := pad.HeightMM
			if pw <= 0 {
				pw = 0.5
			}
			if ph <= 0 {
				ph = 0.5
			}
			fill := "#D4A72C"
			if pad.DrillMM > 0 {
				fill = "#C97A40"
			}
			fmt.Fprintf(
				&svg,
				`<rect class="pad" x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"/>`,
				wx-pw/2.0, -wy-ph/2.0, pw, ph, fill,
			)
		}
		fmt.Fprintf(
			&svg,
			`<text x="%.2f" y="%.2f" font-size="1.8" fill="#E6EDF3" text-anchor="middle" dominant-baseline="central">%s</text>`,
			c.XMM, -c.YMM, escRef,
		)
		svg.WriteString(`</g>`)
	}
	svg.WriteString(`</svg>`)

	var rows strings.Builder
	for idx, grp := range checklist.Groups {
		refsJoined := strings.Join(grp.RefDesList, ", ")
		escRefs := html.EscapeString(refsJoined)
		escRefsAttr := html.EscapeString(strings.Join(grp.RefDesList, "|"))
		escStage := html.EscapeString(grp.StageLabel)
		escSide := html.EscapeString(grp.Side)
		escFP := html.EscapeString(grp.Footprint)
		escMPN := html.EscapeString(grp.MPN)
		escVal := html.EscapeString(grp.Value)
		escNotes := html.EscapeString(grp.SolderNotes)

		fmt.Fprintf(
			&rows,
			`<tr class="bom-row" data-idx="%d" data-side="%s" data-refs="%s">
<td><input type="checkbox" class="done-chk" aria-label="Mark %s soldered"></td>
<td><span class="badge">%s</span></td>
<td>%s</td>
<td class="mono">%s</td>
<td class="mono">%s</td>
<td>%s</td>
<td>%s</td>
<td class="num">%.1f</td>
<td class="num">%d</td>
<td class="notes">%s</td>
</tr>`,
			idx, escSide, escRefsAttr, escRefs,
			escStage, escSide, escRefs, escMPN, escVal, escFP, grp.HeightZMM, grp.Quantity, escNotes,
		)
	}

	metaJSON, err := json.Marshal(struct {
		BoardID         string `json:"board_id"`
		Revision        string `json:"revision"`
		TotalComponents int    `json:"total_components"`
		TotalGroups     int    `json:"total_groups"`
	}{
		BoardID:         checklist.BoardID,
		Revision:        checklist.Revision,
		TotalComponents: checklist.TotalComponents,
		TotalGroups:     checklist.TotalGroups,
	})
	if err != nil {
		return "", fmt.Errorf("marshal ibom metadata: %w", err)
	}
	safeMetaJSON := strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`).Replace(string(metaJSON))

	escTitle := html.EscapeString(firstNonEmpty(checklist.BoardName, checklist.BoardID))
	escBoardID := html.EscapeString(checklist.BoardID)
	escRev := html.EscapeString(checklist.Revision)

	var doc strings.Builder
	doc.WriteString(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Nullpunkt iBOM — `)
	doc.WriteString(escTitle)
	doc.WriteString(`</title>
<style>
:root{--bg:#141619;--surface:#1C2026;--border:#2A3038;--text:#E6EDF3;--muted:#8B949E;--accent:#E86F3A;}
*{box-sizing:border-box;}
body{margin:0;background:var(--bg);color:var(--text);font-family:ui-sans-serif,system-ui,-apple-system,sans-serif;font-size:13px;}
header{display:flex;justify-content:space-between;align-items:center;padding:12px 16px;background:var(--surface);border-bottom:1px solid var(--border);}
.brand{font-weight:700;letter-spacing:.04em;color:var(--accent);}
.meta{color:var(--muted);font-family:ui-monospace,SFMono-Regular,monospace;font-size:12px;}
.controls{display:flex;gap:8px;align-items:center;padding:10px 16px;border-bottom:1px solid var(--border);background:#181B20;}
input[type=search],select{background:var(--surface);color:var(--text);border:1px solid var(--border);padding:6px 10px;border-radius:4px;}
.progress{margin-left:auto;color:var(--accent);font-weight:600;font-family:ui-monospace,monospace;}
main{display:grid;grid-template-columns:1.15fr 1fr;gap:12px;padding:12px 16px;height:calc(100vh - 96px);}
.panel{background:var(--surface);border:1px solid var(--border);border-radius:6px;overflow:auto;padding:10px;}
#pcb-svg{width:100%;height:100%;min-height:360px;background:var(--bg);border-radius:4px;}
.comp{cursor:pointer;transition:opacity .12s;}
.comp.hl .body{stroke:var(--accent);stroke-width:0.85;fill:#332219;}
.comp.dim{opacity:0.25;}
table{width:100%;border-collapse:collapse;}
th,td{padding:6px 8px;border-bottom:1px solid var(--border);text-align:left;vertical-align:top;}
th{position:sticky;top:0;background:var(--surface);color:var(--muted);font-size:11px;text-transform:uppercase;letter-spacing:.05em;}
tr.bom-row:hover,tr.bom-row.active{background:#262C35;}
tr.bom-row.done{opacity:0.55;text-decoration:line-through;}
.badge{display:inline-block;padding:2px 6px;border-radius:3px;background:#2A211C;color:var(--accent);font-size:11px;font-weight:600;}
.mono{font-family:ui-monospace,SFMono-Regular,monospace;}
.num{text-align:right;font-family:ui-monospace,monospace;}
.notes{color:var(--muted);font-size:12px;}
@media(max-width:960px){main{grid-template-columns:1fr;height:auto;}}
</style>
</head>
<body>
<header>
  <div><span class="brand">NULLPUNKT // INTERACTIVE BOM</span> &mdash; `)
	doc.WriteString(escTitle)
	doc.WriteString(`</div>
  <div class="meta">`)
	fmt.Fprintf(&doc, `%s | %s | %d parts | %d groups`, escBoardID, escRev, checklist.TotalComponents, checklist.TotalGroups)
	doc.WriteString(`</div>
</header>
<div class="controls">
  <input id="search" type="search" placeholder="Filter RefDes, MPN, Value...">
  <select id="sideFilter">
    <option value="ALL">All Sides</option>
    <option value="F.Cu">Top (F.Cu)</option>
    <option value="B.Cu">Bottom (B.Cu)</option>
  </select>
  <div id="progress" class="progress">0 / `)
	fmt.Fprintf(&doc, `%d groups soldered`, checklist.TotalGroups)
	doc.WriteString(`</div>
</div>
<main>
  <section class="panel">`)
	doc.WriteString(svg.String())
	doc.WriteString(`</section>
  <section class="panel">
    <table>
      <thead><tr><th></th><th>Stage</th><th>Side</th><th>RefDes</th><th>MPN</th><th>Value</th><th>Footprint</th><th class="num">Z(mm)</th><th class="num">Qty</th><th>Rework Notes</th></tr></thead>
      <tbody id="bom-body">`)
	doc.WriteString(rows.String())
	doc.WriteString(`</tbody>
    </table>
  </section>
</main>
<script>
(function(){
  var meta = `)
	doc.WriteString(safeMetaJSON)
	doc.WriteString(`;
  var rows = Array.prototype.slice.call(document.querySelectorAll('.bom-row'));
  var comps = Array.prototype.slice.call(document.querySelectorAll('.comp'));
  var search = document.getElementById('search');
  var sideFilter = document.getElementById('sideFilter');
  var progress = document.getElementById('progress');

  function highlightRefs(refSet) {
    var hasAny = refSet && Object.keys(refSet).length > 0;
    comps.forEach(function(g){
      var r = g.getAttribute('data-ref');
      g.classList.toggle('hl', hasAny && !!refSet[r]);
      g.classList.toggle('dim', hasAny && !refSet[r]);
    });
  }

  function updateProgress() {
    var done = 0;
    rows.forEach(function(tr){
      var chk = tr.querySelector('.done-chk');
      var isDone = chk && chk.checked;
      tr.classList.toggle('done', isDone);
      if (isDone) done++;
    });
    progress.textContent = done + ' / ' + meta.total_groups + ' groups soldered';
  }

  function applyFilter() {
    var q = (search.value || '').toLowerCase();
    var side = sideFilter.value;
    rows.forEach(function(tr){
      var matchSide = side === 'ALL' || tr.getAttribute('data-side') === side;
      var matchQ = !q || tr.textContent.toLowerCase().indexOf(q) !== -1;
      tr.style.display = (matchSide && matchQ) ? '' : 'none';
    });
  }

  rows.forEach(function(tr){
    tr.addEventListener('click', function(ev){
      if (ev.target && ev.target.classList.contains('done-chk')) { updateProgress(); return; }
      rows.forEach(function(r){ r.classList.remove('active'); });
      tr.classList.add('active');
      var refs = (tr.getAttribute('data-refs') || '').split('|');
      var set = {};
      refs.forEach(function(r){ if (r) set[r] = true; });
      highlightRefs(set);
    });
  });

  search.addEventListener('input', applyFilter);
  sideFilter.addEventListener('change', applyFilter);
})();
</script>
</body>
</html>`)

	return doc.String(), nil
}

func padWorldPos(cx, cy, rotDeg, lx, ly float64) (float64, float64) {
	if rotDeg == 0 {
		return cx + lx, cy + ly
	}
	rad := rotDeg * math.Pi / 180.0
	cosA := math.Cos(rad)
	sinA := math.Sin(rad)
	return cx + lx*cosA - ly*sinA, cy + lx*sinA + ly*cosA
}

func classifyAssemblyStage(c IBOMPart) AssemblyStage {
	for _, pad := range c.Pads {
		if pad.DrillMM > 0 {
			return StageTHTConnector
		}
	}
	fpUpper := strings.ToUpper(c.Footprint)
	refUpper := strings.ToUpper(strings.TrimSpace(c.RefDes))
	if strings.HasPrefix(refUpper, "J") || strings.Contains(fpUpper, "CONN") ||
		strings.Contains(fpUpper, "JST") || strings.Contains(fpUpper, "HEADER") ||
		strings.Contains(fpUpper, "THT") || strings.Contains(fpUpper, "D38999") {
		return StageTHTConnector
	}
	if strings.HasPrefix(refUpper, "U") || strings.Contains(fpUpper, "QFP") ||
		strings.Contains(fpUpper, "QFN") || strings.Contains(fpUpper, "BGA") ||
		strings.Contains(fpUpper, "LGA") || strings.Contains(fpUpper, "SOIC") {
		return StageSMDIC
	}
	if c.HeightZMM >= 3.0 || strings.HasPrefix(refUpper, "L") || strings.HasPrefix(refUpper, "Q") {
		return StageSMDPowerTall
	}
	return StageSMDLowProfile
}

func stageDisplayName(stage AssemblyStage) string {
	switch stage {
	case StageSMDLowProfile:
		return "1. SMD Low-Profile"
	case StageSMDIC:
		return "2. SMD ICs & Fine-Pitch"
	case StageSMDPowerTall:
		return "3. SMD Power & Tall"
	case StageTHTConnector:
		return "4. THT & Connectors"
	default:
		return string(stage)
	}
}

func normalizeSide(side string) string {
	upper := strings.ToUpper(strings.TrimSpace(side))
	if upper == "B.CU" || upper == "BOTTOM" {
		return "B.Cu"
	}
	return "F.Cu"
}

func solderNotesForPart(stage AssemblyStage, c IBOMPart) string {
	fpUpper := strings.ToUpper(c.Footprint)
	switch stage {
	case StageSMDLowProfile:
		return "Reflow or tack one pad first; verify tombstoning."
	case StageSMDIC:
		if strings.Contains(fpUpper, "QFN") || strings.Contains(fpUpper, "LGA") || strings.Contains(fpUpper, "BGA") {
			return "Hot-air/reflow only; check pin-1 orientation and exposed thermal pad."
		}
		return "Check pin-1 mark; drag-solder with flux and inspect bridges."
	case StageSMDPowerTall:
		return "Preheat board to 120C for heavy copper thermal mass."
	case StageTHTConnector:
		return "Install last; verify mechanical alignment and 100% barrel fill."
	default:
		return "Standard IPC-A-610 Class 3 inspection."
	}
}
