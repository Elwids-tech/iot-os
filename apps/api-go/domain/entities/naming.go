// Package entities is the organization's hierarchy (spec 009) as the PHP application's
// Entities domain keeps it: entity types and their rules, the tree of entities with its
// closure table, and their history (spec 041, T055).
package entities

import (
	"regexp"
	"strings"
)

// pathNameShape is PathNames::PATTERN.
// typeKeyShape is the shape of a type key.
var typeKeyShape = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

var pathNameShape = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// PathNameRule is PathNames::RULE.
const PathNameRule = "Path names are 1 to 64 letters, digits, dots, dashes or underscores, without spaces."

// validPathName is PathNames::valid.
func validPathName(pathName string) bool { return pathNameShape.MatchString(pathName) }

var notWord = regexp.MustCompile(`[^A-Za-z0-9]+`)

// SuggestPathName is PathNames::suggest: the name folded to ASCII, split on anything
// that is not a letter or digit, each word capitalized and joined, at most 64 long.
func SuggestPathName(name string) string {
	joined := ""
	for _, word := range notWord.Split(asciiOf(name), -1) {
		if word == "" {
			continue
		}
		joined += strings.ToUpper(word[:1]) + word[1:]
	}
	if len(joined) > 64 {
		joined = joined[:64]
	}

	return joined
}

// folded are the letters Str::ascii spells in plain ASCII, for the Latin alphabets.
var folded = func() map[rune]string {
	table := map[string]string{
		"ÀÁÂÃÄÅĀĂĄ": "A", "àáâãäåāăą": "a", "ÇĆĈĊČ": "C", "çćĉċč": "c", "ĎĐÐ": "D", "ďđð": "d",
		"ÈÉÊËĒĔĖĘĚ": "E", "èéêëēĕėęě": "e", "ĜĞĠĢ": "G", "ĝğġģ": "g", "ĤĦ": "H", "ĥħ": "h",
		"ÌÍÎÏĨĪĬĮİ": "I", "ìíîïĩīĭįı": "i", "Ĵ": "J", "ĵ": "j", "Ķ": "K", "ķ": "k", "ĹĻĽĿŁ": "L", "ĺļľŀł": "l",
		"ÑŃŅŇ": "N", "ñńņň": "n", "ÒÓÔÕÖØŌŎŐ": "O", "òóôõöøōŏő": "o", "ŔŖŘ": "R", "ŕŗř": "r",
		"ŚŜŞŠ": "S", "śŝşš": "s", "ŢŤŦ": "T", "ţťŧ": "t", "ÙÚÛÜŨŪŬŮŰŲ": "U", "ùúûüũūŭůűų": "u",
		"Ŵ": "W", "ŵ": "w", "ÝŶŸ": "Y", "ýÿŷ": "y", "ŹŻŽ": "Z", "źżž": "z",
		"Æ": "AE", "æ": "ae", "Œ": "OE", "œ": "oe", "ß": "ss", "Þ": "TH", "þ": "th",
	}
	runes := map[rune]string{}
	for letters, ascii := range table {
		for _, r := range letters {
			runes[r] = ascii
		}
	}

	return runes
}()

// asciiOf is Str::ascii for names: letters with marks spelled plainly, other
// characters outside ASCII left out.
func asciiOf(text string) string {
	var out strings.Builder
	for _, r := range text {
		if r < 0x80 {
			out.WriteRune(r)
		} else if ascii, ok := folded[r]; ok {
			out.WriteString(ascii)
		}
	}

	return out.String()
}

// placeholders are NamingTemplates::PLACEHOLDERS.
var placeholders = map[string]string{
	"<number>":  `[0-9]+`,
	"<letter>":  `[A-Za-z]`,
	"<letters>": `[A-Za-z]+`,
	"<text>":    `[A-Za-z0-9._-]+`,
}

// NamingHelp is NamingTemplates::HELP.
const NamingHelp = "Use letters, digits, dots, dashes and underscores, with <number>, <letter>, <letters> or <text> for the parts that vary."

var (
	placeholder = regexp.MustCompile(`<[a-z]+>`)
	// PCRE's `$` also matches before a final line break, as PHP's checks do.
	literal = regexp.MustCompile(`^[A-Za-z0-9._-]+\n?$`)
)

// compileTemplate is NamingTemplates::compile: the anchored pattern, or nil when the
// template is not valid.
func compileTemplate(template string) *regexp.Regexp {
	if template == "" || len(template) > 120 {
		return nil
	}
	pattern, at := "", 0
	parts := []string{}
	for _, found := range placeholder.FindAllStringIndex(template, -1) {
		if found[0] > at {
			parts = append(parts, template[at:found[0]])
		}
		parts = append(parts, template[found[0]:found[1]])
		at = found[1]
	}
	if at < len(template) {
		parts = append(parts, template[at:])
	}
	for _, part := range parts {
		if strings.HasPrefix(part, "<") {
			compiled, known := placeholders[part]
			if !known {
				return nil
			}
			pattern += compiled

			continue
		}
		if !literal.MatchString(part) {
			return nil
		}
		pattern += regexp.QuoteMeta(part)
	}

	return regexp.MustCompile(`^` + pattern + `\n?$`)
}

// templateMatches is NamingTemplates::matches.
func templateMatches(template, pathName string) bool {
	compiled := compileTemplate(template)

	return compiled != nil && compiled.MatchString(pathName)
}
