package api

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Disposition is the Content-Disposition a Laravel download sends: Symfony's
// HeaderUtils::makeDisposition with the filesystem adapter's ASCII fallback name.
func Disposition(disposition, filename string) string {
	return makeDisposition(disposition, filename, fallbackName(filename))
}

// makeDisposition is Symfony's HeaderUtils::makeDisposition.
func makeDisposition(disposition, filename, fallback string) string {
	params := disposition + "; filename=" + quote(fallback)
	if filename != fallback {
		params += "; filename*=" + quote("utf-8''"+rawURLEncode(filename))
	}

	return params
}

// quote is HeaderUtils::quote: a token as it is, anything else in double quotes.
func quote(text string) string {
	token := text != ""
	for _, c := range text {
		if !(c < utf8.RuneSelf && (unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune("!#$%&'*.^_`|~-", c))) {
			token = false

			break
		}
	}
	if token {
		return text
	}

	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// fallbackName is the filesystem adapter's fallback: the name in ASCII (Str::ascii),
// without percent signs.
func fallbackName(name string) string {
	if fallback := strings.ReplaceAll(ascii(name), "%", ""); fallback != "" {
		return fallback
	}

	return strings.Repeat("_", utf8.RuneCountInString(name))
}

// transliterated are the characters Str::ascii writes in other letters, for the
// punctuation names commonly carry; a letter with a mark loses the mark.
var transliterated = map[rune]string{
	'–': "-", '—': "-", '‐': "-", '‑': "-", '‒': "-", '―': "-", '−': "-",
	'‘': "'", '’': "'", '‚': "'", '‛': "'", '“': `"`, '”': `"`, '„': `"`, '‟': `"`,
	'…': "...", ' ': " ", '«': "<<", '»': ">>", '×': "x", 'ß': "ss", 'æ': "ae", 'Æ': "AE", 'ø': "o", 'Ø': "O",
	'œ': "oe", 'Œ': "OE", 'đ': "d", 'Đ': "D", 'ł': "l", 'Ł': "L", 'þ': "th", 'Þ': "TH", 'ð': "d", 'Ð': "D",
}

// unmarked are Latin letters with a mark, by the letter without it.
var unmarked = map[string]string{
	"a": "àáâãäåāăą", "A": "ÀÁÂÃÄÅĀĂĄ", "c": "çćĉċč", "C": "ÇĆĈĊČ", "e": "èéêëēĕėęě", "E": "ÈÉÊËĒĔĖĘĚ",
	"i": "ìíîïĩīĭįı", "I": "ÌÍÎÏĨĪĬĮİ", "n": "ñńņňŉ", "N": "ÑŃŅŇ", "o": "òóôõöōŏő", "O": "ÒÓÔÕÖŌŎŐ",
	"u": "ùúûüũūŭůűų", "U": "ÙÚÛÜŨŪŬŮŰŲ", "y": "ýÿŷ", "Y": "ÝŸŶ", "s": "śŝşš", "S": "ŚŜŞŠ", "z": "źżž", "Z": "ŹŻŽ",
	"g": "ĝğġģ", "G": "ĜĞĠĢ", "r": "ŕŗř", "R": "ŔŖŘ", "t": "ţťŧ", "T": "ŢŤŦ", "l": "ĺļľŀ", "L": "ĹĻĽĿ", "d": "ď", "D": "Ď",
}

func ascii(text string) string {
	var out strings.Builder
	for _, c := range text {
		if c < utf8.RuneSelf {
			out.WriteRune(c)

			continue
		}
		if written, known := transliterated[c]; known {
			out.WriteString(written)

			continue
		}
		for letter, marked := range unmarked {
			if strings.ContainsRune(marked, c) {
				out.WriteString(letter)

				break
			}
		}
	}

	return out.String()
}
