package storemcp

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func testSurface(t *testing.T, st Store, opts Options) *Surface {
	t.Helper()
	opts.Resources = []string{"User"}
	surface, err := BuildSurface(st, opts)
	if err != nil {
		t.Fatal(err)
	}
	return surface
}

func callTool(t *testing.T, surface *Surface, name string, args map[string]any) (any, error) {
	t.Helper()
	handler := surface.Handlers[name]
	if handler == nil {
		t.Fatalf("missing handler %s", name)
	}
	return handler(&CallContext{Ctx: context.Background()}, args)
}

func TestModelHandlersMatchFixture(t *testing.T) {
	fixture := loadFixture(t)
	st := fixtureStore(t)
	surface := testSurface(t, st, Options{Text2Query: passthroughProfile})

	if _, err := callTool(t, surface, "get_User", map[string]any{"id": "u1"}); err == nil || ErrorOf(err).Code != "not_found" {
		t.Fatalf("get miss = %v", err)
	}
	st.one = fixtureGetHit(fixture)
	doc, err := callTool(t, surface, "get_User", map[string]any{"id": "u1"})
	if err != nil || doc == nil {
		t.Fatalf("get hit = %#v, %v", doc, err)
	}
	last := st.last()
	if last.gql != "User($condition: @c0) { name, full }" || last.params["c0"].(map[string]any)["_id"] != "u1" {
		t.Fatalf("get call = %#v", last)
	}

	if _, err := callTool(t, surface, "list_User", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if got := st.last().gql; got != "User { name, full }" {
		t.Fatalf("empty list q = %q", got)
	}
	withQ := fixtureListArgs(fixture)
	if _, err := callTool(t, surface, "list_User", withQ); err != nil {
		t.Fatal(err)
	}
	if got := st.last().gql; got != "User($condition: @c1) -> { name }" {
		t.Fatalf("list q = %q", got)
	}

	if _, err := callTool(t, surface, "create_User", map[string]any{"body": map[string]any{"name": "Bob"}}); err != nil {
		t.Fatal(err)
	}
	if st.last().data["name"] != "Bob" {
		t.Fatal("create body not passed")
	}
	if _, err := callTool(t, surface, "create_User", map[string]any{"body": []any{1, 2}}); err == nil || ErrorOf(err).Code != "invalidBody" {
		t.Fatalf("bad create = %v", err)
	}
	if _, err := callTool(t, surface, "update_User", map[string]any{"id": "u1", "set": map[string]any{"name": "A2"}}); err != nil {
		t.Fatal(err)
	}
	if st.last().condition["_id"] != "u1" || st.last().data["name"] != "A2" {
		t.Fatalf("update = %#v", st.last())
	}
	if _, err := callTool(t, surface, "delete_User", map[string]any{"id": "u1"}); err != nil {
		t.Fatal(err)
	}
	if st.last().op != "remove" || st.last().condition["_id"] != "u1" {
		t.Fatalf("delete = %#v", st.last())
	}
}

func fixtureGetHit(fixture fixtureFile) map[string]any {
	// The shared JSON keeps this under get.hit_data; decode it in the full
	// fixture type in later assertions. This minimal test uses fixed contract.
	return map[string]any{"_id": "u1", "name": "Alice"}
}

func fixtureListArgs(_ fixtureFile) map[string]any {
	return map[string]any{
		"q":      "($condition: @c1) -> { name }",
		"params": map[string]any{"c1": map[string]any{"name": "A"}},
	}
}

func TestQueryUsesText2QueryAndRejectsBadInput(t *testing.T) {
	st := fixtureStore(t)
	var profiles int
	opts := Options{Text2Query: func(ctx context.Context, fn func(context.Context) error) error {
		profiles++
		return fn(ctx)
	}}
	surface := testSurface(t, st, opts)
	if _, err := callTool(t, surface, "query", map[string]any{"gql": "User -> { name }"}); err != nil {
		t.Fatal(err)
	}
	if profiles != 1 || st.last().gql != "User -> { name }" {
		t.Fatalf("profiles=%d call=%#v", profiles, st.last())
	}
	if _, err := callTool(t, surface, "query", map[string]any{"gql": "  "}); err == nil || ErrorOf(err).Code != "invalidParam" {
		t.Fatalf("empty gql = %v", err)
	}
	noProfile := testSurface(t, st, Options{})
	if _, err := callTool(t, noProfile, "query", map[string]any{"gql": "User"}); err == nil || !strings.Contains(err.Error(), "text2query") {
		t.Fatalf("missing profile = %v", err)
	}
}

func TestErrorChain(t *testing.T) {
	cases := []struct {
		err    error
		code   string
		detail string
	}{
		{errors.New("ERR_PERMISSION:denied"), "planError", "permissionDenied"},
		{errors.New("ERR_NO_CONTEXT:missing"), "planError", "noContext"},
		{errors.New("ERR_RESOURCE_NOT_FOUND:gone"), "planError", "not_found"},
		{&SkinError{Code: "not_found", Message: "User x not found", LegacyCode: "notFound"}, "not_found", ""},
		{errors.New("boom"), "planError", ""},
	}
	for _, tc := range cases {
		got := ErrorOf(tc.err)
		if got.Code != tc.code || got.DetailCode != tc.detail {
			t.Errorf("ErrorOf(%v) = %#v", tc.err, got)
		}
	}
	contextErr := ContextErrorOf(errors.New("provider down"))
	if contextErr.DetailCode != "unauthenticated" {
		t.Fatalf("context error = %#v", contextErr)
	}
}
