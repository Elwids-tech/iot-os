package tests

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
)

// RuntimeToken is the token tooling/api-go/record-examples.php gives the PHP
// application for the device runtime; the fake here expects the same.
const RuntimeToken = "recorded-runtime-token-0123456789"

// Runtime is a fake device runtime. Before a recorded request is replayed it is told
// what the PHP application asked the runtime then, and what the runtime answered; it
// fails the test when this application asks something else, asks when PHP did not,
// or does not ask when PHP did.
type Runtime struct {
	URL string

	t        testing.TB
	mu       sync.Mutex
	name     string
	expected *RuntimeExchange
	asked    int
}

func newRuntime(t testing.TB) *Runtime {
	runtime := &Runtime{t: t}
	server := httptest.NewServer(http.HandlerFunc(runtime.serve))
	t.Cleanup(server.Close)
	runtime.URL = server.URL

	return runtime
}

// Expect sets what the next replayed example asks the runtime; nil when it asks
// nothing.
func (rt *Runtime) Expect(name string, exchange *RuntimeExchange) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.name, rt.expected, rt.asked = name, exchange, 0
}

// Done fails the test when the example asked the runtime and this application did not.
func (rt *Runtime) Done() {
	rt.t.Helper()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.expected != nil && rt.asked == 0 {
		rt.t.Errorf("example %s: the PHP application asked the runtime %s %s; this application did not", rt.name, rt.expected.Request.Method, rt.expected.Request.Path)
	}
}

func (rt *Runtime) serve(w http.ResponseWriter, r *http.Request) {
	rt.mu.Lock()
	expected, name := rt.expected, rt.name
	rt.asked++
	asked := rt.asked
	rt.mu.Unlock()

	// A client may try a dropped connection again; a runtime that cannot be reached
	// refuses every try.
	if expected == nil || (asked > 1 && !expected.Response.Refuse) {
		rt.t.Errorf("example %s: this application asked the runtime %s %s, which the PHP application did not", name, r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)

		return
	}

	want := expected.Request
	if r.Method != want.Method || r.URL.Path != want.Path {
		rt.t.Errorf("example %s: asked the runtime %s %s, the PHP application asked %s %s", name, r.Method, r.URL.Path, want.Method, want.Path)
	}
	query := map[string]string{}
	for key, values := range r.URL.Query() {
		query[key] = values[len(values)-1]
	}
	if want.Query == nil {
		want.Query = map[string]string{}
	}
	if !reflect.DeepEqual(query, want.Query) {
		rt.t.Errorf("example %s: asked the runtime with %v, the PHP application with %v", name, query, want.Query)
	}
	for header, value := range want.Headers {
		if value != nil && r.Header.Get(header) != *value {
			rt.t.Errorf("example %s: sent the runtime %s %q, the PHP application sent %q", name, header, r.Header.Get(header), *value)
		}
	}

	answer := expected.Response
	if answer.Refuse {
		// A runtime that cannot be reached: the connection closes with no answer.
		if hijacker, ok := w.(http.Hijacker); ok {
			if conn, _, err := hijacker.Hijack(); err == nil {
				conn.Close()

				return
			}
		}
		rt.t.Fatal("the fake runtime could not drop the connection")
	}
	w.Header().Set("Content-Type", "application/json")
	status := answer.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	w.Write([]byte(answer.Body))
}
