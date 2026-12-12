// Package cycles is the shared headless Blender 5.1+ Cycles PBR studio runner:
// Blender discovery, GPU backend selection, OBJ/MTL + camera + lighting
// staging, studio lighting presets, and bounded subprocess execution with
// PNG output verification. It has no dependency on any scene type; callers
// supply Wavefront OBJ/MTL bytes.
package cycles

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"
)

//go:embed data/studio_presets.json
var presetsJSON []byte

// LightSpec is an area light placed relative to the scene center. Pos is in
// multiples of the scene span; Energy is scaled by (span/14)^2 at render time.
type LightSpec struct {
	Name   string     `json:"name"`
	Pos    [3]float64 `json:"pos"`
	Energy float64    `json:"energy"`
	Size   [2]float64 `json:"size"`
	Color  [3]float64 `json:"color"`
}

// FloorSpec describes the studio floor plane material.
type FloorSpec struct {
	BaseColor     [3]float64 `json:"base_color"`
	Roughness     float64    `json:"roughness"`
	SpecularLevel float64    `json:"specular_level,omitempty"`
	Coat          float64    `json:"coat,omitempty"`
	CoatRoughness float64    `json:"coat_roughness,omitempty"`
	Grain         bool       `json:"grain,omitempty"`
}

// StudioPreset is a named lighting and backdrop rig.
type StudioPreset struct {
	ID                 string      `json:"id"`
	Name               string      `json:"name"`
	Background         [3]float64  `json:"background"`
	BackgroundStrength float64     `json:"background_strength"`
	Sky                string      `json:"sky,omitempty"`
	SunElevationDeg    float64     `json:"sun_elevation_deg,omitempty"`
	SunRotationDeg     float64     `json:"sun_rotation_deg,omitempty"`
	Floor              FloorSpec   `json:"floor"`
	Lights             []LightSpec `json:"lights"`
}

type presetFile struct {
	Version int            `json:"version"`
	Presets []StudioPreset `json:"presets"`
}

var (
	presetOnce sync.Once
	presetList []StudioPreset
	presetErr  error
)

func loadPresets() ([]StudioPreset, error) {
	presetOnce.Do(func() {
		var f presetFile
		if err := json.Unmarshal(presetsJSON, &f); err != nil {
			presetErr = fmt.Errorf("cycles: parse studio_presets.json: %w", err)
			return
		}
		presetList = f.Presets
	})
	return presetList, presetErr
}

// Presets returns a copy of every embedded studio preset in file order.
func Presets() ([]StudioPreset, error) {
	list, err := loadPresets()
	if err != nil {
		return nil, err
	}
	out := make([]StudioPreset, len(list))
	for i, p := range list {
		p.Lights = append([]LightSpec(nil), p.Lights...)
		out[i] = p
	}
	return out, nil
}

// LookupPreset returns the preset with the given ID.
func LookupPreset(id string) (StudioPreset, error) {
	all, err := Presets()
	if err != nil {
		return StudioPreset{}, err
	}
	for _, p := range all {
		if p.ID == id {
			return p, nil
		}
	}
	return StudioPreset{}, fmt.Errorf("%w: unknown preset %q", ErrInvalidOptions, id)
}
