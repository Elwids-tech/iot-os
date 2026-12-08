// Package input reads a request's fields as the PHP application's controllers see them,
// after Laravel's TrimStrings and ConvertEmptyStringsToNull middleware, and carries a
// refusal out of a transaction.
package input

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"go.laravel.com/web"

	"app/support/php"
)

// JSON is the request's JSON body as Laravel's middleware leaves it: text trimmed, blank
// text null, numbers whole or not as they were sent. A body that is not JSON, or not an
// array, gives no fields.
func JSON(r *web.Request) *php.Object {
	if !r.IsJSON() {
		return php.NewObject()
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || len(bytes.TrimSpace(body)) == 0 {
		return php.NewObject()
	}
	decoded, isJSON := php.Decode(body)
	if !isJSON {
		return php.NewObject()
	}
	fields, isArray := php.ObjectOf(Trimmed(decoded))
	if !isArray {
		return php.NewObject()
	}

	return fields
}

// Trimmed is TrimStrings and ConvertEmptyStringsToNull at any depth.
func Trimmed(value php.Value) php.Value {
	switch value := value.(type) {
	case string:
		if value = strings.Trim(value, " \t\n\r\x00\x0B"); value == "" {
			return nil
		}

		return value
	case php.List:
		for i, item := range value {
			value[i] = Trimmed(item)
		}
	case *php.Object:
		for key, item := range value.Values {
			value.Values[key] = Trimmed(item)
		}
	}

	return value
}

// Bool is PHP's `(bool)` of a value Laravel's `boolean` rule accepted: true, 1 and "1".
func Bool(value php.Value) bool {
	switch value := value.(type) {
	case bool:
		return value
	case php.Int:
		return value == 1
	case string:
		return value == "1"
	}

	return false
}

// answered is a refusal found inside a transaction: the transaction is rolled back and
// the response given as it is.
type answered struct{ res *web.Response }

func (a *answered) Error() string { return "refused" }

// Refuse ends a transaction with a response.
func Refuse(res *web.Response) error { return &answered{res} }

// AnswerOf is the response a refusal carries, or nil for any other error.
func AnswerOf(err error) *web.Response {
	var refusal *answered
	if errors.As(err, &refusal) {
		return refusal.res
	}

	return nil
}
