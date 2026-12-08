package storemcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

type fixtureSurface struct {
	Models            []string `json:"models"`
	ExpectedToolNames []string `json:"expected_tool_names"`
	ExpectedCount     int      `json:"expected_count"`
	UserProjection    string   `json:"user_projection"`
	IDField           string   `json:"id_field"`
}

type fixtureFile struct {
	Surface fixtureSurface `json:"surface"`
	Archive struct {
		Input    []string `json:"input"`
		Expected []string `json:"expected"`
	} `json:"archive_filter"`
}

func loadFixture(t *testing.T) fixtureFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "conformance", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture fixtureFile
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func fixtureStore(t *testing.T) *fakeStore {
	t.Helper()
	st := newFakeStore()
	st.definitions["User"] = map[string]any{
		"name": "User", "description": "用户", "idField": "_id",
		"fields":   map[string]any{"name": map[string]any{}},
		"computes": map[string]any{"full": map[string]any{}},
	}
	st.definitions["Order"] = map[string]any{"name": "Order", "fields": map[string]any{"total": map[string]any{}}}
	st.definitions["OrderDeleted"] = map[string]any{"name": "OrderDeleted", "fields": map[string]any{}}
	st.definitions["SecretHidden"] = map[string]any{"name": "SecretHidden", "x-mcp": map[string]any{"hidden": true}}
	return st
}

func TestSurfaceMatchesConformance(t *testing.T) {
	fixture := loadFixture(t)
	st := fixtureStore(t)
	surface, err := BuildSurface(st, Options{Text2Query: passthroughProfile})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(surface.Tools))
	for _, tool := range surface.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	if len(names) != fixture.Surface.ExpectedCount {
		t.Fatalf("tool count = %d (%v), want %d", len(names), names, fixture.Surface.ExpectedCount)
	}
	for i, want := range fixture.Surface.ExpectedToolNames {
		if names[i] != want {
			t.Fatalf("tool names = %v, want %v", names, fixture.Surface.ExpectedToolNames)
		}
	}
	if got := SchemaProjection(st.definitions["User"]); got != fixture.Surface.UserProjection {
		t.Fatalf("projection = %q, want %q", got, fixture.Surface.UserProjection)
	}
}

func TestArchiveFilterFromFixture(t *testing.T) {
	fixture := loadFixture(t)
	got := FilterArchived(fixture.Archive.Input)
	if len(got) != len(fixture.Archive.Expected) {
		t.Fatalf("filter = %v, want %v", got, fixture.Archive.Expected)
	}
	for i := range got {
		if got[i] != fixture.Archive.Expected[i] {
			t.Fatalf("filter = %v, want %v", got, fixture.Archive.Expected)
		}
	}
}

func TestAskFailSecureAndConflict(t *testing.T) {
	st := fixtureStore(t)
	if _, err := BuildSurface(st, Options{EnableAsk: true}); err == nil {
		t.Fatal("ask without dependencies accepted")
	}
	_, err := BuildSurface(st, Options{Resources: []string{"User"}, Text2Query: passthroughProfile})
	if err != nil {
		t.Fatal(err)
	}
	// Force a genuine duplicate descriptor without relying on case-sensitive
	// model names: an explicit resource list may contain the same model twice.
	if _, err := BuildSurface(st, Options{Resources: []string{"User", "User"}, Text2Query: passthroughProfile}); err == nil {
		t.Fatal("tool name conflict accepted")
	}
}
