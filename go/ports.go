package storemcp

import (
	"context"

	gostore "github.com/coenddt/go-store"
)

// Store is the data surface used by generated MCP tools.
type Store interface {
	ListSchemas() ([]string, error)
	SchemaDefinition(name string) (map[string]any, error)
	Query(ctx context.Context, gql string, params map[string]any, actx *gostore.Context) ([]map[string]any, error)
	QueryOne(ctx context.Context, gql string, params map[string]any, actx *gostore.Context) (map[string]any, error)
	Insert(ctx context.Context, schema string, data map[string]any, actx *gostore.Context) (map[string]any, error)
	Update(ctx context.Context, schema string, condition, data map[string]any, actx *gostore.Context) (map[string]any, error)
	Remove(ctx context.Context, schema string, condition map[string]any, actx *gostore.Context) (map[string]any, error)
}

// Describer is the AI-facing schema projection port. go-store does not yet
// implement it; hosts may inject a compatible implementation explicitly.
type Describer interface {
	DescribeForAI(actx *gostore.Context) (any, error)
}

// AskResult contains the data and execution trace returned by host ask().
type AskResult struct {
	Data     any `json:"data"`
	Attempts any `json:"attempts"`
	Events   any `json:"events"`
}

// Asker is the natural-language query port. It must never retry or mask errors
// inside this adapter; the host owns the ask orchestration.
type Asker interface {
	Ask(ctx context.Context, question string, actx *gostore.Context) (AskResult, error)
}

// Text2Query runs fn inside the host's untrusted-GQL sandbox profile.
type Text2Query func(ctx context.Context, fn func(context.Context) error) error

type askContextKey struct{}

// WithAskContext binds the trusted per-request ask identity. HTTP adapters use
// this after authenticating headers; tool arguments can never set this value.
func WithAskContext(ctx context.Context, actx *gostore.Context) context.Context {
	return context.WithValue(ctx, askContextKey{}, actx)
}

// AskContextFrom returns the request-scoped trusted identity, if present.
func AskContextFrom(ctx context.Context) (*gostore.Context, bool) {
	actx, ok := ctx.Value(askContextKey{}).(*gostore.Context)
	return actx, ok && actx != nil
}

// Options controls the MCP surface and trusted request identity.
type Options struct {
	Name            string
	Version         string
	Resources       []string
	ContextProvider func(context.Context, map[string]any) (*gostore.Context, error)
	Text2Query      Text2Query
	Describer       Describer
	Asker           Asker
	AskContext      *gostore.Context
	EnableAsk       bool
}

func (o Options) withDefaults() Options {
	if o.Name == "" {
		o.Name = "store-mcp"
	}
	if o.Version == "" {
		o.Version = "0.1.0"
	}
	return o
}

// Tool is the MCP tool descriptor.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// CallRequest is transport-independent tools/call parameters.
type CallRequest struct {
	Name      string
	Arguments map[string]any
	Meta      map[string]any
}

// ContentItem is one text content block.
type ContentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// CallResult is the MCP tools/call result.
type CallResult struct {
	Content []ContentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}
