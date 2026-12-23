package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.laravel.com/web"

	ported "app/conformance"
	"app/internal/buildinfo"
	"app/support/conformance"
)

// Every response a test receives for an operation this build serves is checked
// against the public contract, and written down (spec 041, FR-007,
// specs/041-laravel-go-api/contracts/conformance.md).
//
// The check is a middleware around the whole application, so no test can forget it
// and no client method can go round it. A violation fails the test. The record, one
// line per response in storage/conformance/<package>.jsonl, is what the progress
// check (tooling/api-conformance.mjs) counts as evidence.
//
// Only operations on the committed gate list are checked: a test that opens something
// by swapping the list is testing the gate, not porting an operation.

// Record is one line of the record.
type Record struct {
	Test      string `json:"test"`
	Operation string `json:"operation,omitempty"`
	// Kind is "contract" for an operation of the contract and "unlisted" for a route
	// outside it, which has no schema to check.
	Kind   string `json:"kind,omitempty"`
	Status int    `json:"status,omitempty"`
	// Result is "validated", "violation", or "unchecked" for a route outside the
	// contract; "refused" for the not-available response from an open operation that
	// met a part it cannot serve yet; "matched" for an answer equal to a recorded PHP
	// example, named in Detail; "server_error" for a 500 the test expected; "address"
	// for the answer of a portal address that serves nothing or lacks the page. A line
	// without an operation closes a test: Failed says how it ended.
	Result string `json:"result,omitempty"`
	Detail string `json:"detail,omitempty"`
	Failed *bool  `json:"failed,omitempty"`
}

// checker is the middleware for one test.
type checker struct {
	t testing.TB
	// list replaces the committed gate list, and silent keeps the record clean, for a
	// probe (tests.NewProbe).
	list   *ported.List
	silent bool

	mu         sync.Mutex
	expected   bool
	failure    bool
	violations []Record
}

var checkers sync.Map // testing.TB -> *checker

// ExpectViolations makes contract violations in this test a result instead of a
// failure, for the tests that prove the check bites. It returns what was found so far
// each time it is called.
func ExpectViolations(t testing.TB) []Record {
	t.Helper()
	found, ok := checkers.Load(t)
	if !ok {
		t.Fatal("ExpectViolations needs a client from tests.New first")
	}
	c := found.(*checker)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expected = true

	return append([]Record(nil), c.violations...)
}

// ExpectServerError lets this test receive a 500, which no operation's contract
// lists: the PHP application fails in a few places a client can reach, and this
// application answers the same there until the PHP application answers better.
func ExpectServerError(t testing.TB) {
	t.Helper()
	found, ok := checkers.Load(t)
	if !ok {
		t.Fatal("ExpectServerError needs a client from tests.New first")
	}
	c := found.(*checker)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failure = true
}

func newChecker(t testing.TB) *checker {
	c := &checker{t: t}
	checkers.Store(t, c)
	t.Cleanup(func() {
		checkers.Delete(t)
		if failed := t.Failed(); !c.silent {
			write(Record{Test: t.Name(), Failed: &failed})
		}
	})

	return c
}

func (c *checker) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)

	id, known := conformance.Operation(r.Method, r.URL.Path)
	if !known {
		return res
	}
	list := ported.Load()
	if c.list != nil {
		list = *c.list
	}
	entry, listed := list.Operations[id]
	if !listed {
		return res
	}
	status := res.Status
	if status == 0 {
		status = http.StatusOK
	}
	record := Record{Test: c.t.Name(), Operation: id, Status: status}

	operation, inContract := contract().operations[id]
	switch {
	case !inContract && !refused(res):
		record.Kind, record.Result = "unlisted", "unchecked"
	case inContract && operation.hash != entry.Contract:
		// Behind: the gate has already refused it, and there is nothing to learn.
		return res
	case status == http.StatusInternalServerError && c.expectsFailure():
		record.Kind, record.Result = "contract", "server_error"
	case refused(res):
		// A part of the operation this build does not serve yet: the not-available
		// response, which is no answer of the contract's and no violation of it.
		record.Kind, record.Result = "contract", "refused"
		if !inContract {
			record.Kind = "unlisted"
		}
	case addressed(r, res):
		// The answer of the address the request came from (spec 036), given before any
		// operation is reached: no operation's contract lists it.
		record.Kind, record.Result = "contract", "address"
	default:
		record.Kind = "contract"
		if r.Method == http.MethodHead {
			// The body of a HEAD response is dropped; its GET is what the contract describes.
			return res
		}
		if detail := operation.check(status, res.Header.Get("Content-Type"), res.Body); detail != "" {
			record.Result, record.Detail = "violation", detail
		} else {
			record.Result = "validated"
		}
	}
	if !c.silent {
		write(record)
	}

	if record.Result == "violation" {
		c.mu.Lock()
		c.violations = append(c.violations, record)
		expected := c.expected
		c.mu.Unlock()
		if !expected {
			c.t.Errorf("%s %s (%s) answered %d against the contract: %s\n%s", r.Method, r.URL.Path, id, status, record.Detail, res.Body)
		}
	}

	return res
}

