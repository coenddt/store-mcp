package storemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	gostore "github.com/coenddt/go-store"
)

func openMCPStore(t *testing.T, dsn string) *gostore.Store {
	t.Helper()
	if os.Getenv("RUST_STORE_FFI") == "" {
		for _, name := range []string{"rust_store_ffi.dll", "librust_store_ffi.so", "librust_store_ffi.dylib"} {
			abs, _ := filepath.Abs(filepath.Join("..", "..", "..", "rust-store", "target", "debug", name))
			if _, err := os.Stat(abs); err == nil {
				gostore.LibraryPath = abs
				break
			}
		}
	}
	st, err := gostore.Open(dsn)
	if err != nil {
		t.Skipf("[环境依赖] 需要 rust_store_ffi: %v", err)
	}
	defn := map[string]any{
		"name": "User", "idPrefix": "u",
		"fields": map[string]any{"name": map[string]any{"type": "string"}, "age": map[string]any{"type": "int"}},
	}
	if err := st.Register(defn); err != nil {
		st.Close()
		t.Fatal(err)
	}
	if err := st.EnsureTables(defn); err != nil {
		st.Close()
		t.Fatal(err)
	}
	return st
}

func callHTTPTool(t *testing.T, url, name string, args map[string]any) (map[string]any, error) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	response, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var rpc RPCResponse
	if err := json.NewDecoder(response.Body).Decode(&rpc); err != nil {
		return nil, err
	}
	rawResult, _ := json.Marshal(rpc.Result)
	var result map[string]any
	if err := json.Unmarshal(rawResult, &result); err != nil {
		return nil, err
	}
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		return result, nil
	}
	text := content[0].(map[string]any)["text"].(string)
	var payload any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return nil, err
	}
	if result["isError"] == true {
		errorObject, _ := payload.(map[string]any)
		return result, &SkinError{Code: "toolError", Message: text, DetailCode: asString(errorObject, "code")}
	}
	return map[string]any{"data": payload}, nil
}

func TestRealStoreHTTPToolsCRUD(t *testing.T) {
	st := openMCPStore(t, filepath.Join(t.TempDir(), "mcp.db"))
	defer st.Close()
	server, err := NewServer(st, Options{Resources: []string{"User"}, Text2Query: passthroughProfile})
	if err != nil {
		t.Fatal(err)
	}
	handle, err := ServeHTTP(server, HTTPOptions{Host: "127.0.0.1", Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer handle.Close(ctx)
	url := handle.HTTPURL()

	created, err := callHTTPTool(t, url, "create_User", map[string]any{"body": map[string]any{"name": "alice", "age": 30}})
	if err != nil {
		t.Fatal(err)
	}
	doc := created["data"].(map[string]any)
	id, _ := doc["_id"].(string)
	if id == "" {
		t.Fatalf("created = %#v", doc)
	}
	if _, err := callHTTPTool(t, url, "list_User", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if _, err := callHTTPTool(t, url, "get_User", map[string]any{"id": id}); err != nil {
		t.Fatal(err)
	}
	if _, err := callHTTPTool(t, url, "update_User", map[string]any{"id": id, "set": map[string]any{"age": 31}}); err != nil {
		t.Fatal(err)
	}
	if _, err := callHTTPTool(t, url, "delete_User", map[string]any{"id": id}); err != nil {
		t.Fatal(err)
	}
	if _, err := callHTTPTool(t, url, "get_User", map[string]any{"id": id}); err == nil {
		t.Fatal("get after delete succeeded")
	}
}
