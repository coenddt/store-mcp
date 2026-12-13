package storemcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDescribeSchemasUsesRealGoStore(t *testing.T) {
	st := openMCPStore(t, ":memory:")
	defer st.Close()
	server, err := NewServer(st, Options{Resources: []string{"User"}})
	if err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "describe_schemas", "arguments": map[string]any{}},
	})
	raw, err := server.HandleMessage(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `\"name\":\"User\"`) || !strings.Contains(text, `\"age\"`) {
		t.Fatalf("describe response = %s", text)
	}
}
