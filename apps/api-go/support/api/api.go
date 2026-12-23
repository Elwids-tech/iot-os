// Package api is the response layer: the parts of an answer that every operation
// shares with the PHP application and that a client can see (spec 041, research R11).
// Each is compared with what the PHP application answered
// before it was removed (ADR-065; docs/dev/testing.md).
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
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

// Stamp writes a time as the PHP application's models do in JSON (Carbon's `toJSON()`):
// in UTC to the microsecond (`2026-01-05T08:30:00.000000Z`).
func Stamp(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// StampOrNull is Stamp for a column that may be empty.
func StampOrNull(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := Stamp(*at)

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
	// Laravel's MessageBag keeps a message once per field: two rules that say the
	// same thing (`levels.*` and `levels.info` both `boolean`) give one line.
	if slices.Contains(v.messages[field], message) {
		return
	}
	v.messages[field] = append(v.messages[field], message)
}

// Any reports whether anything was recorded.
func (v *Invalid) Any() bool { return len(v.fields) > 0 }

// Fields are the fields with messages, in the order the rules ran.
func (v *Invalid) Fields() []string { return v.fields }

// Messages are the messages recorded for one field, in order.
func (v *Invalid) Messages(field string) []string { return v.messages[field] }

// First is the first message recorded.
func (v *Invalid) First() string { return v.messages[v.fields[0]][0] }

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
		Message string        `json:"message"`
		Errors  orderedErrors `json:"errors"`
	}{message, orderedErrors{v}}).WithStatus(http.StatusUnprocessableEntity)
}

// orderedErrors writes the messages by field in the order the rules ran, as Laravel's
// MessageBag keeps them: a map would come out in another order on each response.
type orderedErrors struct{ invalid *Invalid }

func (o orderedErrors) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, field := range o.invalid.fields {
		if i > 0 {
			out.WriteByte(',')
		}
		key, err := json.Marshal(field)
		if err != nil {
			return nil, err
		}
		messages, err := json.Marshal(o.invalid.messages[field])
		if err != nil {
			return nil, err
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(messages)
	}
	out.WriteByte('}')

	return out.Bytes(), nil
}

// Refused is a 422 with one message on one field.
func Refused(field, message string) *web.Response {
	invalid := &Invalid{}
	invalid.Add(field, message)

	return invalid.Response()
}

// RouteNotFound is the answer to a path no route has, in the PHP application's words.
func RouteNotFound(r *web.Request) *web.Response {
	return Message(http.StatusNotFound, "The route "+strings.TrimPrefix(r.URL.Path, "/")+" could not be found.")
}

// Bearer is Laravel's Request::bearerToken: what follows the last "Bearer " of an
// Authorization header, up to a comma.
func Bearer(header string) string {
	at := strings.LastIndex(strings.ToLower(header), "bearer ")
	if at < 0 {
		return ""
	}
	token, _, _ := strings.Cut(header[at+len("bearer "):], ",")

	return token
}
