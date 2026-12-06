package php_test

import (
	"strings"
	"testing"

	"app/support/php"
)

// The expected texts are what PHP 8.4 printed for the same input, with
// serialize_precision = -1 and json_encode's default flags (slashes and characters
// outside ASCII left unescaped here; the meaning is the same).

func TestFloatsAreWrittenAsPHPWritesThem(t *testing.T) {
	for value, want := range map[float64]string{
		0.1: "0.1", 1e15: "1000000000000000", 1e16: "10000000000000000", 1e17: "1.0e+17", 1e18: "1.0e+18",
		123456789012345678.0: "1.2345678901234568e+17", 0.0001: "0.0001", 0.00001: "1.0e-5", -2.5e-7: "-2.5e-7",
		1.5e300: "1.5e+300", 100: "100", 3.0e17: "3.0e+17", 21.5: "21.5",
	} {
		if got := php.FormatFloat(value); got != want {
			t.Errorf("%v is written %s, PHP writes %s", value, got, want)
		}
	}
}

func TestADocumentComesBackAsPHPWritesItAgain(t *testing.T) {
	for raw, want := range map[string]string{
		`{}`:                    `[]`,
		`{"a":{},"b":[]}`:       `{"a":[],"b":[]}`,
		`{"0":"a","1":"b"}`:     `["a","b"]`,
		`{"1":"a","0":"b"}`:     `{"1":"a","0":"b"}`,
		`{"-0":1,"01":2,"1":3}`: `{"-0":1,"01":2,"1":3}`,
		`{"0":1,"0":2}`:         `[2]`,
		`{"a":1,"b":2,"a":3}`:   `{"a":3,"b":2}`,
		`[1e2,-0,1.0,9223372036854775807,9223372036854775808,0.1]`: `[100,0,1,9223372036854775807,9.223372036854776e+18,0.1]`,
		` {"x" : "é/é"} `: `{"x":"é/é"}`,
		`null`:            `null`,
	} {
		value, ok := php.Decode([]byte(raw))
		if !ok {
			t.Errorf("%s does not decode", raw)

			continue
		}
		if got := string(php.Encode(value)); got != want {
			t.Errorf("%s comes back as %s, PHP writes %s", raw, got, want)
		}
	}
}

func TestWhatPHPCannotDecodeIsNothing(t *testing.T) {
	for _, raw := range []string{"", "not json", `{"a":1} {}`, `[1,]`, "\"\xff\"", strings.Repeat("[", 512) + "1" + strings.Repeat("]", 512)} {
		if _, ok := php.Decode([]byte(raw)); ok {
			t.Errorf("%q decodes, where PHP's json_decode answers null", raw)
		}
	}
	deepest := strings.Repeat("[", 511) + "1" + strings.Repeat("]", 511)
	if _, ok := php.Decode([]byte(deepest)); !ok {
		t.Error("511 nested lists do not decode, where PHP's json_decode reads them")
	}
}

func TestEncodeStoredWritesAsPHPDoes(t *testing.T) {
	value, _ := php.Decode([]byte(`{"path":"/a/b","name":"café 😀","quote":"\"\\","tab":"\t\u0001","list":[1,1.5,true,null],"empty":{}}`))
	want := `{"path":"\/a\/b","name":"caf\u00e9 \ud83d\ude00","quote":"\"\\","tab":"\t\u0001","list":[1,1.5,true,null],"empty":[]}`
	if got := php.EncodeStored(value, false); got != want {
		t.Errorf("stored as %s, not %s", got, want)
	}
	if got := php.EncodeStored("/a/b", true); got != `"/a/b"` {
		t.Errorf("with slashes kept it is %s", got)
	}
}
