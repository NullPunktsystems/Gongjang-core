#!/usr/bin/env python3
"""Fail-closed external ground-truth V&V oracles for Gongjang-core.

Upgrade 1 (CAD / FreeCAD 1.1.4 OpenCASCADE):
  - Primitive sanity row: 300x200x100 mm inverted-winding watermarked box.
  - Non-analytic doubly-curved Sears-Haack body (mesh.SearsHaackMesh): compares
    independent analytical calculus volume V_exact = (3*pi^2/16)*L*Rmax^2
    against OpenCASCADE GProp_GProps + BRepCheck_Analyzer + zero free edges.
  - Open 2x4 NURBS wing patch: BRepCheck_Analyzer 0 errors, pure 7-bit ASCII.

Upgrade 2 (Nonlinear & Stiff SPICE / ngspice 45 vs pkg/spice):
  - Baseline: linear DC resistive bridge.
  - Circuit 1: Full-wave 4-diode bridge rectifier + RC load (steady DC mean,
    peak, ripple waveform RMS/max error vs ngspice 45).
  - Circuit 2: BJT common-emitter amplifier (DC Q-point Vce/Ic, 5 kHz AC gain
    & phase, large-signal transient saturation/cutoff clipping vs ngspice 45).
  - Circuit 3: MOSFET hard-switched 50 kHz PWM buck stage (10 ns rise/fall,
    inductor current ripple & output voltage transient vs ngspice 45).
  - Circuit 4: Rail-clamped Op-Amp Schmitt trigger with hysteresis (V_TH+,
    V_TH-, and +/- rail clamps vs ngspice 45).
"""

import argparse
import glob
import json
import math
import os
import re
import shutil
import subprocess
import sys
import tempfile


def resolve_oracle(name: str, env_var: str, nix_glob: str) -> str:
    env_val = os.environ.get(env_var, "").strip()
    if env_val and os.path.isfile(env_val) and os.access(env_val, os.X_OK):
        return env_val
    path_val = shutil.which(name)
    if path_val:
        return path_val
    matches = sorted(glob.glob(f"/nix/store/{nix_glob}/bin/{name}"))
    for cand in reversed(matches):
        if os.path.isfile(cand) and os.access(cand, os.X_OK):
            return cand
    print(f"FAIL: missing oracle {name}", file=sys.stderr)
    sys.exit(1)


def resolve_go_cmd() -> list[str]:
    if os.environ.get("VV_USE_NIX_GO") == "1":
        nix_bin = shutil.which("nix")
        if nix_bin:
            return [nix_bin, "develop", "--command", "go"]
    env_go = os.environ.get("VV_GO_BIN", "").strip()
    if env_go and os.path.isfile(env_go) and os.access(env_go, os.X_OK):
        return [env_go]
    path_go = shutil.which("go")
    if path_go:
        return [path_go]
    matches = sorted(glob.glob("/nix/store/*-go-1.*/bin/go"))
    if matches:
        return [matches[-1]]
    nix_bin = shutil.which("nix")
    if nix_bin:
        return [nix_bin, "develop", "--command", "go"]
    print("FAIL: missing oracle go", file=sys.stderr)
    sys.exit(1)


