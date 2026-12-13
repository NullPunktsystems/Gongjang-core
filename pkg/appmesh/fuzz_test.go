package appmesh

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bus"
)

func FuzzAppMeshFrameAndManifestDecode(f *testing.F) {
	validManifest, _ := json.Marshal(AppManifest{
		AppID:       "aperture",
		DisplayName: "Aperture",
		Version:     "1.0.0",
		Menus: []MenuContribution{
			{ID: "aperture.open", Label: "Open", MenuPath: "Apps", Action: "open", AcceptsTypes: []string{"np-board"}},
		},
	})
	validState, _ := json.Marshal(StateUpdate{
		EntityType: "np-board",
		EntityID:   "fc_01",
		Revision:   1,
		SenderApp:  "trace",
		Payload:    json.RawMessage(`{"width_mm":72.0}`),
	})
	deepNested := append(bytes.Repeat([]byte("["), 2048), bytes.Repeat([]byte("]"), 2048)...)

	f.Add(validManifest)
	f.Add(validState)
	f.Add([]byte(`{"kind":"rpc_call","req_id":"1","target_app":"trace","payload":{}}`))
	f.Add(deepNested)
	f.Add([]byte(`{"entity_type":`))
	f.Add([]byte{})

	storeDir := f.TempDir()
	store := NewManifestStore(storeDir)

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256*1024 {
			return
		}
		// 1. Fuzz bus.Envelope, StateUpdate, ActionInvocation, ActionResult, AppManifest JSON decode.
		var env bus.Envelope
		_ = json.Unmarshal(data, &env)

		var upd StateUpdate
		_ = json.Unmarshal(data, &upd)

		var inv ActionInvocation
		_ = json.Unmarshal(data, &inv)

		var res ActionResult
		_ = json.Unmarshal(data, &res)

		var m AppManifest
		if err := json.Unmarshal(data, &m); err == nil {
			for _, mc := range m.Menus {
				_ = mc.Accepts("np-board")
				_ = mc.Accepts("*")
			}
			_, _ = sanitizeAppID(m.AppID)
		}

		// 2. Fuzz ManifestStore on-disk malformed JSON tolerance (must never panic).
		p := filepath.Join(storeDir, "fuzz.json")
		if err := os.WriteFile(p, data, 0o600); err == nil {
			_, _ = store.LoadAll()
		}
	})
}
