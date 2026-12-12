package materials

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
)

//go:embed data/*.json
var engineeringDataFS embed.FS

// loadEmbeddedEngineeringMaterials decodes every data/*.json file (sorted by
// file name) into a flat material list.
func loadEmbeddedEngineeringMaterials() ([]EngineeringMaterial, error) {
	names, err := fs.Glob(engineeringDataFS, "data/*.json")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var all []EngineeringMaterial
	for _, name := range names {
		raw, err := engineeringDataFS.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var part []EngineeringMaterial
		if err := json.Unmarshal(raw, &part); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		all = append(all, part...)
	}
	return all, nil
}