GO_STEP_HELPER = r"""package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/cadexport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/mesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func makeInvertedBox(dx, dy, dz float64) []cadexport.Triangle {
	v := [8]math3d.Vec3{
		{X: 0, Y: 0, Z: 0}, {X: dx, Y: 0, Z: 0}, {X: dx, Y: dy, Z: 0}, {X: 0, Y: dy, Z: 0},
		{X: 0, Y: 0, Z: dz}, {X: dx, Y: 0, Z: dz}, {X: dx, Y: dy, Z: dz}, {X: 0, Y: dy, Z: dz},
	}
	idx := [][3]int{
		{0, 2, 1}, {0, 3, 2}, {4, 5, 6}, {4, 6, 7},
		{0, 1, 5}, {0, 5, 4}, {3, 7, 6}, {3, 6, 2},
		{0, 4, 7}, {0, 7, 3}, {1, 2, 6}, {1, 6, 5},
	}
	out := make([]cadexport.Triangle, 0, len(idx))
	for _, f := range idx {
		out = append(out, cadexport.Triangle{A: v[f[0]], B: v[f[2]], C: v[f[1]]})
	}
	return out
}

func panelMeshToTrianglesMM(pm *mesh.PanelMesh) []cadexport.Triangle {
	tris := make([]cadexport.Triangle, 0, len(pm.Faces)*2)
	for i, f := range pm.Faces {
		v0, v1, v2 := pm.Vertices[f[0]], pm.Vertices[f[1]], pm.Vertices[f[2]]
		tris = append(tris, cadexport.Triangle{A: v0, B: v1, C: v2})
		if !pm.FaceIsTri[i] {
			v3 := pm.Vertices[f[3]]
			tris = append(tris, cadexport.Triangle{A: v0, B: v2, C: v3})
		}
	}
	return tris
}

func main() {
	outDir := os.Args[1]

	// 1. Primitive sanity box (watermarked)
	solidAssy := cadexport.Assembly{
		ID: "VV_SOLID_BOX",
		Parts: []cadexport.AssemblyPart{
			{ID: "BOX_300X200X100", Name: "Sanity Box", Triangles: makeInvertedBox(300, 200, 100)},
		},
	}
	solidSTEP, err := cadexport.ExportSTEPAP242(solidAssy, cadexport.STEPPMIOptions{IncludePMI: true})
	if err != nil {
		fmt.Fprintf(os.Stderr, "solid step export: %v\n", err)
		os.Exit(1)
	}
	solidSTEP = license.StampWatermarkSTEP(solidSTEP)
	if err := os.WriteFile(filepath.Join(outDir, "solid.step"), solidSTEP, 0o644); err != nil {
		os.Exit(1)
	}

	// 2. Non-analytic doubly-curved Sears-Haack body (independent analytical volume)
	const shLenMM = 2000.0
	const shRMaxMM = 200.0
	shExactVolMM3 := (3.0 * math.Pi * math.Pi / 16.0) * shLenMM * shRMaxMM * shRMaxMM
	shMesh := mesh.SearsHaackMesh(shLenMM, shRMaxMM, 48, 36)
	shAssy := cadexport.Assembly{
		ID: "VV_SEARS_HAACK",
		Parts: []cadexport.AssemblyPart{
			{ID: "SEARS_HAACK_BODY", Name: "Sears-Haack Body", Triangles: panelMeshToTrianglesMM(shMesh)},
		},
	}
	shSTEP, err := cadexport.ExportSTEPAP242(shAssy, cadexport.STEPPMIOptions{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "sears-haack step export: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(outDir, "sears_haack.step"), shSTEP, 0o644); err != nil {
		os.Exit(1)
	}

	// 3. Open 2x4 NURBS wing patch
	nurbsAssy := cadexport.Assembly{
		ID: "VV_NURBS_PATCH",
		Parts: []cadexport.AssemblyPart{
			{
				ID: "WING_PATCH", Name: "Open NURBS Patch", HasNURBS: true,
				ControlNet: [2][4]math3d.Vec3{
					{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 20}, {X: 250, Y: 0, Z: 10}, {X: 400, Y: 0, Z: 0}},
					{{X: 50, Y: 500, Z: 0}, {X: 150, Y: 500, Z: 15}, {X: 260, Y: 500, Z: 8}, {X: 380, Y: 500, Z: 0}},
				},
			},
		},
	}
	nurbsSTEP, err := cadexport.ExportSTEPAP242(nurbsAssy, cadexport.STEPPMIOptions{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nurbs step export: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(outDir, "nurbs.step"), nurbsSTEP, 0o644); err != nil {
		os.Exit(1)
	}

	meta := map[string]float64{
		"sh_exact_vol_mm3": shExactVolMM3,
		"sh_len_mm":        shLenMM,
		"sh_diam_mm":       2.0 * shRMaxMM,
	}
	rawMeta, err := json.Marshal(meta)
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal cad_meta: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(outDir, "cad_meta.json"), rawMeta, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write cad_meta: %v\n", err)
		os.Exit(1)
	}
}
"""

