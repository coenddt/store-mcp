package storemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func newTestRPCServer(t *testing.T) (*Server, *fakeStore) {
	t.Helper()
	st := fixtureStore(t)
	server, err := NewServer(st, Options{Text2Query: passthroughProfile})
	if err != nil {
		t.Fatal(err)
	}
	return server, st
}

func doRPC(t *testing.T, server *Server, body string) RPCResponse {
	t.Helper()
	raw, err := server.HandleMessage(context.Background(), []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var response RPCResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatalf("response %s: %v", raw, err)
	}
	return response
}

type mcpNamedError struct{ name string }

func (e *mcpNamedError) Error() string     { return "host named failure" }
func (e *mcpNamedError) ErrorName() string { return e.name }

type mcpEventError struct{ eventType string }

func (e *mcpEventError) Error() string     { return "profile rejected" }
func (e *mcpEventError) EventType() string { return e.eventType }

func TestErrorOfAcceptsIndependentHostInterfaces(t *testing.T) {
	if got := ErrorOf(&mcpNamedError{name: "PermissionError"}); got.Code != "permissionDenied" {
		t.Fatalf("name-only permission=%+v", got)
	}
	if got := ErrorOf(&mcpNamedError{name: "AskExhausted"}); got.Code != "askExhausted" {
		t.Fatalf("name-only ask=%+v", got)
	}
	if got := ErrorOf(&mcpEventError{eventType: "profile_blocked"}); got.DetailCode != "profileBlocked" {
		t.Fatalf("event-only profile=%+v", got)
	}
	if got := ContextErrorOf(&mcpNamedError{name: "NoContextError"}); got.DetailCode != "unauthenticated" {
		t.Fatalf("provider no-context=%+v", got)
	}
	if got := ContextErrorOf(&mcpNamedError{name: "PermissionError"}); got.Code != "permissionDenied" && got.DetailCode != "permissionDenied" {
		t.Fatalf("provider permission=%+v", got)
	}
}

func TestInitializeListAndUnknownMethod(t *testing.T) {
	server, _ := newTestRPCServer(t)
	response := doRPC(t, server, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if response.Error != nil {
		t.Fatal(response.Error)
	}
	result := response.Result.(map[string]any)
	if result["protocolVersion"] != protocolVersion {
		t.Fatalf("initialize = %#v", result)
	}
	response = doRPC(t, server, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	list := response.Result.(map[string]any)["tools"].([]any)
	if len(list) != 12 {
		t.Fatalf("tools = %d", len(list))
	}
	response = doRPC(t, server, `{"jsonrpc":"2.0","id":3,"method":"nope"}`)
	if response.Error == nil || response.Error.Code != -32601 {
		t.Fatalf("unknown method = %#v", response.Error)
	}
}

func TestToolErrorIsContentNotRPCError(t *testing.T) {
	server, _ := newTestRPCServer(t)
	body := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_User","arguments":{"id":"missing"}}}`
	response := doRPC(t, server, body)
	if response.Error != nil {
		t.Fatalf("tool failure became RPC error: %#v", response.Error)
	}
	result := response.Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("result = %#v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)
	var payload map[string]any
	if err := json.Unmarshal([]byte(content["text"].(string)), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["code"] != "not_found" || payload["legacyCode"] != "notFound" {
		t.Fatalf("error payload = %#v", payload)
	}

	response = doRPC(t, server, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"no_such_tool","arguments":{}}}`)
	result = response.Result.(map[string]any)
	if result["isError"] != true {
		t.Fatalf("unknown tool result = %#v", result)
	}
}

func TestParseInvalidAndNotification(t *testing.T) {
	server, _ := newTestRPCServer(t)
	raw, _ := server.HandleMessage(context.Background(), []byte("{"))
	var response RPCResponse
	_ = json.Unmarshal(raw, &response)
	if response.Error == nil || response.Error.Code != -32700 {
		t.Fatalf("parse error = %#v", response.Error)
	}
	raw, _ = server.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if raw != nil {
		t.Fatalf("notification response = %s", raw)
	}
}

func TestHTTPToolsCallAndNotFoundPath(t *testing.T) {
	server, _ := newTestRPCServer(t)
	handler := NewHTTPHandler(server, HTTPOptions{})
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"result":{}`) {
		t.Fatalf("HTTP %d %s", recorder.Code, recorder.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/other", nil)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		// http.ServeMux returns its own 404 for unregistered paths.
		t.Fatalf("unknown path status = %d", recorder.Code)
	}
}

func TestStdioContentLengthFraming(t *testing.T) {
	server, _ := newTestRPCServer(t)
	body := `{"jsonrpc":"2.0","id":7,"method":"ping"}`
	input := bytes.NewBufferString("Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body)
	var output bytes.Buffer
	if err := server.ServeStdio(context.Background(), input, &output); err != nil {
		t.Fatal(err)
	}
	raw := output.String()
	if !strings.HasPrefix(raw, "Content-Length: ") || !strings.Contains(raw, "\r\n\r\n{") || strings.HasSuffix(raw, "\n") {
		t.Fatalf("framed output=%q", raw)
	}
	header, payload, ok := strings.Cut(raw, "\r\n\r\n")
	if !ok {
		t.Fatalf("missing header separator: %q", raw)
	}
	length, _ := strconv.Atoi(strings.TrimPrefix(header, "Content-Length: "))
	if length != len(payload) || !strings.Contains(payload, `"id":7`) {
		t.Fatalf("length=%d payload=%q", length, payload)
	}
}

func TestStdioLineDelimited(t *testing.T) {
	server, _ := newTestRPCServer(t)
	input := bytes.NewBufferString("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n")
	var output bytes.Buffer
	if err := server.ServeStdio(context.Background(), input, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"jsonrpc":"2.0"`) || !strings.HasSuffix(output.String(), "\n") {
		t.Fatalf("stdio output = %q", output.String())
	}
}
