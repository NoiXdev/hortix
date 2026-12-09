package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestOpenAPICommand(t *testing.T) {
	var out, errOut bytes.Buffer
	code := newRegistryWith(Deps{}).run(context.Background(), []string{"openapi"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	var doc struct {
		OpenAPI string                     `json:"openapi"`
		Paths   map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out.String())
	}
	if doc.OpenAPI == "" {
		t.Error("document has no openapi version")
	}
	if _, ok := doc.Paths["/api/v1/agents"]; !ok {
		t.Errorf("paths lack /api/v1/agents: %d paths", len(doc.Paths))
	}
}

func TestOpenAPICommandRejectsArguments(t *testing.T) {
	var out, errOut bytes.Buffer
	code := newRegistryWith(Deps{}).run(context.Background(), []string{"openapi", "extra"}, &out, &errOut)
	if code != 2 || out.Len() != 0 {
		t.Fatalf("exit %d, stdout %q; want 2 and no output", code, out.String())
	}
}