FREECAD_CHECK_SCRIPT = r"""import json, os
import Part

out_dir = os.environ["VV_STEP_DIR"]

def inspect_shape(path):
    sh = Part.read(path)
    bop_err = ""
    try:
        sh.check(True)
    except Exception as exc:
        bop_err = str(exc)
    free_edges = 0
    for e in sh.Edges:
        if len(sh.ancestorsOfType(e, Part.Face)) == 1:
            free_edges += 1
    bb = sh.BoundBox
    return {
        "is_null": bool(sh.isNull()),
        "is_valid": bool(sh.isValid()),
        "solids": len(sh.Solids),
        "faces": len(sh.Faces),
        "free_edges": free_edges,
        "volume": float(sh.Volume),
        "area": float(sh.Area),
        "bbox": [float(bb.XLength), float(bb.YLength), float(bb.ZLength)],
        "bop_err": bop_err,
    }

res = {
    "solid": inspect_shape(os.path.join(out_dir, "solid.step")),
    "sears_haack": inspect_shape(os.path.join(out_dir, "sears_haack.step")),
    "nurbs": inspect_shape(os.path.join(out_dir, "nurbs.step")),
}
with open(os.path.join(out_dir, "freecad_result.json"), "w") as fh:
    json.dump(res, fh)
"""

