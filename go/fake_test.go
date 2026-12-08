package storemcp

import (
	"context"
	"sync"

	gostore "github.com/coenddt/go-store"
)

type callRecord struct {
	op        string
	name      string
	gql       string
	params    map[string]any
	condition map[string]any
	data      map[string]any
	actx      *gostore.Context
}

type fakeStore struct {
	mu          sync.Mutex
	definitions map[string]map[string]any
	calls       []callRecord
	one         map[string]any
	list        []map[string]any
	result      map[string]any
	errs        map[string]error
}

func newFakeStore() *fakeStore {
	return &fakeStore{definitions: map[string]map[string]any{}, result: map[string]any{"ok": true}, errs: map[string]error{}}
}

func (f *fakeStore) ListSchemas() ([]string, error) {
	names := make([]string, 0, len(f.definitions))
	for name := range f.definitions {
		names = append(names, name)
	}
	return names, nil
}

func (f *fakeStore) SchemaDefinition(name string) (map[string]any, error) {
	defn, ok := f.definitions[name]
	if !ok {
		return nil, &SkinError{Code: "NOT_FOUND", Message: "missing schema"}
	}
	return defn, nil
}

func (f *fakeStore) add(call callRecord) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeStore) Query(_ context.Context, gql string, params map[string]any, actx *gostore.Context) ([]map[string]any, error) {
	f.add(callRecord{op: "query", gql: gql, params: params, actx: actx})
	return f.list, f.errs["query"]
}

func (f *fakeStore) QueryOne(_ context.Context, gql string, params map[string]any, actx *gostore.Context) (map[string]any, error) {
	f.add(callRecord{op: "queryOne", gql: gql, params: params, actx: actx})
	return f.one, f.errs["queryOne"]
}

func (f *fakeStore) Insert(_ context.Context, name string, data map[string]any, actx *gostore.Context) (map[string]any, error) {
	f.add(callRecord{op: "insert", name: name, data: data, actx: actx})
	return f.result, f.errs["insert"]
}

func (f *fakeStore) Update(_ context.Context, name string, condition, data map[string]any, actx *gostore.Context) (map[string]any, error) {
	f.add(callRecord{op: "update", name: name, condition: condition, data: data, actx: actx})
	return f.result, f.errs["update"]
}

func (f *fakeStore) Remove(_ context.Context, name string, condition map[string]any, actx *gostore.Context) (map[string]any, error) {
	f.add(callRecord{op: "remove", name: name, condition: condition, actx: actx})
	return f.result, f.errs["remove"]
}

func (f *fakeStore) last() callRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func passthroughProfile(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}
