package adapters

import (
	"testing"

	"app/support/php"
)

// The labels of a state command are a person's, or else the server's names. One that is
// the server's name for another number was kept one off by a version that numbered the
// names from 0: a control that says Auto would send the number for Off.
func TestACommandIsNeverLabelledWithAnotherStatesName(t *testing.T) {
	const shifted = `[{"value":0,"label":"Off","tone":"neutral"},{"value":1,"label":"Auto"},{"value":2,"label":"Hand"}]`
	for name, c := range map[string]struct{ states, server, kept, want string }{
		"corrected":                       {`[1,2,3]`, `[null,"Off","Auto","Hand"]`, shifted, `[{"value":1,"label":"Off"},{"value":2,"label":"Auto"},{"value":3,"label":"Hand"}]`},
		"two of them":                     {`[1,2]`, `[null,"Off","Auto","Hand"]`, shifted, `[{"value":1,"label":"Off"},{"value":2,"label":"Auto"}]`},
		"a number the server has no name": {`[0,1]`, `["","Off"]`, `[{"value":0,"label":"Off"},{"value":1,"label":"Off"}]`, `[{"value":1,"label":"Off"}]`},
		"a person's own":                  {`[0,1]`, `["Off","Auto"]`, `[{"value":0,"label":"Stopped"},{"value":1,"label":" Auto ","tone":"good"}]`, `[{"value":0,"label":"Stopped"},{"value":1,"label":" Auto ","tone":"good"}]`},
		"two states of one name":          {`[0,1]`, `["Off","Off"]`, `[{"value":1,"label":"Off","tone":"good"}]`, `[{"value":0,"label":"Off"},{"value":1,"label":"Off","tone":"good"}]`},
		"no answer from the server":       {`[0,1,2]`, `null`, shifted, shifted},
	} {
		decoded := func(text string) php.Value {
			value, ok := php.Decode([]byte(text))
			if !ok {
				t.Fatal(text)
			}

			return value
		}
		display := commandDisplay(decoded(`{"command":{"states":`+c.states+`}}`), decoded(`{"states":`+c.kept+`}`), decoded(c.server))
		got, _ := display.Get("states")
		if text := string(php.Encode(got)); text != c.want {
			t.Errorf("%s: the labels are %s, not %s", name, text, c.want)
		}
	}
}