GO_SPICE_HELPER = r"""package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"

	"github.com/NullPunktsystems/Gongjang-core/pkg/spice"
)

func check(err error, label string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", label, err)
		os.Exit(1)
	}
}

func main() {
	// Baseline: DC resistive bridge
	dcC := spice.NewCircuit("DC Bridge")
	dcC.AddVSource("V1", "in", "0", 12.0, 0)
	dcC.AddResistor("R1", "in", "n1", 1000.0)
	dcC.AddResistor("R2", "n1", "0", 2000.0)
	dcC.AddResistor("R3", "in", "n2", 3000.0)
	dcC.AddResistor("R4", "n2", "0", 1500.0)
	dcC.AddResistor("R5", "n1", "n2", 4700.0)
	dcRes, err := dcC.SolveDC()
	check(err, "baseline dc")

	// Circuit 1: Full-wave 4-diode bridge rectifier + RC load
	c1 := spice.NewCircuit("Diode Bridge Rectifier")
	c1.AddModel(spice.DefaultDiodeModel("D1N4148"))
	c1.Elements = append(c1.Elements, spice.Element{
		Name: "V1", Kind: spice.ElemVSource, Nodes: []string{"acp", "acn"},
		Wave: spice.Waveform{Kind: spice.WaveSin, DC: 0, Amp: 10.0, FreqHz: 1000.0},
	})
	c1.AddResistor("RBAL1", "acp", "0", 1e6)
	c1.AddResistor("RBAL2", "acn", "0", 1e6)
	c1.AddDiode("D1", "acp", "vout", "D1N4148")
	c1.AddDiode("D2", "acn", "vout", "D1N4148")
	c1.AddDiode("D3", "0", "acp", "D1N4148")
	c1.AddDiode("D4", "0", "acn", "D1N4148")
	c1.AddResistor("RLOAD", "vout", "0", 1000.0)
	c1.AddCapacitor("C1", "vout", "0", 10e-6)
	tr1, err := c1.SimulateTransient(spice.TransientConfig{
		StepS: 10e-6, MaxStepS: 10e-6, StopS: 5e-3,
		Method: spice.MethodTrapezoidal, UseInitialConditions: true,
	})
	check(err, "circuit1 bridge")

	// Circuit 2: BJT Common-Emitter Amplifier (DC + AC + Clipping Transient)
	buildCE := func(sinAmp, acMag float64) *spice.Circuit {
		c := spice.NewCircuit("BJT CE")
		c.AddModel(spice.DefaultBJTModel("Q2N2222", false))
		c.AddVSource("VCC", "vcc", "0", 12.0, 0)
		c.Elements = append(c.Elements, spice.Element{
			Name: "VIN", Kind: spice.ElemVSource, Nodes: []string{"in", "0"},
			ACMag: acMag, Wave: spice.Waveform{Kind: spice.WaveSin, DC: 0, Amp: sinAmp, FreqHz: 1000.0},
		})
		c.AddResistor("R1", "vcc", "base", 47000.0)
		c.AddResistor("R2", "base", "0", 10000.0)
		c.AddResistor("RC", "vcc", "coll", 2200.0)
		c.AddResistor("RE", "emit", "0", 470.0)
		c.AddCapacitor("CE", "emit", "0", 100e-6)
		c.AddCapacitor("CIN", "in", "base", 10e-6)
		c.AddCapacitor("COUT", "coll", "out", 10e-6)
		c.AddResistor("RL", "out", "0", 10000.0)
		c.AddBJT("Q1", "coll", "base", "emit", "Q2N2222")
		return c
	}
	c2AC := buildCE(0, 1.0)
	dc2, err := c2AC.SolveDC()
	check(err, "circuit2 dc")
	ac2, err := c2AC.SweepAC(spice.ACSweepConfig{StartHz: 5000, StopHz: 5000, LinearPoints: 1})
	check(err, "circuit2 ac")
	c2Tr := buildCE(0.25, 0)
	tr2, err := c2Tr.SimulateTransient(spice.TransientConfig{
		StepS: 5e-6, MaxStepS: 5e-6, StopS: 2e-3, Method: spice.MethodTrapezoidal,
	})
	check(err, "circuit2 tran")

	// Circuit 3: MOSFET Hard-Switched 50 kHz PWM Buck Stage (10 ns edges)
	c3 := spice.NewCircuit("MOSFET Buck")
	c3.AddModel(spice.DeviceModel{Name: "MBUCK", Type: "NMOS", Vto: 1.5, Kp: 0.2, Lambda: 0.01, W: 1.0, L: 1.0})
	c3.AddModel(spice.DefaultDiodeModel("D1N4148"))
	c3.AddVSource("VIN", "vin", "0", 12.0, 0)
	c3.Elements = append(c3.Elements, spice.Element{
		Name: "VGATE", Kind: spice.ElemVSource, Nodes: []string{"gate", "sw"},
		Wave: spice.Waveform{Kind: spice.WavePulse, V1: 0, V2: 10, DelayS: 0, RiseS: 10e-9, FallS: 10e-9, WidthS: 10e-6, PeriodS: 20e-6},
	})
	c3.AddMOSFET("M1", "vin", "gate", "sw", "MBUCK")
	c3.AddDiode("DFW", "0", "sw", "D1N4148")
	c3.AddInductor("L1", "sw", "vout", 220e-6)
	c3.AddCapacitor("C1", "vout", "0", 22e-6)
	c3.AddResistor("RL", "vout", "0", 10.0)
	tr3, err := c3.SimulateTransient(spice.TransientConfig{
		StepS: 200e-9, MaxStepS: 200e-9, StopS: 600e-6,
		Method: spice.MethodTrapezoidal, UseInitialConditions: true,
	})
	check(err, "circuit3 buck")

	// Circuit 4: Rail-clamped Op-Amp Schmitt Trigger with Hysteresis
	c4 := spice.NewCircuit("Schmitt Trigger")
	c4.AddModel(spice.DefaultDiodeModel("D1N4148"))
	c4.Elements = append(c4.Elements,
		spice.Element{Name: "E1", Kind: spice.ElemVCVS, Nodes: []string{"int", "0", "nplus", "vin"}, Value: 10000.0},
		spice.Element{
			Name: "VIN", Kind: spice.ElemVSource, Nodes: []string{"vin", "0"},
			Wave: spice.Waveform{Kind: spice.WavePWL, Points: []spice.PWLPoint{
				{TimeS: 0, Value: -2.5}, {TimeS: 1.5e-3, Value: 3.5},
				{TimeS: 3.5e-3, Value: -3.5}, {TimeS: 4.0e-3, Value: -2.5},
			}},
		},
	)
	c4.AddResistor("ROUT", "int", "out", 1000.0)
	c4.AddVSource("VHI", "vhi", "0", 4.3, 0)
	c4.AddDiode("DHI", "out", "vhi", "D1N4148")
	c4.AddVSource("VLO", "vlo", "0", -4.3, 0)
	c4.AddDiode("DLO", "vlo", "out", "D1N4148")
	c4.AddResistor("R1", "nplus", "out", 20000.0)
	c4.AddResistor("R2", "nplus", "0", 10000.0)
	c4.AddCapacitor("COUT", "out", "0", 100e-12)
	tr4, err := c4.SimulateTransient(spice.TransientConfig{
		StepS: 5e-6, MaxStepS: 5e-6, StopS: 4e-3, Method: spice.MethodTrapezoidal,
	})
	check(err, "circuit4 schmitt")

	phase := ac2.PhaseDeg["out"][0]
	if phase < 0 {
		phase += 360.0
	}
	payload := map[string]any{
		"dc_n1":    dcRes.NodeVoltages["n1"],
		"dc_n2":    dcRes.NodeVoltages["n2"],
		"c1_t":     tr1.Times,
		"c1_vout":  tr1.NodeVoltages["vout"],
		"c2_vce":   dc2.NodeVoltages["coll"] - dc2.NodeVoltages["emit"],
		"c2_ic":    (12.0 - dc2.NodeVoltages["coll"]) / 2200.0,
		"c2_db":    ac2.MagDB["out"][0],
		"c2_phase": math.Mod(phase, 360.0),
		"c2_t":     tr2.Times,
		"c2_vcoll": tr2.NodeVoltages["coll"],
		"c3_t":     tr3.Times,
		"c3_vout":  tr3.NodeVoltages["vout"],
		"c3_il":    tr3.BranchCurrents["L1"],
		"c4_t":     tr4.Times,
		"c4_vin":   tr4.NodeVoltages["vin"],
		"c4_vout":  tr4.NodeVoltages["out"],
	}
	check(json.NewEncoder(os.Stdout).Encode(payload), "encode json")
}
"""


