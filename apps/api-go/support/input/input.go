// Package input reads a request's fields as the PHP application's controllers see them,
// after Laravel's TrimStrings and ConvertEmptyStringsToNull middleware, and carries a
// refusal out of a transaction.
package input

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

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
		if value = trimStrings(value); value == "" {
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

// trimStrings is TrimStrings::transform, Laravel's Str::trim: space at either end as
// PCRE's `\s` with `/u` reads it (PHP compiles it with UCP, so every Unicode space),
// PHP's trim() characters and Str::INVISIBLE_CHARACTERS; text that is not UTF-8 gets
// PHP's trim().
func trimStrings(value string) string {
	if !utf8.ValidString(value) {
		return strings.Trim(value, " \t\n\r\x00\x0B")
	}

	return strings.TrimFunc(value, func(c rune) bool {
		switch {
		case c == '\t', c == '\n', c == '\v', c == '\f', c == '\r', c == 0:
			return true
		case unicode.Is(unicode.Z, c):
			return true
		}

		return strings.ContainsRune(invisible, c)
	})
}

// invisible is Str::INVISIBLE_CHARACTERS.
const invisible = "\u0009\u0020\u00A0\u00AD\u034F\u061C\u115F\u1160\u17B4\u17B5\u180E\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007" +
	"\u2008\u2009\u200A\u200B\u200C\u200D\u200E\u200F\u202F\u205F\u2060\u2061\u2062\u2063\u2064\u2065\u206A\u206B\u206C\u206D\u206E" +
	"\u206F\u3000\u2800\u3164\uFEFF\uFFA0\U0001D159\U0001D173\U0001D174\U0001D175\U0001D176\U0001D177\U0001D178\U0001D179\U0001D17A\U000E0020"
