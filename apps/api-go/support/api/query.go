package api

import (
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/web"
)

// Input is a request's query as PHP reads it: a name ending in `[]` is a list, and
// every other name keeps its last value. Text is trimmed and empty text is nil, as the
// PHP application's TrimStrings and ConvertEmptyStringsToNull middleware leave it.
type Input map[string]any

// Query reads the request's query string.
func Query(r *web.Request) Input {
	input := Input{}
	for _, pair := range strings.Split(r.URL.RawQuery, "&") {
		if pair == "" {
			continue
		}
		name, raw, _ := strings.Cut(pair, "=")
		name, value := unescape(name), clean(unescape(raw))
		if open := strings.IndexByte(name, '['); open > 0 && strings.HasSuffix(name, "]") {
			name = name[:open]
			listed, _ := input[name].([]any)
			input[name] = append(listed, value)

			continue
		}
		input[name] = value
	}

	return input
}

func unescape(escaped string) string {
	plain, err := url.QueryUnescape(escaped)
	if err != nil {
		return escaped
	}

	return plain
}

func clean(value string) any {
	if value = strings.TrimSpace(value); value == "" {
		return nil
	}

	return value
}

var (
	uuidShape    = regexp.MustCompile(`^[\da-fA-F]{8}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{12}$`)
	integerShape = regexp.MustCompile(`^[+-]?(0|[1-9]\d*)$`)
)

// IsUUID is Laravel's `uuid` rule.
func IsUUID(value string) bool { return uuidShape.MatchString(value) }

// IsInteger is Laravel's `integer` rule for text: a whole number with no leading zero.
func IsInteger(value string) bool { return integerShape.MatchString(value) }