def interp_wave(ts: list[float], vs: list[float], grid: list[float]) -> list[float]:
    out = []
    idx = 0
    n = len(ts)
    for t in grid:
        while idx + 1 < n and ts[idx + 1] < t:
            idx += 1
        if idx + 1 >= n:
            out.append(vs[-1])
        elif t <= ts[0]:
            out.append(vs[0])
        else:
            t0, t1 = ts[idx], ts[idx + 1]
            frac = (t - t0) / (t1 - t0) if t1 > t0 else 0.0
            out.append(vs[idx] + frac * (vs[idx + 1] - vs[idx]))
    return out


def load_wrdata(path: str) -> tuple[list[float], list[list[float]]]:
    ts = []
    cols: list[list[float]] = []
    with open(path) as fh:
        for line in fh:
            parts = line.strip().split()
            if len(parts) < 2:
                continue
            try:
                vals = [float(p) for p in parts]
            except ValueError:
                continue
            ts.append(vals[0])
            if not cols:
                cols = [[] for _ in range(len(vals) - 1)]
            for i in range(len(vals) - 1):
                cols[i].append(vals[i + 1])
    return ts, cols


def wave_stats(go_t, go_v, ng_t, ng_v, t0, t1, n_pts=400):
    grid = [t0 + (t1 - t0) * i / (n_pts - 1) for i in range(n_pts)]
    gv = interp_wave(go_t, go_v, grid)
    nv = interp_wave(ng_t, ng_v, grid)
    diffs = [abs(a - b) for a, b in zip(gv, nv)]
    rms_err = math.sqrt(sum(d * d for d in diffs) / len(diffs))
    max_err = max(diffs)
    ng_rms = max(math.sqrt(sum(b * b for b in nv) / len(nv)), 1e-9)
    return {
        "go_mean": sum(gv) / len(gv),
        "ng_mean": sum(nv) / len(nv),
        "go_peak": max(gv),
        "ng_peak": max(nv),
        "go_min": min(gv),
        "ng_min": min(nv),
        "rms_err": rms_err,
        "max_err": max_err,
        "rms_pct": rms_err / ng_rms * 100.0,
    }


def extract_schmitt_thresholds(ts, vin, vout):
    vth_pos, vth_neg = None, None
    for i in range(1, len(ts)):
        if vout[i - 1] > 0.0 and vout[i] <= 0.0 and vth_pos is None:
            vth_pos = vin[i]
        if vout[i - 1] < 0.0 and vout[i] >= 0.0 and vth_neg is None:
            vth_neg = vin[i]
    return vth_pos, vth_neg, max(vout), min(vout)


