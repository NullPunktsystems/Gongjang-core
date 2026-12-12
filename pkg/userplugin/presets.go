package userplugin

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// AvailablePresets returns the canonical domain starter plugin preset IDs.
func AvailablePresets() []string {
	return []string{"aero-check", "pcb-drc-hook", "material-pack", "python-rpc"}
}

func floatPtr(v float64) *float64 { return &v }

// ScaffoldPreset generates a domain-specific starter plugin with real typed Params,
// lifecycle Hooks, commands, rules, and computed SHA-256 integrity hash.
func (m *Manager) ScaffoldPreset(parentDir, id, preset string) (string, error) {
	if !idSlugRE.MatchString(id) {
		return "", fmt.Errorf("%w: invalid scaffold id %q", ErrInvalidManifest, id)
	}
	pluginDir := filepath.Join(parentDir, id)
	if _, err := safeio.EnsureSafeDir(pluginDir); err != nil {
		return "", fmt.Errorf("userplugin scaffold preset dir: %w", err)
	}

	var man Manifest
	var entryName, entryBody string

	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "aero-check":
		entryName = "aero_check.npscript"
		entryBody = `hook check_aero:
  compute_metric margin_pct model.static_margin_pct
  if params.strict_mode == 1 then log running strict aero envelope check
  if model.static_margin_pct < params.min_static_margin then emit_warning AERO_SM Static margin below threshold
  set_prop aero_checked true
`
		man = Manifest{
			SchemaVersion: 1, ID: id, Name: "Aero Static Margin Guard", Version: "0.1.0",
			Author: "Nullpunkt User", Description: "Checks aerodynamic static margin after every solve.",
			Apps: []string{"aperture"}, Runtime: RuntimeScript, Entrypoint: entryName,
			Permissions: []Permission{PermReadModel, PermRegisterCommands, PermRegisterRule},
			Commands:    []CommandContrib{{ID: "check_aero", Title: "Aero: Check Static Margin", Category: "Aero", Hook: "check_aero"}},
			Rules:       []RuleContrib{{ID: "sm_guard", Severity: "warning", Category: "Stability", Description: "Minimum static margin check", Hook: "check_aero"}},
			Hooks:       []HookSpec{{Event: EventOnSolve, Command: "check_aero", Priority: 50}},
			Params: []ParamSpec{
				{Key: "min_static_margin", Label: "Min Static Margin (%)", Type: ParamNumber, Default: 5.0, Min: floatPtr(0), Max: floatPtr(30)},
				{Key: "strict_mode", Label: "Strict Mode", Type: ParamBool, Default: true},
				{Key: "regime", Label: "Flight Regime", Type: ParamEnum, Default: "subsonic", Options: []string{"subsonic", "transonic", "supersonic"}},
			},
		}

	case "pcb-drc-hook":
		entryName = "pcb_drc.npscript"
		entryBody = `hook check_drc:
  compute_metric clearance_mm model.min_clearance_mm
  if model.min_clearance_mm < params.min_clearance_mm then emit_error PCB_CLR Trace clearance below shop floor limit
  log pcb drc hook complete
`
		man = Manifest{
			SchemaVersion: 1, ID: id, Name: "PCB Shop-Floor DRC Hook", Version: "0.1.0",
			Author: "Nullpunkt User", Description: "Enforces custom trace clearance thresholds on DRC and route events.",
			Apps: []string{"trace"}, Runtime: RuntimeScript, Entrypoint: entryName,
			Permissions: []Permission{PermReadModel, PermRegisterCommands, PermRegisterRule},
			Commands:    []CommandContrib{{ID: "check_drc", Title: "DRC: Shop-Floor Clearance", Category: "DRC", Hook: "check_drc"}},
			Rules:       []RuleContrib{{ID: "shop_clr", Severity: "error", Category: "DRC", Description: "Custom clearance rule", Hook: "check_drc"}},
			Hooks: []HookSpec{
				{Event: EventOnDRC, Command: "check_drc", Priority: 40},
				{Event: EventOnRoute, Command: "check_drc", Priority: 80},
			},
			Params: []ParamSpec{
				{Key: "min_clearance_mm", Label: "Min Clearance (mm)", Type: ParamNumber, Default: 0.15, Min: floatPtr(0.05), Max: floatPtr(2.0)},
				{Key: "ipc_class", Label: "IPC Class", Type: ParamEnum, Default: "Class-3", Options: []string{"Class-2", "Class-3"}},
			},
		}

	case "material-pack":
		entryName = "materials.json"
		entryBody = `{
  "hooks": {
    "apply_materials": {
      "props": {"material_pack": "custom-ti-ram"},
      "metrics": {"density_kg_m3": 4430},
      "logs": ["custom material pack loaded"]
    }
  }
}
`
		man = Manifest{
			SchemaVersion: 1, ID: id, Name: "Custom Material Pack", Version: "0.1.0",
			Author: "Nullpunkt User", Description: "Declarative JSON material & finish pack.",
			Apps: []string{"*"}, Runtime: RuntimeJSONPack, Entrypoint: entryName,
			Permissions: []Permission{PermReadMaterials, PermRegisterCommands},
			Commands:    []CommandContrib{{ID: "apply_materials", Title: "Materials: Load Custom Pack", Category: "Materials", Hook: "apply_materials"}},
			Hooks:       []HookSpec{{Event: EventOnLoad, Command: "apply_materials", Priority: 20}},
			Params: []ParamSpec{
				{Key: "finish_spec", Label: "Finish Spec", Type: ParamString, Default: "AMS-4911"},
			},
		}

	case "python-rpc":
		entryName = "plugin.py"
		entryBody = `#!/usr/bin/env python3
import json, sys
req = json.loads(sys.stdin.readline())
params = (req.get("params") or {}).get("params") or {}
print(json.dumps({
    "jsonrpc": "2.0",
    "id": req.get("id", 1),
    "result": {
        "ok": True,
        "props": {"runtime": "python-rpc", "tag": str(params.get("tag", "default"))},
        "logs": ["python-rpc hook executed"]
    }
}))
`
		man = Manifest{
			SchemaVersion: 1, ID: id, Name: "Python RPC Bridge", Version: "0.1.0",
			Author: "Nullpunkt User", Description: "Opt-in out-of-process Python JSON-RPC 2.0 plugin.",
			Apps: []string{"*"}, Runtime: RuntimeExecRPC, Entrypoint: entryName,
			Permissions: []Permission{PermReadModel, PermRegisterCommands, PermExecSubprocess},
			Commands:    []CommandContrib{{ID: "run_py", Title: "Python: Run RPC Hook", Category: "Plugins", Hook: "run_py"}},
			Hooks:       []HookSpec{{Event: EventOnExport, Command: "run_py", Priority: 60}},
			Params: []ParamSpec{
				{Key: "tag", Label: "Export Tag", Type: ParamString, Default: "v1"},
				{Key: "verbose", Label: "Verbose Logs", Type: ParamBool, Default: false},
			},
		}

	default:
		return "", fmt.Errorf("userplugin: unknown preset %q (available: %s)", preset, strings.Join(AvailablePresets(), ", "))
	}

	entryPath := filepath.Join(pluginDir, entryName)
	if err := safeio.WriteFileAtomic(entryPath, []byte(entryBody), 0o600); err != nil {
		return "", err
	}
	digest, err := ComputeFileSHA256(entryPath)
	if err != nil {
		return "", err
	}
	man.SHA256 = digest
	manBytes, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return "", err
	}
	manBytes = append(manBytes, '\n')
	if err := safeio.WriteFileAtomic(filepath.Join(pluginDir, "plugin.json"), manBytes, 0o600); err != nil {
		return "", err
	}
	readme := fmt.Sprintf("# %s (%s)\n\nPreset: `%s` | Runtime: `%s`\n", man.Name, man.ID, preset, man.Runtime)
	if err := safeio.WriteFileAtomic(filepath.Join(pluginDir, "README.md"), []byte(readme), 0o600); err != nil {
		return "", err
	}
	return pluginDir, nil
}
