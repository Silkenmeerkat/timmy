package providers

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/invopop/jsonschema"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

// unencodable has an Extras value encoding/json refuses to marshal.
func unencodable() *jsonschema.Schema {
	return &jsonschema.Schema{Type: "object", Extras: map[string]any{"x": make(chan int)}}
}

// notAnObject marshals to the JSON boolean `true`, not an object.
func notAnObject() *jsonschema.Schema { return &jsonschema.Schema{} }

func TestSchemaMapErrors(t *testing.T) {
	for name, s := range map[string]*jsonschema.Schema{"unencodable": unencodable(), "not an object": notAnObject()} {
		if _, err := schemaMap(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestProvidersRejectUnencodableSchemas(t *testing.T) {
	anth := newTestAnthropic(t, newAnthropicServer(t, reply{200, "{}"}))
	oa := newTestOpenAI(t, newOpenAIServer(t, reply{200, "{}"}), true)
	bad := notAnObject()
	for name, mutate := range map[string]func(r *Request){
		"output schema": func(r *Request) { r.Schema = bad },
		"tool schema":   func(r *Request) { r.Tools = []Tool{{Name: "t", Schema: bad}} },
	} {
		ar := baseRequest()
		mutate(&ar)
		if _, err := anth.Complete(context.Background(), ar); err == nil {
			t.Errorf("anthropic %s: accepted", name)
		}
		or := ollamaRequest()
		mutate(&or)
		if _, err := oa.Complete(context.Background(), or); err == nil {
			t.Errorf("openai %s: accepted", name)
		}
	}
}

type failingFS struct {
	fstest.MapFS
	failRead bool
}

func (f failingFS) Open(name string) (fs.File, error) {
	if f.failRead && name == "a.json" {
		return nil, errors.New("disk on fire")
	}
	return f.MapFS.Open(name)
}

func (f failingFS) ReadFile(name string) ([]byte, error) {
	if f.failRead && name == "a.json" {
		return nil, errors.New("disk on fire")
	}
	return f.MapFS.ReadFile(name)
}

func TestNewFakeFilesystemErrors(t *testing.T) {
	fsys := failingFS{MapFS: fstest.MapFS{"a.json": {Data: []byte(`{}`)}}, failRead: true}
	if _, err := NewFake(fsys); err == nil {
		t.Error("unreadable fixture accepted")
	}
	missing, err := fs.Sub(fstest.MapFS{"d/x.json": {Data: []byte(`{}`)}}, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewFake(missing); err == nil {
		t.Error("missing root accepted")
	}
}

func TestNewSharesOneProviderPerPrefix(t *testing.T) {
	cfg := config.LLM{Models: []string{"anthropic/a", "anthropic/b"}}
	if _, _, err := New(Options{LLM: cfg, Getenv: env(map[string]string{"ANTHROPIC_API_KEY": "k"})}); err != nil {
		t.Fatal(err)
	}
}