def run_freecad_oracle(repo_root: str, go_cmd: list[str], freecad_bin: str, tmp: str):
    results = []
    go_file = os.path.join(tmp, "vv_step_gen.go")
    open(go_file, "w").write(GO_STEP_HELPER)
    subprocess.run(go_cmd + ["run", go_file, tmp], cwd=repo_root, check=True)

    for fname in ("solid.step", "sears_haack.step", "nurbs.step"):
        raw = open(os.path.join(tmp, fname), "rb").read()
        non_ascii = [b for b in raw if b > 0x7F]
        results.append((f"STEP ASCII ({fname})", len(non_ascii) == 0, f"{len(raw)} bytes, non_ascii={len(non_ascii)}"))

    fc_script = os.path.join(tmp, "check_step.py")
    open(fc_script, "w").write(FREECAD_CHECK_SCRIPT)
    env = os.environ.copy()
    env.update({"VV_STEP_DIR": tmp, "HOME": tmp, "QT_QPA_PLATFORM": "offscreen"})
    proc = subprocess.run([freecad_bin, fc_script], env=env, capture_output=True, text=True)
    res_path = os.path.join(tmp, "freecad_result.json")
    if proc.returncode != 0 or not os.path.isfile(res_path):
        results.append(("FreeCAD execution", False, f"rc={proc.returncode} {proc.stderr.strip()[:200]}"))
        return results

    data = json.load(open(res_path))
    meta = json.load(open(os.path.join(tmp, "cad_meta.json")))

    s = data["solid"]
    vol_err = abs(s["volume"] - 6_000_000.0) / 6_000_000.0 * 100.0
    area_err = abs(s["area"] - 220_000.0) / 220_000.0 * 100.0
    solid_ok = (not s["is_null"] and s["is_valid"] and s["solids"] == 1 and s["free_edges"] == 0
                and s["bop_err"] == "" and vol_err < 0.01 and area_err < 0.01)
    results.append(("CAD sanity box (OpenCASCADE)", solid_ok,
                    f"solids={s['solids']} free_e={s['free_edges']} vol_err={vol_err:.5f}% bop='{s['bop_err']}'"))

    sh = data["sears_haack"]
    v_exact = meta["sh_exact_vol_mm3"]
    sh_err = abs(sh["volume"] - v_exact) / v_exact * 100.0
    sh_ok = (not sh["is_null"] and sh["is_valid"] and sh["solids"] == 1 and sh["free_edges"] == 0
             and sh["volume"] > 0 and sh["bop_err"] == "" and sh_err < 2.0)
    results.append(("CAD Sears-Haack vs analytical", sh_ok,
                    f"OCCT={sh['volume']:.1f} exact={v_exact:.1f} mm3 delta={sh_err:.3f}% free_e={sh['free_edges']} bop='{sh['bop_err']}'"))

    n = data["nurbs"]
    nurbs_ok = (not n["is_null"] and n["is_valid"] and n["solids"] == 0 and n["faces"] == 1
                and n["area"] > 0 and n["bop_err"] == "")
    results.append(("CAD open NURBS (OpenCASCADE)", nurbs_ok,
                    f"faces={n['faces']} area={n['area']:.2f} mm2 bop='{n['bop_err']}'"))
    return results


