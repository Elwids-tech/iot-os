// Package api is the response layer: the parts of an answer that every operation
// shares with the PHP application and that a client can see (spec 041, research R11).
// Each is compared with what the PHP application answers, recorded by
// tooling/api-go/record-examples.php.
package api

import (
	"fmt"
	"net/http"
	"time"

	"go.laravel.com/web"
)

// Time writes a time as the PHP application's `toIso8601String()` does: to the second,
// in UTC, with the offset spelled out (`2026-01-05T08:30:00+00:00`).
func Time(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05+00:00")
}

// TimeOrNull is Time for a column that may be empty.
func TimeOrNull(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := Time(*at)

	return &text
}

// Message answers with a status and the one-line body the PHP application gives for
// it: `{"message": "..."}`.
func Message(status int, message string) *web.Response {
	return web.JSON(map[string]string{"message": message}).WithStatus(status)
}

// Unauthenticated is the answer to a request that needs a signed-in person.
func Unauthenticated() *web.Response {
	return Message(http.StatusUnauthorized, "Unauthenticated.")
}

// ServerError is the answer to a failure the client is told nothing about.
func ServerError() *web.Response {
	return Message(http.StatusInternalServerError, "Server Error")
}

// Invalid collects what is wrong with a request's input, field by field in the order
// the rules ran, and answers as Laravel's validator does.
type Invalid struct {
	fields   []string
	messages map[string][]string
}

// Add records one message for a field.
func (v *Invalid) Add(field, message string) {
	if v.messages == nil {
		v.messages = map[string][]string{}
	}
	if _, seen := v.messages[field]; !seen {
		v.fields = append(v.fields, field)
	}
	v.messages[field] = append(v.messages[field], message)
}

// Any reports whether anything was recorded.
func (v *Invalid) Any() bool { return len(v.fields) > 0 }

// Response is the 422: the first message, how many more there are, and all of them
// by field.
func (v *Invalid) Response() *web.Response {
	total := 0
	for _, messages := range v.messages {
		total += len(messages)
	}
	message := v.messages[v.fields[0]][0]
	switch more := total - 1; {
	case more == 1:
		message += " (and 1 more error)"
	case more > 1:
		message += fmt.Sprintf(" (and %d more errors)", more)
	}

	return web.JSON(struct {
		Message string              `json:"message"`
		Errors  map[string][]string `json:"errors"`
	}{message, v.messages}).WithStatus(http.StatusUnprocessableEntity)
}

// Refused is a 422 with one message on one field.
func Refused(field, message string) *web.Response {
	invalid := &Invalid{}
	invalid.Add(field, message)

	return invalid.Response()
}
