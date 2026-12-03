// Package conformance holds the gate: which operations of the public contract this
// build serves, and the one answer everything else gets (spec 041, FR-004,
// specs/041-laravel-go-api/contracts/not-available.md).
package conformance

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"go.laravel.com/web"

	ported "app/conformance"
	"app/internal/buildinfo"
)

// BuildHeader is on every response from a Go build.
const BuildHeader = "X-Api-Build"

const (
	// NotPorted is the reason for an operation nobody has ported yet.
	NotPorted = "not_ported"
	// Behind is the reason for an operation ported against an older contract.
	Behind = "behind"
)

// NotAvailable is the body of the not-available response (contract
// api.not-available.v1).
type NotAvailable struct {
	Message   string  `json:"message"`
	Code      string  `json:"code"`
	Operation *string `json:"operation"`
	Reason    string  `json:"reason"`
}

// Refuse answers for an operation, or a part of one, that this build cannot serve.
func Refuse(operation, reason string) *web.Response {
	return web.JSON(NotAvailable{
		Message:   "This operation is not available in this build of the API.",
		Code:      "not_available_in_this_build",
		Operation: &operation,
		Reason:    reason,
	}).WithStatus(http.StatusNotImplemented).WithHeader("Cache-Control", "no-store")
}

// Gate is the global middleware that answers closed operations before authentication,
// validation or rate limiting.
//
// A path that matches no operation of the contract and no route the PHP application
// serves outside it passes through, and gets the ordinary 404.
type Gate struct{}

func (Gate) Handle(r *web.Request, next web.Next) *web.Response {
	if id, known := Operation(r.Method, r.URL.Path); known {
		if state := StateOf(id); state != Open {
			return Refuse(id, string(state))
		}
	}

	return next(r)
}

// State is whether this build serves an operation.
type State string

const (
	// Open: on the gate list with the hash of the contract this build was made from.
	Open State = "open"
	// Closed for the reasons the not-available response gives.
	ClosedNotPorted State = NotPorted
	ClosedBehind    State = Behind
)

// StateOf says whether this build serves an operation, by operationId or by the id of
// a route outside the contract. Absent from the gate list it was never ported; there
// with another hash, its contract changed after it was ported.
func StateOf(id string) State {
	entry, listed := list.Load().Operations[id]
	if !listed {
		return ClosedNotPorted
	}
	if hash, known := hashes()[id]; !known || hash != entry.Contract {
		return ClosedBehind
	}

	return Open
}

// OpenCount is how many operations of the public contract this build serves. Routes
// outside the contract are not counted: the total it is reported beside is the
// contract's.
func OpenCount() int {
	open := 0
	for _, operation := range buildinfo.Load().Operations {
		if StateOf(operation.ID) == Open {
			open++
		}
	}

	return open
}

var list atomic.Pointer[ported.List]

func init() { UseList(nil) }

// UseList replaces the gate list, for tests; nil restores the committed one.
func UseList(with *ported.List) {
	if with == nil {
		committed := ported.Load()
		with = &committed
	}
	list.Store(with)
}

var hashes = sync.OnceValue(func() map[string]string {
	info := buildinfo.Load()
	out := make(map[string]string, len(info.Operations)+len(info.Unlisted))
	for _, operation := range info.Operations {
		out[operation.ID] = operation.Hash
	}
	for _, route := range info.Unlisted {
		out[route.ID] = route.Hash
	}

	return out
})

// Operation finds what a request is for: an operation of the contract, by its
// operationId, or a route the PHP application serves outside it, by its id. A HEAD
// request is for the GET of its path, as the router answers it.
func Operation(method, path string) (id string, known bool) {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	segments := split(path)
	best, bestScore := "", -1
	for _, candidate := range index().exact[key{method, len(segments)}] {
		if score, ok := candidate.match(segments); ok && score > bestScore {
			best, bestScore = candidate.id, score
		}
	}
	if bestScore >= 0 {
		return best, true
	}
	// A route whose last parameter takes the rest of the path.
	for _, candidate := range index().rest[method] {
		if len(segments) < len(candidate.segments) {
			continue
		}
		if score, ok := candidate.match(segments[:len(candidate.segments)]); ok && score > bestScore {
			best, bestScore = candidate.id, score
		}
	}

	return best, bestScore >= 0
}

type key struct {
	method   string
	segments int
}

type pattern struct {
	id       string
	segments []segment
}

// segment is one part of a contract path: a literal, or a parameter with an optional
// literal before and after it, as in `{invoice}.pdf`.
type segment struct {
	parameter      bool
	literal        string
	prefix, suffix string
}

func parse(text string) segment {
	open, close := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if open < 0 || close < open {
		return segment{literal: text}
	}

	return segment{parameter: true, prefix: text[:open], suffix: text[close+1:]}
}

// match reports whether the pattern fits and how specific it is: a literal segment
// wins over a parameter, and a parameter with a suffix over a bare one, as in the PHP
// application's router.
func (p pattern) match(segments []string) (score int, ok bool) {
	for i, want := range p.segments {
		got := segments[i]
		switch {
		case !want.parameter:
			if got != want.literal {
				return 0, false
			}
			score += 2
		case len(got) <= len(want.prefix)+len(want.suffix) ||
			!strings.HasPrefix(got, want.prefix) || !strings.HasSuffix(got, want.suffix):
			return 0, false
		case want.prefix != "" || want.suffix != "":
			score++
		}
	}

	return score, true
}

type table struct {
	// exact holds patterns by method and number of segments.
	exact map[key][]pattern
	// rest holds, by method, patterns whose last parameter takes the rest of the path.
	rest map[string][]pattern
}

var index = sync.OnceValue(func() table {
	t := table{exact: map[key][]pattern{}, rest: map[string][]pattern{}}
	add := func(id, method, path string, rest []string) {
		parts := split(path)
		segments := make([]segment, len(parts))
		for i, part := range parts {
			segments[i] = parse(part)
		}
		k := key{method, len(parts)}
		t.exact[k] = append(t.exact[k], pattern{id, segments})
		if last := parts[len(parts)-1]; len(last) > 2 && slices.Contains(rest, last[1:len(last)-1]) {
			t.rest[method] = append(t.rest[method], pattern{id, segments})
		}
	}
	info := buildinfo.Load()
	for _, operation := range info.Operations {
		add(operation.ID, operation.Method, operation.Path, nil)
	}
	for _, route := range info.Unlisted {
		for _, method := range route.Methods {
			add(route.ID, method, route.Path, route.Rest)
		}
	}

	return t
})

func split(path string) []string {
	return strings.Split(strings.Trim(path, "/"), "/")
}

// Mark is the outermost global middleware: it puts the build header on every
// response, including ones another middleware answers before the gate runs.
type Mark struct{}

func (Mark) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	res.Header.Set(BuildHeader, "go")

	return res
}
