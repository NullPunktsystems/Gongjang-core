//go:build !internal_research

package materials

import "embed"

//go:embed data/aluminum.json data/composites.json data/cores_ceramics_commercial.json data/polymers_specialty.json data/ti_super_steel.json
var engineeringDataFS embed.FS

const includeResearchMaterials = false

var researchSurfaceMaterials []MaterialSpec
