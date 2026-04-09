package provider

import (
	"encoding/json"
	"testing"

	"github.com/dkropachev/juju/pkg/domain"
)

func TestBuildRequestIncludesJSONSchemaResponseFormat(t *testing.T) {
	prov := NewChatCompletionProvider(Config{ModelID: "test-model"})
	schema := json.RawMessage(`{"type":"object","properties":{"outcome":{"type":"string"}},"required":["outcome"],"additionalProperties":false}`)
	ctx := &domain.Context{
		ResponseFormat: &domain.ResponseFormat{
			Type:   "json_schema",
			Schema: &schema,
		},
	}
	req := prov.buildRequest(ctx)
	if req.ResponseFormat == nil {
		t.Fatal("expected response format")
	}
	if req.ResponseFormat.Type != "json_schema" {
		t.Fatalf("response format type = %q, want json_schema", req.ResponseFormat.Type)
	}
	if req.ResponseFormat.JSONSchema == nil || string(req.ResponseFormat.JSONSchema.Schema) != string(schema) {
		t.Fatalf("unexpected response format schema: %#v", req.ResponseFormat.JSONSchema)
	}
}
