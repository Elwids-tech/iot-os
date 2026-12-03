// Package conformance holds the gate: which operations of the public contract this
// build serves, and the one answer everything else gets (spec 041, FR-004,
// specs/041-laravel-go-api/contracts/not-available.md).
package conformance

import (
	"net/http"
	"strings"
	"sync"

	"go.laravel.com/web"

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
// A path that matches no operation of the contract passes through, and gets the
// ordinary 404 unless the application has a route for it.
type Gate struct{}

func (Gate) Handle(r *web.Request, next web.Next) *web.Response {
	if id, known := Operation(r.Method, r.URL.Path); known && !Open(id) {
		return Refuse(id, NotPorted)
	}

	return next(r)
}

// Open reports whether this build serves an operation. Nothing is ported yet, so
// nothing is open; the gate list (conformance/ported.json) decides from Phase 2.
func Open(string) bool { return false }

// OpenCount is how many operations this build serves.
func OpenCount() int { return 0 }

// Operation finds the contract operation a request is for. A HEAD request is for the
// GET operation of its path, as the router answers it.
func Operation(method, path string) (id string, known bool) {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	segments := split(path)
	best, bestScore := "", -1
	for _, candidate := range index()[key{method, len(segments)}] {
		if score, ok := candidate.match(segments); ok && score > bestScore {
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

var index = sync.OnceValue(func() map[key][]pattern {
	patterns := map[key][]pattern{}
	for _, operation := range buildinfo.Load().Operations {
		parts := split(operation.Path)
		segments := make([]segment, len(parts))
		for i, part := range parts {
			segments[i] = parse(part)
		}
		k := key{operation.Method, len(parts)}
		patterns[k] = append(patterns[k], pattern{operation.ID, segments})
	}

	return patterns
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
