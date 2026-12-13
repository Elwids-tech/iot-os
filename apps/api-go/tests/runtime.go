package tests

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// RuntimeToken is the token tooling/api-go/record-examples.php gives the PHP
// application for the device runtime; the fake here expects the same.
const RuntimeToken = "recorded-runtime-token-0123456789"

// ManagerToken is the token it gives the adapter manager, which the same fake answers.
const ManagerToken = "recorded-manager-token-0123456789"

// BrokerAdminToken is broker-admin's token in tooling/api-go/record/firmware-kits.php.
const BrokerAdminToken = "recorded-broker-token-0123456789"

// Runtime is a fake device runtime. Before a recorded request is replayed it is told
// what the PHP application asked the runtime then, and what the runtime answered; it
// fails the test when this application asks something else, asks when PHP did not,
// or does not ask when PHP did.
type Runtime struct {
	URL string

	t        testing.TB
	mu       sync.Mutex
	name     string
	expected []RuntimeExchange
	asked    int
}

func newRuntime(t testing.TB) *Runtime {
	runtime := &Runtime{t: t}
	server := httptest.NewServer(http.HandlerFunc(runtime.serve))
	t.Cleanup(server.Close)
	runtime.URL = server.URL

	return runtime
}

// Expect sets what the next replayed example asks the runtime, in order; none when it
// asks nothing.
func (rt *Runtime) Expect(name string, exchanges []RuntimeExchange) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.name, rt.expected, rt.asked = name, exchanges, 0
}

// Done fails the test when the example asked the runtime and this application did not.
func (rt *Runtime) Done() {
	rt.t.Helper()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.asked < len(rt.expected) {
		missed := rt.expected[rt.asked].Request
		rt.t.Errorf("example %s: the PHP application asked the runtime %s %s; this application did not", rt.name, missed.Method, missed.Path)
	}
}

func (rt *Runtime) serve(w http.ResponseWriter, r *http.Request) {
	rt.mu.Lock()
	exchanges, name := rt.expected, rt.name
	// A client may try a dropped connection again: a request that repeats the refused
	// one before it is that request again, not the next one the PHP application asked.
	retry := false
	if previous := rt.asked - 1; previous >= 0 && previous < len(exchanges) && exchanges[previous].Response.Refuse &&
		r.Method == exchanges[previous].Request.Method && r.URL.Path == exchanges[previous].Request.Path &&
		(rt.asked >= len(exchanges) || r.URL.Path != exchanges[rt.asked].Request.Path) {
		retry = true
	}
	if !retry {
		rt.asked++
	}
	asked := rt.asked
	rt.mu.Unlock()

	// A runtime that cannot be reached refuses every try.
	var expected *RuntimeExchange
	switch {
	case asked <= len(exchanges):
		expected = &exchanges[asked-1]
	case len(exchanges) > 0 && exchanges[len(exchanges)-1].Response.Refuse:
		expected = &exchanges[len(exchanges)-1]
	}
	if expected == nil {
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
	if len(want.Body) > 0 && string(want.Body) != "null" {
		var got, sent any
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			rt.t.Errorf("example %s: sent the runtime a body that is not JSON: %s", name, body)
		}
		if err := json.Unmarshal(want.Body, &sent); err != nil {
			rt.t.Fatal(err)
		}
		for _, place := range want.Generated {
			if !generatedAt(got, place) {
				rt.t.Errorf("example %s: %s in what was sent the runtime is not a UUID: %s", name, place, body)
			}
			generatedAt(sent, place)
		}
		for _, place := range want.GeneratedWithin {
			if !generatedWithin(got, place) {
				rt.t.Errorf("example %s: %s in what was sent the runtime holds no UUID made while answering: %s", name, place, body)
			}
			generatedWithin(sent, place)
		}
		for _, place := range want.Moments {
			if !atMoment(got, place) {
				rt.t.Errorf("example %s: %s in what was sent the runtime is not a time: %s", name, place, body)
			}
			atMoment(sent, place)
		}
		for place, pattern := range want.Patterned {
			shape := regexp.MustCompile(pattern)
			matches := func(text string) (string, bool) { return "a secret shaped " + pattern, shape.MatchString(text) }
			if !placed(got, strings.Split(place, "."), matches) {
				rt.t.Errorf("example %s: %s in what was sent the runtime does not match %s: %s", name, place, pattern, body)
			}
			placed(sent, strings.Split(place, "."), matches)
		}
		for _, list := range want.Unordered {
			unordered(got, list)
			unordered(sent, list)
		}
		if !reflect.DeepEqual(got, sent) {
			rt.t.Errorf("example %s: sent the runtime %s, the PHP application sent %s", name, body, want.Body)
		}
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
	for name, value := range answer.Headers {
		w.Header().Set(name, value)
	}
	status := answer.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	w.Write([]byte(answer.Body))
}
