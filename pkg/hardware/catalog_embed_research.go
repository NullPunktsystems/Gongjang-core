//go:build internal_research

package hardware

import _ "embed"

//go:embed defaults/hardware_catalog.json
var catalogJSON []byte
