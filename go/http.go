package storemcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	gostore "github.com/coenddt/go-store"
)

// HTTPOptions controls the stateless streamable HTTP endpoint and identity.
type HTTPOptions struct {
	Host     string
	Port     int
	Endpoint string
	// ContextFromHTTP authenticates headers and returns the trusted identity.
	// It is called before JSON-RPC dispatch; tool arguments cannot override it.
	ContextFromHTTP func(*http.Request) (*gostore.Context, error)
}

// HTTPHandle wraps an MCP Server with endpoint and body guards.
type HTTPHandle struct {
	server   *Server
	options  HTTPOptions
	http     *http.Server
	listener net.Listener
}

// NewHTTPHandler returns an http.Handler for /mcp by default.
func NewHTTPHandler(server *Server, opts HTTPOptions) http.Handler {
	if opts.Endpoint == "" {
		opts.Endpoint = "/mcp"
	}
	handle := &HTTPHandle{server: server, options: opts}
	mux := http.NewServeMux()
	mux.HandleFunc(opts.Endpoint, handle.handleMCP)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *HTTPHandle) handleMCP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.handlePost(w, r)
	case http.MethodGet, http.MethodDelete:
		// Stateless mode: no SSE session stream and no server-side session to delete.
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error": "methodNotAllowed", "message": "无状态 MCP endpoint 仅支持 POST",
		})
	default:
		w.Header().Set("Allow", http.MethodPost+", GET, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "methodNotAllowed"})
	}
}

func (h *HTTPHandle) handlePost(w http.ResponseWriter, r *http.Request) {
	if mediaType := r.Header.Get("content-type"); mediaType != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(mediaType)), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "unsupportedMediaType"})
		return
	}
	if accept := r.Header.Get("accept"); accept != "" && !strings.Contains(accept, "application/json") && !strings.Contains(accept, "*/*") {
		writeJSON(w, http.StatusNotAcceptable, map[string]any{"error": "notAcceptable", "message": "响应需要 application/json"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "httpError", "message": err.Error()})
		return
	}
	if len(body) >= 16<<20 {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "bodyTooLarge"})
		return
	}
	ctx := r.Context()
	if h.options.ContextFromHTTP != nil {
		identity, err := h.options.ContextFromHTTP(r)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated", "message": err.Error()})
			return
		}
		if identity != nil {
			ctx = WithAskContext(ctx, identity)
		}
	}
	if isBatch(body) {
		writeJSON(w, http.StatusBadRequest, rpcError(nil, -32600, "Invalid Request: batch not supported in stateless JSON-RPC mode"))
		return
	}
	response, err := h.server.HandleMessage(ctx, body)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "httpError", "message": err.Error()})
		return
	}
	if response == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	_, _ = w.Write(response)
}

func isBatch(raw []byte) bool {
	trimmed := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trimmed, "[")
}

// ServeHTTP starts listening and returns after the socket is bound. Port 0 is
// allowed for tests; a fixed occupied port fails without changing port.
func ServeHTTP(server *Server, opts HTTPOptions) (*HTTPHandle, error) {
	host := opts.Host
	if host == "" {
		host = "127.0.0.1"
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, opts.Port))
	if err != nil {
		return nil, err
	}
	if opts.Endpoint == "" {
		opts.Endpoint = "/mcp"
	}
	handle := &HTTPHandle{server: server, options: opts, listener: listener}
	mux := http.NewServeMux()
	mux.HandleFunc(opts.Endpoint, handle.handleMCP)
	handle.http = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = handle.http.Serve(listener) }()
	return handle, nil
}

// Addr returns the bound address.
func (h *HTTPHandle) Addr() string {
	if h.listener == nil {
		return ""
	}
	return h.listener.Addr().String()
}

// Close shuts down the HTTP server.
func (h *HTTPHandle) Close(ctx context.Context) error {
	if h.http == nil {
		return nil
	}
	return h.http.Shutdown(ctx)
}

// HTTPURL builds the full endpoint URL for tests and examples.
func (h *HTTPHandle) HTTPURL() string {
	return "http://" + h.Addr() + h.options.Endpoint
}

// IsMCPPath reports whether a request targets the configured endpoint.
func IsMCPPath(r *http.Request, endpoint string) bool {
	if endpoint == "" {
		endpoint = "/mcp"
	}
	return strings.TrimSuffix(r.URL.Path, "/") == strings.TrimSuffix(endpoint, "/")
}
