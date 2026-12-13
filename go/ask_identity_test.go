package storemcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gostore "github.com/coenddt/go-store"
)

type identityAsker struct{ got *gostore.Context }

func (a *identityAsker) Ask(_ context.Context, _ string, actx *gostore.Context) (AskResult, error) {
	a.got = actx
	return AskResult{Data: []map[string]any{}}, nil
}

func TestHTTPAskUsesTrustedRequestIdentityNotArguments(t *testing.T) {
	asker := &identityAsker{}
	server, err := NewServer(&fakeStore{}, Options{
		EnableAsk: true, Asker: asker, AskContext: &gostore.Context{UserID: "startup"},
		ContextProvider: func(ctx context.Context, _ map[string]any) (*gostore.Context, error) {
			if actx, ok := AskContextFrom(ctx); ok {
				return actx, nil
			}
			return &gostore.Context{UserID: "startup"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHTTPHandler(server, HTTPOptions{
		ContextFromHTTP: func(r *http.Request) (*gostore.Context, error) {
			return &gostore.Context{UserID: r.Header.Get("X-HTTP-User")}, nil
		},
	})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ask","arguments":{"question":"列出用户","userId":"attacker"}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("content-type", "application/json")
	req.Header.Set("X-HTTP-User", "alice")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || asker.got == nil || asker.got.UserID != "alice" {
		t.Fatalf("code=%d body=%s actx=%+v", rec.Code, rec.Body.String(), asker.got)
	}
}
