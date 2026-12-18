package providers

import (
	"encoding/json"

	"github.com/invopop/jsonschema"
)

// SchemaOf reflects v's type into a self-contained JSON schema: no $ref
// indirection and no additional properties, which strict structured output
// modes require.
func SchemaOf(v any) *jsonschema.Schema {
	r := jsonschema.Reflector{DoNotReference: true, AllowAdditionalProperties: false}
	return r.Reflect(v)
}

// schemaMap returns s as a generic map without the $schema keyword, which
// provider APIs do not accept inside tool and response schemas.
func schemaMap(s *jsonschema.Schema) (map[string]any, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	delete(m, "$schema")
	return m, nil
}
