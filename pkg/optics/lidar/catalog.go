// Package lidar provides a physically-grounded LiDAR stealth, bidirectional
// reflectance (BRDF), laser cross section (LCS), atmospheric link-budget, and
// Neyman-Pearson detection probability solver across 905 nm, 1064 nm, and
// 1550 nm wavelengths.
package lidar

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

//go:embed data/coatings.json
var embeddedCoatingsJSON []byte

// CoatingMaterial describes the spectral reflectance and microfacet BRDF
// properties of an optical surface or stealth coating.
type CoatingMaterial struct {
	ID                 string  `json:"id"`
	Name               string  `json:"name"`
	Category           string  `json:"category"`
	Reflectance905NM   float64 `json:"reflectance_905nm"`
	Reflectance1064NM  float64 `json:"reflectance_1064nm"`
	Reflectance1550NM  float64 `json:"reflectance_1550nm"`
	DiffuseFraction    float64 `json:"diffuse_fraction"`
	SpecularFraction   float64 `json:"specular_fraction"`
	Roughness          float64 `json:"roughness"`
	FresnelF0          float64 `json:"fresnel_f0"`
	RetroReflectFactor float64 `json:"retro_reflect_factor"`
	Notes              string  `json:"notes,omitempty"`
}

// ReflectanceAt returns the linearly interpolated spectral reflectance rho(lambda)
// for wavelengthNM in [905, 1550] (clamped at the catalog endpoints).
func (m CoatingMaterial) ReflectanceAt(wavelengthNM float64) float64 {
	switch {
	case wavelengthNM <= 905.0:
		return clamp(m.Reflectance905NM, 0, 1)
	case wavelengthNM <= 1064.0:
		t := (wavelengthNM - 905.0) / (1064.0 - 905.0)
		return clamp(m.Reflectance905NM+t*(m.Reflectance1064NM-m.Reflectance905NM), 0, 1)
	case wavelengthNM <= 1550.0:
		t := (wavelengthNM - 1064.0) / (1550.0 - 1064.0)
		return clamp(m.Reflectance1064NM+t*(m.Reflectance1550NM-m.Reflectance1064NM), 0, 1)
	default:
		return clamp(m.Reflectance1550NM, 0, 1)
	}
}

// Validate checks physical bounds on the coating parameters.
func (m CoatingMaterial) Validate() error {
	if strings.TrimSpace(m.ID) == "" {
		return errors.New("lidar: coating id must not be empty")
	}
	for _, pair := range []struct {
		name string
		val  float64
	}{
		{"reflectance_905nm", m.Reflectance905NM},
		{"reflectance_1064nm", m.Reflectance1064NM},
		{"reflectance_1550nm", m.Reflectance1550NM},
		{"diffuse_fraction", m.DiffuseFraction},
		{"specular_fraction", m.SpecularFraction},
		{"roughness", m.Roughness},
		{"fresnel_f0", m.FresnelF0},
	} {
		if !isFinite(pair.val) || pair.val < 0 || pair.val > 1 {
			return fmt.Errorf("lidar: coating %q %s=%.4f out of [0, 1]", m.ID, pair.name, pair.val)
		}
	}
	if !isFinite(m.RetroReflectFactor) || m.RetroReflectFactor < 0 || m.RetroReflectFactor > 10 {
		return fmt.Errorf("lidar: coating %q retro_reflect_factor=%.4f out of [0, 10]", m.ID, m.RetroReflectFactor)
	}
	return nil
}

type coatingCatalogFile struct {
	SchemaVersion string            `json:"schema_version"`
	Description   string            `json:"description"`
	Coatings      []CoatingMaterial `json:"coatings"`
}

// CoatingCatalog stores optical coating definitions indexed by lowercase ID.
type CoatingCatalog struct {
	byID map[string]CoatingMaterial
	ids  []string
}

// ParseCoatingCatalog decodes and validates a JSON coating catalog payload.
func ParseCoatingCatalog(raw []byte) (*CoatingCatalog, error) {
	var doc coatingCatalogFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse coating catalog json: %w", err)
	}
	if len(doc.Coatings) == 0 {
		return nil, errors.New("lidar: coating catalog is empty")
	}
	cat := &CoatingCatalog{
		byID: make(map[string]CoatingMaterial, len(doc.Coatings)),
		ids:  make([]string, 0, len(doc.Coatings)),
	}
	for _, m := range doc.Coatings {
		if err := m.Validate(); err != nil {
			return nil, err
		}
		key := strings.ToLower(strings.TrimSpace(m.ID))
		if _, dup := cat.byID[key]; dup {
			return nil, fmt.Errorf("lidar: duplicate coating id %q", m.ID)
		}
		cat.byID[key] = m
		cat.ids = append(cat.ids, key)
	}
	sort.Strings(cat.ids)
	return cat, nil
}

var (
	defaultCatOnce sync.Once
	defaultCat     *CoatingCatalog
	defaultCatErr  error
)

// DefaultCatalog returns the embedded optical coating catalog.
func DefaultCatalog() (*CoatingCatalog, error) {
	defaultCatOnce.Do(func() {
		defaultCat, defaultCatErr = ParseCoatingCatalog(embeddedCoatingsJSON)
	})
	return defaultCat, defaultCatErr
}

// Get looks up a coating material by ID (case-insensitive).
func (c *CoatingCatalog) Get(id string) (CoatingMaterial, bool) {
	if c == nil {
		return CoatingMaterial{}, false
	}
	m, ok := c.byID[strings.ToLower(strings.TrimSpace(id))]
	return m, ok
}

// List returns all coatings sorted by ID.
func (c *CoatingCatalog) List() []CoatingMaterial {
	if c == nil {
		return nil
	}
	out := make([]CoatingMaterial, 0, len(c.ids))
	for _, id := range c.ids {
		out = append(out, c.byID[id])
	}
	return out
}
