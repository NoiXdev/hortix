package api

import (
	"encoding/json"
	"fmt"
)

// OpenAPIJSON returns the OpenAPI document the API serves at
// /api/openapi.json. Building it needs no collaborators: every operation is
// registered without calling its dependencies.
func OpenAPIJSON(version string) ([]byte, error) {
	b, err := json.Marshal(newServer(Deps{Version: version}).api.OpenAPI())
	if err != nil {
		return nil, fmt.Errorf("marshal openapi document: %w", err)
	}
	return b, nil
}
