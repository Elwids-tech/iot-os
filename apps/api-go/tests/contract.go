package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var schemas sync.Map

// InternalSchema compiles a schema under contracts/internal, such as
// "build/api.build.v1.schema.json".
func InternalSchema(t testing.TB, relative string) *jsonschema.Schema {
	t.Helper()

	return SharedSchema(t, "internal/"+relative)
}

// SharedSchema compiles a schema under contracts, with the ones it names.
func SharedSchema(t testing.TB, relative string) *jsonschema.Schema {
	t.Helper()

	path := filepath.Join(Root(), "contracts", filepath.FromSlash(relative))
	if cached, ok := schemas.Load(path); ok {
		return cached.(*jsonschema.Schema)
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(contracts{})
	schema, err := compiler.Compile("file://" + filepath.ToSlash(path))
	if err != nil {
		t.Fatalf("compiling %s: %v", relative, err)
	}
	schemas.Store(path, schema)

	return schema
}

// contracts loads a schema another one names by its $id, which is an address no server
// answers, from the folder it stands for.
type contracts struct{ jsonschema.FileLoader }

func (l contracts) Load(url string) (any, error) {
	if path, ok := strings.CutPrefix(url, "https://iot-os.local/contracts/"); ok {
		url = "file://" + filepath.ToSlash(filepath.Join(Root(), "contracts", path))
	}

	return l.FileLoader.Load(url)
}

// AssertConforms fails the test unless the JSON text validates against the schema.
func AssertConforms(t testing.TB, schema *jsonschema.Schema, body string) {
	t.Helper()

	value, err := jsonschema.UnmarshalJSON(strings.NewReader(body))
	if err != nil {
		t.Fatalf("the body is not JSON: %v\n%s", err, body)
	}
	if err := schema.Validate(value); err != nil {
		t.Fatalf("the body does not conform: %v\n%s", err, body)
	}
}

// Case is one entry of a contract's cases file.
type Case struct {
	Description string          `json:"description"`
	Valid       bool            `json:"valid"`
	Data        json.RawMessage `json:"data"`
}

// AssertCases checks a contract's cases file against its schema: every valid case
// validates and every invalid one is refused.
func AssertCases(t *testing.T, schemaFile, casesFile string) {
	t.Helper()

	schema := InternalSchema(t, schemaFile)
	raw, err := os.ReadFile(filepath.Join(Root(), "contracts", "internal", filepath.FromSlash(casesFile)))
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatalf("%s holds no case", casesFile)
	}
	for _, c := range cases {
		t.Run(c.Description, func(t *testing.T) {
			value, err := jsonschema.UnmarshalJSON(strings.NewReader(string(c.Data)))
			if err != nil {
				t.Fatal(err)
			}
			err = schema.Validate(value)
			if c.Valid && err != nil {
				t.Fatalf("a valid case is refused: %v", err)
			}
			if !c.Valid && err == nil {
				t.Fatal("an invalid case is accepted")
			}
		})
	}
}
