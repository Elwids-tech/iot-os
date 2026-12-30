package platformsettings

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/support/php"
	"app/support/rules"
)

// The forms a sent value may have. Text arrives trimmed, and blank text as null.

const (
	longestName      = 60
	longestAddress   = 2000
	mostReturnPrefix = 50
)

func trueOrFalse(sent any) (any, string) {
	if value, is := sent.(bool); is {
		return value, ""
	}

	return nil, "The value field must be true or false."
}

// platformName is what the product is called: a line of text.
func platformName(sent any) (any, string) {
	name, is := sent.(string)
	if !is || utf8.RuneCountInString(name) > longestName || strings.ContainsFunc(name, unicode.IsControl) {
		return nil, "The name must be 1 to 60 characters on one line."
	}

	return name, ""
}

// webAddress is an https address, or empty for none.
func webAddress(sent any) (any, string) {
	if sent == nil {
		return "", ""
	}
	if address, is := sent.(string); is && address != "" {
		if parsed := addressOf(address); parsed != nil && parsed.Scheme == "https" {
			return address, ""
		}
	}

	return nil, "The address must start with https:// and be a full web address, or be empty."
}

// projects is the form of a PostHog project key, at most 100 characters. A personal key,
// which is a secret, begins otherwise.
var projects = regexp.MustCompile(`\Aphc_[A-Za-z0-9_]{1,96}\z`)

// projectKey is the key of the PostHog project activity is sent to, or empty for none.
func projectKey(sent any) (any, string) {
	if sent == nil {
		return "", ""
	}
	if key, is := sent.(string); is && projects.MatchString(key) {
		return key, ""
	}

	return nil, "The project key starts with phc_ and has only letters, numbers and _, or is empty. A key that starts with phx_ is a personal one, and must not be used here."
}

// region is where PostHog keeps the activity.
func region(sent any) (any, string) {
	if name, is := sent.(string); is && (name == "eu" || name == "us") {
		return name, ""
	}

	return nil, "The region must be eu or us."
}

// returnAddresses are the starts of the addresses an agent may return to, or `*` alone for
// any. Only this computer's own may be http: a code sent to another would cross the network
// in the clear.
func returnAddresses(sent any) (any, string) {
	const refused = "Give up to 50 web addresses that start with https://, or http://localhost for apps on a person's own computer, or only * for any."
	list, is := sent.(php.List)
	if !is || len(list) == 0 || len(list) > mostReturnPrefix {
		return nil, refused
	}
	prefixes := []string{}
	for _, each := range list {
		prefix, is := each.(string)
		if !is {
			return nil, refused
		}
		if prefix != "*" {
			parsed := addressOf(prefix)
			if parsed == nil || parsed.RawQuery != "" || strings.ContainsAny(prefix, "?#*") ||
				parsed.Scheme != "https" && !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, parsed.Hostname()) {
				return nil, refused
			}
		}
		if !slices.Contains(prefixes, prefix) {
			prefixes = append(prefixes, prefix)
		}
	}
	if len(prefixes) > 1 && slices.Contains(prefixes, "*") {
		return nil, refused
	}

	return prefixes, ""
}

// addressOf is a web address with a host and no user or password, or nil.
func addressOf(text string) *url.URL {
	parsed, err := url.Parse(text)
	if err != nil || parsed.Host == "" || parsed.User != nil || len(text) > longestAddress || !rules.IsURL(text, []string{"http", "https"}) {
		return nil
	}

	return parsed
}
