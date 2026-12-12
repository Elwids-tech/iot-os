package assistant

import (
	"testing"

	"app/support/php"
)

// What Laravel AI's DecodesStructuredOutput makes of a model's text, as PHP decoded
// each and json_encode wrote the result.
func TestStructuredOutputIsDecodedAsLaravelAIDecodesIt(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"{\"answer\":\"a\",\"supported\":true}", "{\"answer\":\"a\",\"supported\":true}"},
		{"  \n{\"a\":1}\n ", "{\"a\":1}"},
		{"Here:\n```json\n{\"a\":[1,2]}\n```\nthanks", "{\"a\":[1,2]}"},
		{"```\n[1,2,3]\n```", "[1,2,3]"},
		{"{\"the \"best\" key\": \"v\", \"b\": \"x\\\"y\"}", "{\"the \\\"best\\\" key\":\"v\",\"b\":\"x\\\"y\"}"},
		{"```json\n{\"k\"ey\": 1}\n```", "{\"k\\\"ey\":1}"},
		{"not json at all", "[]"},
		{"\"just a string\"", "[]"},
		{"42", "[]"},
		{"", "[]"},
		{"{\"a\": {\"b\"c\": [1, {\"d\"e\": 2}]}}", "{\"a\":{\"b\\\"c\":[1,{\"d\\\"e\":2}]}}"},
		{"```JSON\n{\"x\": true}```", "{\"x\":true}"},
	} {
		got := string(php.Encode(structured(c.text)))
		if got != c.want {
			t.Errorf("%q: got %s, PHP %s", c.text, got, c.want)
		}
	}
}
