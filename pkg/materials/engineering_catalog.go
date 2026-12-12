package materials

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// EngineeringCatalog is a thread-safe, O(1)-indexed aerospace material library supporting
// fast filtered search and runtime registration of imported custom materials.
type EngineeringCatalog struct {
	mu           sync.RWMutex
	byID         map[string]EngineeringMaterial
	orderedIDs   []string
	searchTokens map[string]string
}

var (
	defaultOnce    sync.Once
	defaultCatalog *EngineeringCatalog
)

// DefaultEngineeringCatalog returns the process-wide aerospace material catalog populated
// with 300+ verified materials.
func DefaultEngineeringCatalog() *EngineeringCatalog {
	defaultOnce.Do(func() {
		cat := NewEngineeringCatalog()
		all, err := loadEmbeddedEngineeringMaterials()
		if err != nil {
			panic(fmt.Sprintf("embedded materials: %v", err))
		}
		for _, m := range all {
			if len(m.TempDeratingCurve) == 0 {
				m.TempDeratingCurve = defaultDeratingCurve(m.MaxServiceTempK)
			}
			if m.ShearModulusGPa == 0 && !m.IsComposite {
				m.ShearModulusGPa = m.EffectiveShearModulusGPa()
			}
			if err := cat.Register(m); err != nil {
				panic(fmt.Sprintf("builtin material %q failed validation: %v", m.ID, err))
			}
		}
		defaultCatalog = cat
	})
	return defaultCatalog
}

// NewEngineeringCatalog creates an empty material catalog.
func NewEngineeringCatalog() *EngineeringCatalog {
	return &EngineeringCatalog{
		byID:         make(map[string]EngineeringMaterial, 64),
		orderedIDs:   make([]string, 0, 64),
		searchTokens: make(map[string]string, 64),
	}
}

// Register validates and adds (or updates) a material in the catalog.
func (c *EngineeringCatalog) Register(m EngineeringMaterial) error {
	m.ID = normalizeID(m.ID)
	if m.Category == "" {
		m.Category = CategoryCustom
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if len(m.TempDeratingCurve) == 0 {
		m.TempDeratingCurve = defaultDeratingCurve(m.MaxServiceTempK)
	}
	if m.ShearModulusGPa == 0 && !m.IsComposite {
		m.ShearModulusGPa = m.EffectiveShearModulusGPa()
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	_, existed := c.byID[m.ID]
	c.byID[m.ID] = cloneMaterial(m)
	c.searchTokens[m.ID] = buildSearchBlob(m)
	if !existed {
		c.orderedIDs = append(c.orderedIDs, m.ID)
		sort.Strings(c.orderedIDs)
	}
	return nil
}

// Count returns the total number of materials in the catalog.
func (c *EngineeringCatalog) Count() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.byID)
}

// ByID performs an O(1) lookup by material ID (case-insensitive normalization).
func (c *EngineeringCatalog) ByID(id string) (EngineeringMaterial, bool) {
	key := normalizeID(id)
	if key == "" {
		return EngineeringMaterial{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	m, ok := c.byID[key]
	if !ok {
		return EngineeringMaterial{}, false
	}
	return cloneMaterial(m), true
}

// All returns a deterministic sorted slice of all materials in the catalog.
func (c *EngineeringCatalog) All() []EngineeringMaterial {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]EngineeringMaterial, 0, len(c.orderedIDs))
	for _, id := range c.orderedIDs {
		out = append(out, cloneMaterial(c.byID[id]))
	}
	return out
}

// CategoryCounts returns the number of materials per category.
func (c *EngineeringCatalog) CategoryCounts() map[Category]int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	counts := make(map[Category]int, 12)
	for _, m := range c.byID {
		counts[m.Category]++
	}
	return counts
}

// Search filters the catalog by free-text query (all space-separated terms must match
// across ID, name, standard, category, source, or notes), optional category, minimum
// service temperature (K), maximum density (kg/m^3), and optional result limit.
func (c *EngineeringCatalog) Search(
	query string,
	category Category,
	minTempK float64,
	maxDensity float64,
	limit int,
) []EngineeringMaterial {
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	catFilter := strings.ToLower(strings.TrimSpace(string(category)))
	if catFilter == "all" {
		catFilter = ""
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	type scored struct {
		mat   EngineeringMaterial
		score int
	}
	matches := make([]scored, 0, 32)
	qLower := strings.ToLower(strings.TrimSpace(query))

	for _, id := range c.orderedIDs {
		m := c.byID[id]
		if catFilter != "" && string(m.Category) != catFilter {
			continue
		}
		if minTempK > 0 && m.MaxServiceTempK < minTempK {
			continue
		}
		if maxDensity > 0 && m.DensityKgM3 > maxDensity {
			continue
		}
		if len(terms) > 0 {
			blob := c.searchTokens[id]
			allMatch := true
			for _, term := range terms {
				if !strings.Contains(blob, term) {
					allMatch = false
					break
				}
			}
			if !allMatch {
				continue
			}
		}

		score := 0
		if qLower != "" {
			if m.ID == qLower || strings.EqualFold(m.Name, qLower) {
				score += 100
			} else if strings.HasPrefix(strings.ToLower(m.Name), qLower) || strings.HasPrefix(m.ID, qLower) {
				score += 50
			} else if strings.Contains(strings.ToLower(m.Name), qLower) {
				score += 20
			}
		}
		matches = append(matches, scored{mat: m, score: score})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].mat.ID < matches[j].mat.ID
	})

	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}

	out := make([]EngineeringMaterial, len(matches))
	for i, sc := range matches {
		out[i] = cloneMaterial(sc.mat)
	}
	return out
}

// Package-level convenience wrappers over DefaultEngineeringCatalog().

func ByID(id string) (EngineeringMaterial, bool) {
	return DefaultEngineeringCatalog().ByID(id)
}

func Search(query string, category Category, minTempK float64, maxDensity float64, limit int) []EngineeringMaterial {
	return DefaultEngineeringCatalog().Search(query, category, minTempK, maxDensity, limit)
}

func Count() int {
	return DefaultEngineeringCatalog().Count()
}

func normalizeID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	b.Grow(len(s))
	lastUnderscore := false
	for _, r := range s {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

func buildSearchBlob(m EngineeringMaterial) string {
	return strings.ToLower(strings.Join([]string{
		m.ID,
		m.Name,
		string(m.Category),
		m.Standard,
		m.Source,
		m.Notes,
	}, " "))
}

func cloneMaterial(m EngineeringMaterial) EngineeringMaterial {
	if len(m.TempDeratingCurve) > 0 {
		cp := make([]TempDeratingPoint, len(m.TempDeratingCurve))
		copy(cp, m.TempDeratingCurve)
		m.TempDeratingCurve = cp
	}
	return m
}