def run_ngspice_oracle(repo_root: str, go_cmd: list[str], ngspice_bin: str, tmp: str):
    results = []
    go_file = os.path.join(tmp, "vv_spice_gen.go")
    open(go_file, "w").write(GO_SPICE_HELPER)
    go_proc = subprocess.run(go_cmd + ["run", go_file], cwd=repo_root, capture_output=True, text=True, check=True)
    go = json.loads(go_proc.stdout)

    def run_cir(name: str, body: str) -> str:
        p = os.path.join(tmp, name)
        open(p, "w").write(body)
        proc = subprocess.run([ngspice_bin, "-b", p], capture_output=True, text=True)
        if proc.returncode != 0:
            raise RuntimeError(f"{name} rc={proc.returncode}: {(proc.stderr or proc.stdout)[:200]}")
        return proc.stdout + "\n" + proc.stderr

    def parse_val(text: str, key: str) -> float:
        m = re.search(rf"\b{key}\s*=\s*([+-]?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)", text)
        if not m:
            raise RuntimeError(f"missing {key} in ngspice output")
        return float(m.group(1))

    # Baseline DC bridge
    out0 = run_cir("c0_dc.cir", """* Baseline DC Bridge
V1 in 0 DC 12
R1 in n1 1000
R2 n1 0 2000
R3 in n2 3000
R4 n2 0 1500
R5 n1 n2 4700
.control
set noaskquit
op
let dc_n1 = v(n1)
let dc_n2 = v(n2)
print dc_n1 dc_n2
quit
.endc
.end
""")
    ng_n1, ng_n2 = parse_val(out0, "dc_n1"), parse_val(out0, "dc_n2")
    d0 = max(abs(go["dc_n1"] - ng_n1) / ng_n1, abs(go["dc_n2"] - ng_n2) / ng_n2) * 100.0
    results.append(("SPICE baseline DC bridge", d0 < 0.1, f"n1={go['dc_n1']:.5f}/{ng_n1:.5f}V max_diff={d0:.5f}%"))

    # Circuit 1: Full-wave diode bridge rectifier
    w1 = os.path.join(tmp, "c1.dat")
    run_cir("c1_bridge.cir", f"""* Full-Wave Diode Bridge
.model D1N4148 D(IS=1e-14 N=1)
V1 acp acn SIN(0 10 1000)
RBAL1 acp 0 1e6
RBAL2 acn 0 1e6
D1 acp vout D1N4148
D2 acn vout D1N4148
D3 0 acp D1N4148
D4 0 acn D1N4148
RLOAD vout 0 1000
C1 vout 0 10u ic=0
.control
set noaskquit
set wr_singlescale
tran 10u 5m uic
wrdata {w1} v(vout)
quit
.endc
.end
""")
    ng1_t, ng1_c = load_wrdata(w1)
    st1 = wave_stats(go["c1_t"], go["c1_vout"], ng1_t, ng1_c[0], 3e-3, 5e-3)
    c1_ok = st1["rms_pct"] < 2.0 and abs(st1["go_peak"] - st1["ng_peak"]) / st1["ng_peak"] * 100.0 < 2.0
    results.append(("SPICE C1 diode bridge", c1_ok,
                    f"mean={st1['go_mean']:.3f}/{st1['ng_mean']:.3f}V peak={st1['go_peak']:.3f}/{st1['ng_peak']:.3f}V rms_err={st1['rms_err']*1e3:.2f}mV ({st1['rms_pct']:.2f}%)"))

    # Circuit 2: BJT CE Amplifier (DC + AC + Clipping Transient)
    w2 = os.path.join(tmp, "c2.dat")
    out2 = run_cir("c2_bjt.cir", f"""* BJT Common-Emitter DC + AC + Clipping
.model Q2N2222 NPN(IS=1e-14 BF=100 BR=1 NF=1 NR=1 VAF=100)
VCC vcc 0 DC 12
VIN in 0 DC 0 AC 1 SIN(0 0.25 1000)
R1 vcc base 47k
R2 base 0 10k
RC vcc coll 2.2k
RE emit 0 470
CE emit 0 100u
CIN in base 10u
COUT coll out 10u
RL out 0 10k
Q1 coll base emit Q2N2222
.control
set noaskquit
set wr_singlescale
op
let c2_vce = v(coll) - v(emit)
let c2_ic = (12 - v(coll)) / 2200
print c2_vce c2_ic
ac lin 1 5000 5000
let c2_db = real(db(v(out)))
let c2_ph = real(ph(v(out))) * 180 / 3.141592653589793
print c2_db c2_ph
tran 5u 2m
wrdata {w2} v(coll)
quit
.endc
.end
""")
    ng_vce, ng_ic = parse_val(out2, "c2_vce"), parse_val(out2, "c2_ic")
    ng_db, ng_ph = parse_val(out2, "c2_db"), parse_val(out2, "c2_ph") % 360.0
    vce_err = abs(go["c2_vce"] - ng_vce) / abs(ng_vce) * 100.0
    db_err = abs(go["c2_db"] - ng_db)
    ph_err = min(abs(go["c2_phase"] - ng_ph), 360.0 - abs(go["c2_phase"] - ng_ph))
    ng2_t, ng2_c = load_wrdata(w2)
    st2 = wave_stats(go["c2_t"], go["c2_vcoll"], ng2_t, ng2_c[0], 0.2e-3, 2.0e-3)
    c2_ok = vce_err < 1.0 and db_err < 0.5 and ph_err < 2.0 and st2["rms_pct"] < 2.0
    results.append(("SPICE C2 BJT CE DC/AC/clip", c2_ok,
                    f"Vce={go['c2_vce']:.3f}/{ng_vce:.3f}V gain={go['c2_db']:.2f}/{ng_db:.2f}dB ph_err={ph_err:.2f}deg clip_rms={st2['rms_pct']:.2f}%"))

    # Circuit 3: MOSFET hard-switched 50 kHz PWM buck
    w3 = os.path.join(tmp, "c3.dat")
    run_cir("c3_buck.cir", f"""* MOSFET Hard-Switched PWM Buck
.model MBUCK NMOS(LEVEL=1 VTO=1.5 KP=0.2 LAMBDA=0.01)
.model D1N4148 D(IS=1e-14 N=1)
VIN vin 0 DC 12
VGATE gate sw PULSE(0 10 0 10n 10n 10u 20u)
M1 vin gate sw sw MBUCK W=1 L=1
DFW 0 sw D1N4148
L1 sw vout 220u
C1 vout 0 22u ic=0
RL vout 0 10
.control
set noaskquit
set wr_singlescale
tran 200n 600u uic
wrdata {w3} v(vout) i(L1)
quit
.endc
.end
""")
    ng3_t, ng3_c = load_wrdata(w3)
    st3_v = wave_stats(go["c3_t"], go["c3_vout"], ng3_t, ng3_c[0], 400e-6, 600e-6)
    st3_i = wave_stats(go["c3_t"], go["c3_il"], ng3_t, ng3_c[1], 400e-6, 600e-6)
    c3_ok = st3_v["rms_pct"] <= 2.0 and st3_i["rms_pct"] <= 2.0
    results.append(("SPICE C3 MOSFET PWM buck", c3_ok,
                    f"Vout={st3_v['go_mean']:.3f}/{st3_v['ng_mean']:.3f}V ({st3_v['rms_pct']:.2f}%) IL={st3_i['go_mean']:.3f}/{st3_i['ng_mean']:.3f}A ({st3_i['rms_pct']:.2f}%)"))

    # Circuit 4: Op-Amp Schmitt trigger hysteresis
    w4 = os.path.join(tmp, "c4.dat")
    run_cir("c4_schmitt.cir", f"""* Rail-Clamped Op-Amp Schmitt Trigger
.model D1N4148 D(IS=1e-14 N=1)
E1 int 0 nplus vin 10000
ROUT int out 1000
VHI vhi 0 DC 4.3
DHI out vhi D1N4148
VLO vlo 0 DC -4.3
DLO vlo out D1N4148
R1 nplus out 20k
R2 nplus 0 10k
COUT out 0 100p
VIN vin 0 PWL(0 -2.5 1.5m 3.5 3.5m -3.5 4.0m -2.5)
.control
set noaskquit
set wr_singlescale
tran 5u 4m
wrdata {w4} v(vin) v(out)
quit
.endc
.end
""")
    ng4_t, ng4_c = load_wrdata(w4)
    g_p, g_n, g_hi, g_lo = extract_schmitt_thresholds(go["c4_t"], go["c4_vin"], go["c4_vout"])
    n_p, n_n, n_hi, n_lo = extract_schmitt_thresholds(ng4_t, ng4_c[0], ng4_c[1])
    if None in (g_p, g_n, n_p, n_n):
        results.append(("SPICE C4 Schmitt hysteresis", False, f"missing switching edge go=({g_p},{g_n}) ng=({n_p},{n_n})"))
    else:
        e_p = abs(g_p - n_p) / abs(n_p) * 100.0
        e_n = abs(g_n - n_n) / abs(n_n) * 100.0
        e_r = max(abs(g_hi - n_hi) / abs(n_hi), abs(g_lo - n_lo) / abs(n_lo)) * 100.0
        c4_ok = e_p < 2.0 and e_n < 2.0 and e_r < 2.0
        results.append(("SPICE C4 Schmitt hysteresis", c4_ok,
                        f"Vth+={g_p:.3f}/{n_p:.3f}V ({e_p:.2f}%) Vth-={g_n:.3f}/{n_n:.3f}V ({e_n:.2f}%) rails=[{g_lo:.2f},{g_hi:.2f}]V"))
    return results