// addressed reports whether the response is a portal address's own: a host that
// serves nothing (421), or a page the address does not have, which the PHP application
// answers with a bare 404.
func addressed(r *web.Request, res *web.Response) bool {
	switch res.Status {
	case http.StatusMisdirectedRequest:
		return true
	case http.StatusNotFound:
		return (r.Header.Get("X-Portal-Address") != "" || r.Header.Get("Origin") != "") && strings.TrimSpace(string(res.Body)) == `{"message":""}`
	}

	return false
}

func (c *checker) expectsFailure() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.failure
}

// refused reports whether a response is the not-available response.
func refused(res *web.Response) bool {
	if res.Status != http.StatusNotImplemented {
		return false
	}
	var body conformance.NotAvailable

	return json.Unmarshal(res.Body, &body) == nil && body.Code == "not_available_in_this_build"
}

// The record: one file per test package, started again by each run.

var record struct {
	sync.Mutex
	file *os.File
	err  error
}

func write(line Record) {
	record.Lock()
	defer record.Unlock()

	if record.file == nil && record.err == nil {
		folder, err := os.Getwd()
		if err == nil {
			directory := filepath.Join(Root(), "apps", "api-go", "storage", "conformance")
			if err = os.MkdirAll(directory, 0o755); err == nil {
				record.file, err = os.Create(filepath.Join(directory, filepath.Base(folder)+os.Getenv(Part)+".jsonl"))
			}
		}
		record.err = err
	}
	if record.err != nil {
		return
	}
	encoded, err := json.Marshal(line)
	if err == nil {
		_, err = record.file.Write(append(encoded, '\n'))
	}
	record.err = err
}

// RecordError is why the record could not be written, if it could not.
func RecordError() error {
	record.Lock()
	defer record.Unlock()

	return record.err
}

// The contract, as far as checking a response needs it.

type document struct {
	operations map[string]*described
}

type described struct {
	hash string
	// responses maps a documented status to where its JSON schema is in the document
	// ("" when the status is documented without a JSON body).
	responses map[int]string
	// others are the statuses documented with media types besides JSON, such as a
	// download that is the file as it was given.
	others map[int]bool

	mu       sync.Mutex
	compiled map[int]*jsonschema.Schema
}

var contract = sync.OnceValue(func() *document {
	path := filepath.Join(Root(), "contracts", "openapi", "openapi.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var parsed struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Responses map[string]response `json:"responses"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		panic(err)
	}
	hashes := map[string]string{}
	for _, operation := range buildinfo.Load().Operations {
		hashes[operation.ID] = operation.Hash
	}

	doc := &document{operations: map[string]*described{}}
	for route, item := range parsed.Paths {
		for method, encoded := range item {
			var operation struct {
				ID        string              `json:"operationId"`
				Responses map[string]response `json:"responses"`
			}
			if json.Unmarshal(encoded, &operation) != nil || operation.ID == "" {
				continue // `parameters` and the like
			}
			d := &described{hash: hashes[operation.ID], responses: map[int]string{}, others: map[int]bool{}, compiled: map[int]*jsonschema.Schema{}}
			for code, res := range operation.Responses {
				status, err := strconv.Atoi(code)
				if err != nil {
					continue
				}
				at := "/paths/" + escape(route) + "/" + method + "/responses/" + code
				if name, ok := strings.CutPrefix(res.Ref, "#/components/responses/"); ok {
					res, at = parsed.Components.Responses[name], "/components/responses/"+escape(name)
				}
				d.responses[status] = ""
				for mediaType := range res.Content {
					if mediaType == "application/json" {
						d.responses[status] = at + "/content/application~1json/schema"
					} else {
						d.others[status] = true
					}
				}
			}
			doc.operations[operation.ID] = d
		}
	}

	return doc
})

type response struct {
	Ref     string `json:"$ref"`
	Content map[string]struct {
		Schema json.RawMessage `json:"schema"`
	} `json:"content"`
}

func escape(token string) string {
	return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1")
}

var compiler = sync.OnceValue(func() *jsonschema.Compiler { return jsonschema.NewCompiler() })

// check returns "" when the response is one the contract describes, and what is wrong
// otherwise.
func (d *described) check(status int, contentType string, body []byte) string {
	pointer, documented := d.responses[status]
	if !documented {
		return fmt.Sprintf("the contract does not list status %d for this operation", status)
	}
	if pointer == "" {
		return ""
	}
	if !strings.HasPrefix(contentType, "application/json") {
		if d.others[status] {
			return ""
		}

		return fmt.Sprintf("the contract describes a JSON body for status %d and the response is %q", status, contentType)
	}

	d.mu.Lock()
	schema := d.compiled[status]
	if schema == nil {
		location := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(Root(), "contracts", "openapi", "openapi.json"))}
		var err error
		if schema, err = compiler().Compile(location.String() + "#" + pointer); err != nil {
			d.mu.Unlock()

			return "the contract's schema does not compile: " + err.Error()
		}
		d.compiled[status] = schema
	}
	d.mu.Unlock()

	value, err := jsonschema.UnmarshalJSON(strings.NewReader(string(body)))
	if err != nil {
		return "the body is not JSON: " + err.Error()
	}
	if err := schema.Validate(value); err != nil {
		return err.Error()
	}

	return ""
}
