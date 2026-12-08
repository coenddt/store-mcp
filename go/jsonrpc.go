package storemcp

import (
	"context"
	"encoding/json"
	"strings"
)

const protocolVersion = "2025-03-26"

// RPCRequest is one JSON-RPC 2.0 request.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is a JSON-RPC transport-level error.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// RPCResponse is one JSON-RPC response. ID mirrors the request verbatim.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Server dispatches MCP methods over JSON-RPC.
type Server struct {
	store   Store
	options Options
	surface *Surface
}

// NewServer builds and validates the tool surface. Text2Query is required only
// at query execution time so metadata-only deployments can still list tools;
// callers that expose query should configure it during assembly.
func NewServer(st Store, opts Options) (*Server, error) {
	opts = opts.withDefaults()
	surface, err := BuildSurface(st, opts)
	if err != nil {
		return nil, err
	}
	return &Server{store: st, options: opts, surface: surface}, nil
}

// Tools returns the generated descriptors.
func (s *Server) Tools() []Tool { return s.surface.Tools }

func validID(id json.RawMessage) bool {
	return len(id) > 0 && string(id) != "null"
}

func rpcError(id json.RawMessage, code int, message string) *RPCResponse {
	if !validID(id) {
		id = json.RawMessage("null")
	}
	return &RPCResponse{JSONRPC: "2.0", ID: id, Error: &RPCError{Code: code, Message: message}}
}

// HandleMessage processes one encoded JSON-RPC message. It returns nil for
// notifications, which must not receive a response.
func (s *Server) HandleMessage(ctx context.Context, raw []byte) ([]byte, error) {
	var req RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		response := rpcError(json.RawMessage("null"), -32700, "Parse error")
		return json.Marshal(response)
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		response := rpcError(req.ID, -32600, "Invalid Request")
		return json.Marshal(response)
	}
	notification := !validID(req.ID)
	if req.Method == "notifications/initialized" || strings.HasPrefix(req.Method, "notifications/") {
		return nil, nil
	}
	result, rpcErr := s.dispatch(ctx, req)
	if notification {
		return nil, nil
	}
	if rpcErr != nil {
		return json.Marshal(rpcError(req.ID, rpcErr.Code, rpcErr.Message))
	}
	response := RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
	return json.Marshal(response)
}

func (s *Server) dispatch(ctx context.Context, req RPCRequest) (any, *RPCError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": s.options.Name, "version": s.options.Version},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.surface.Tools}, nil
	case "tools/call":
		return s.callTool(ctx, req.Params), nil
	default:
		return nil, &RPCError{Code: -32601, Message: "Method not found: " + req.Method}
	}
}

func (s *Server) callTool(ctx context.Context, raw json.RawMessage) CallResult {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
		Meta      map[string]any `json:"_meta"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return errorContent(ErrorOf(invalidParam("params 必须是对象: %v", err)))
		}
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}
	call := &CallContext{Ctx: ctx, Meta: params.Meta}
	if s.options.ContextProvider != nil {
		actx, err := s.options.ContextProvider(ctx, params.Meta)
		if err != nil {
			return errorContent(ContextErrorOf(err))
		}
		call.Actx = actx
	}
	handler := s.surface.Handlers[params.Name]
	if handler == nil {
		return errorContent(ErrorOf(invalidParam("未知工具: %s", params.Name)))
	}
	data, err := handler(call, params.Arguments)
	if err != nil {
		return errorContent(ErrorOf(err))
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return errorContent(&SkinError{Code: "planError", Message: "工具结果序列化失败: " + err.Error()})
	}
	return CallResult{Content: []ContentItem{{Type: "text", Text: string(encoded)}}}
}

func errorContent(err *SkinError) CallResult {
	encoded, _ := json.Marshal(err)
	return CallResult{IsError: true, Content: []ContentItem{{Type: "text", Text: string(encoded)}}}
}