def main() -> int:
    parser = argparse.ArgumentParser(description="Gongjang-core external ground-truth V&V oracles")
    parser.add_argument("--mode", choices=["pre-commit", "full"], default="pre-commit")
    parser.parse_args()

    repo_root = subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()
    freecad_bin = resolve_oracle("freecadcmd", "VV_FREECAD_BIN", "*-freecad-*")
    ngspice_bin = resolve_oracle("ngspice", "VV_NGSPICE_BIN", "*-ngspice-*")
    go_cmd = resolve_go_cmd()

    with tempfile.TemporaryDirectory(prefix="gj-vv-ext-") as tmp:
        checks = []
        checks.extend(run_freecad_oracle(repo_root, go_cmd, freecad_bin, tmp))
        checks.extend(run_ngspice_oracle(repo_root, go_cmd, ngspice_bin, tmp))

    print("\n--- Gongjang-core External Oracle V&V Summary ---")
    print(f"{'STATUS':<6} | {'CHECK':<32} | DETAILS")
    print("-" * 108)
    failed = 0
    for name, ok, detail in checks:
        status = "PASS" if ok else "FAIL"
        if not ok:
            failed += 1
        print(f"{status:<6} | {name:<32} | {detail}")
    print("-" * 108)
    if failed:
        print(f"FAIL: {failed}/{len(checks)} external oracle check(s) failed", file=sys.stderr)
        return 1
    print(f"PASS: all {len(checks)} external oracle checks passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
