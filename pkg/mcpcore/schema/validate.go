package schema

import (
	"encoding/json"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
)

// ValidateAgainstSchema validates raw JSON tool arguments against a JSON Schema
// object (required fields, string enums, numeric bounds, and finite numbers).
func ValidateAgainstSchema(inputSchema, args json.RawMessage) error {
	return mcpcore.ValidateToolArgsJSON(inputSchema, args)
}
