package audit

import (
	"strings"
	"unicode"

	"app/support/php"
)

// Words for action codes (spec 024), as the PHP application's ActivityCatalogue gives
// them: a sentence that reads after the actor's name and before the subject's, and the
// subject's kind. Codes without an entry fall back to their prefix's kind and a
// readable form of the code.

// Summary is the sentence for an action and its details.
func Summary(action string, details *php.Object) string {
	if action == "device_profile.draft_changed" && details != nil {
		change, _ := details.Values["change"].(string)
		if words, known := draftChanges[change]; known {
			item := ""
			if text, isText := details.Values["item"].(string); isText {
				item = " “" + text + "”"
			}

			return words + item + " in device profile"
		}
	}
	if entry, known := activityActions[action]; known {
		return entry.summary
	}
	readable := strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(action)

	return strings.ToLower(strings.Join(strings.FieldsFunc(readable, squished), " "))
}

// squished are the characters Str::squish folds: whitespace and the invisible fillers.
func squished(r rune) bool {
	return unicode.IsSpace(r) || r == 0x3164 || r == 0x1160 || r == 0xFEFF
}

// Kind is the kind of subject an action is about, if any.
func Kind(action string) *string {
	if entry, known := activityActions[action]; known {
		return entry.kind
	}
	for _, prefix := range activityPrefixes {
		if strings.HasPrefix(action, prefix.prefix) {
			return prefix.kind
		}
	}

	return nil
}
