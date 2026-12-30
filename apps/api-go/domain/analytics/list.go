// Package analytics decides whose activity in the portal is recorded, checks it against the
// list of what may be recorded, and sends it to PostHog (spec 055, ADR-085). Nothing of it is
// kept in the platform. The operations that use it are in domain/authentication (a person's
// own choice) and domain/administration (an organization's choice, and taking activity in).
package analytics

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"app/support/php"
)

// listJSON is contracts/analytics/v1/activities.json, which a test keeps equal to it.
//
//go:embed activities.json
var listJSON []byte

// The kinds of detail. None is free text, so none can be sent.
const (
	kindID    = "id"
	kindCount = "count"
	kindFlag  = "flag"
	kindWord  = "word"
	kindWords = "words"
)

type detail struct {
	Kind  string   `json:"kind"`
	Words []string `json:"words"`
}

type activity struct {
	Module   string   `json:"module"`
	Requires []string `json:"requires"`
	MayHave  []string `json:"may_have"`
}

var list = func() (parsed struct {
	Limits struct {
		Count int `json:"count"`
		Words int `json:"words"`
	} `json:"limits"`
	Details    map[string]detail   `json:"details"`
	Activities map[string]activity `json:"activities"`
}) {
	if err := json.Unmarshal(listJSON, &parsed); err != nil {
		panic(err)
	}

	return parsed
}()

var anID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// checked is the module of an activity and its details as they are sent, or false when the
// activity is not on the list, lacks a detail it needs, or has one that is not allowed.
func checked(name string, given *php.Object) (module string, details map[string]any, allowed bool) {
	known, found := list.Activities[name]
	if !found {
		return "", nil, false
	}
	details = make(map[string]any, len(given.Keys))
	for _, key := range given.Keys {
		if !slices.Contains(known.Requires, key) && !slices.Contains(known.MayHave, key) {
			return "", nil, false
		}
		value, _ := given.Get(key)
		if details[key], allowed = list.Details[key].read(value); !allowed {
			return "", nil, false
		}
	}
	for _, key := range known.Requires {
		if _, has := details[key]; !has {
			return "", nil, false
		}
	}

	return known.Module, details, true
}

// read is the value as it is sent, or false when this detail cannot have it.
func (d detail) read(value php.Value) (any, bool) {
	switch d.Kind {
	case kindID:
		text, isText := value.(string)

		return strings.ToLower(text), isText && anID.MatchString(text)
	case kindCount:
		number, whole := value.(php.Int)

		return int64(number), whole && number >= 0 && int64(number) <= int64(list.Limits.Count)
	case kindFlag:
		flag, isFlag := value.(bool)

		return flag, isFlag
	case kindWord:
		word, isText := value.(string)

		return word, isText && slices.Contains(d.Words, word)
	case kindWords:
		given, isList := value.(php.List)
		if !isList || len(given) > list.Limits.Words {
			return nil, false
		}
		words := make([]string, 0, len(given))
		for _, item := range given {
			word, isText := item.(string)
			if !isText || !slices.Contains(d.Words, word) || slices.Contains(words, word) {
				return nil, false
			}
			words = append(words, word)
		}

		return words, true
	}

	return nil, false
}
