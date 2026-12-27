package adapters

import (
	"strconv"
	"strings"
	"testing"

	"app/support/php"
)

func decodedText(t *testing.T, text string) php.Value {
	t.Helper()
	value, ok := php.Decode([]byte(text))
	if !ok {
		t.Fatal(text)
	}

	return value
}

// The labels of a state command are a person's, or else the server's names. Earlier
// versions took the names' places in the server's list for the numbers: a control that
// says Auto would send the number for Off.
func TestACommandIsNeverLabelledWithAnotherStatesName(t *testing.T) {
	const (
		shifted = `[{"value":0,"label":"Off","tone":"neutral"},{"value":1,"label":"Auto"},{"value":2,"label":"Hand"}]`
		from1   = `"states":[null,"Off","Auto","Hand"],"listed_states":["Off","Auto","Hand"]`
	)
	for name, c := range map[string]struct{ states, server, kept, want, review string }{
		"corrected":                       {`[1,2,3]`, from1, shifted, `[{"value":1,"label":"Off"},{"value":2,"label":"Auto"},{"value":3,"label":"Hand"}]`, "calls state 1 Auto,"},
		"two of them":                     {`[1,2]`, from1, shifted, `[{"value":1,"label":"Off"},{"value":2,"label":"Auto"}]`, "calls state 1 Auto,"},
		"a number the server has no name": {`[0,1]`, `"states":["","Off"],"listed_states":["Off",""]`, `[{"value":0,"label":"Off"},{"value":1,"label":"Off"}]`, `[{"value":1,"label":"Off"}]`, "calls state 0 Off,"},
		"a number no list can hold": {`[1,2]`, `"states":[null,"Off","Auto"],"listed_states":["Off","Auto","Not set"]`, `[{"value":1,"label":"Auto"},{"value":2,"label":"Not set"}]`,
			`[{"value":1,"label":"Off"},{"value":2,"label":"Auto"}]`, "calls state 1 Auto,"},
		"no name by any number":  {`[1]`, `"states":null,"listed_states":["Off","Auto"]`, `[{"value":1,"label":"Auto"}]`, `null`, "calls state 1 Auto,"},
		"a person's own":         {`[1,2]`, from1, `[{"value":1,"label":"Stopped"},{"value":2,"label":" Auto ","tone":"good"}]`, `[{"value":1,"label":"Stopped"},{"value":2,"label":" Auto ","tone":"good"}]`, ""},
		"exchanged by a person":  {`[0,1]`, `"states":["Off","On"]`, `[{"value":0,"label":"On"},{"value":1,"label":"Off"}]`, `[{"value":0,"label":"On"},{"value":1,"label":"Off"}]`, ""},
		"two states of one name": {`[0,1]`, `"states":["Off","Off"]`, `[{"value":1,"label":"Off","tone":"good"}]`, `[{"value":0,"label":"Off"},{"value":1,"label":"Off","tone":"good"}]`, ""},
		"exchanged, on a server from 1": {`[1,2]`, `"states":[null,"Off","On"],"listed_states":["Off","On"]`, `[{"value":1,"label":"On"},{"value":2,"label":"Off"}]`,
			`[{"value":1,"label":"On"},{"value":2,"label":"Off"}]`, ""},
		"a list out of order": {`[0,1,2]`, `"states":["Off","Auto","Hand"],"listed_states":["Hand","Auto","Off"]`, `[{"value":0,"label":"Hand"},{"value":1,"label":"Auto"},{"value":2,"label":"Off"}]`,
			`[{"value":0,"label":"Off"},{"value":1,"label":"Auto"},{"value":2,"label":"Hand"}]`, "calls state 0 Hand,"},
		"a person's own beside a kept one": {`[1,2]`, from1, `[{"value":1,"label":"Stopped"},{"value":2,"label":"Hand"}]`, `[{"value":1,"label":"Stopped"},{"value":2,"label":"Auto"}]`, "calls state 2 Hand,"},
		"exchanged beside a person's own": {`[0,1,2]`, `"states":["Off","On","High"]`, `[{"value":0,"label":"On"},{"value":1,"label":"Off"},{"value":2,"label":"Boost"}]`,
			`[{"value":0,"label":"On"},{"value":1,"label":"Off"},{"value":2,"label":"Boost"}]`, ""},
		"written since beside a kept one": {`[1,2]`, `"states":[null,"Off","On"],"listed_states":["Off","On"]`, `[{"value":1,"label":"On"},{"value":2,"label":"Stopped"}]`,
			`[{"value":1,"label":"On"},{"value":2,"label":"Stopped"}]`, "calls state 1 On,"},
		"the name of a number no list can hold": {`[0,1]`, `"states":["Off","Auto"],"listed_states":["Off","Auto","Not set"]`, `[{"value":0,"label":"Off"},{"value":1,"label":"Not set"}]`,
			`[{"value":0,"label":"Off"},{"value":1,"label":"Not set"}]`, "calls state 1 Not set,"},
		"no answer from the server": {`[0,1,2]`, `"states":null`, shifted, shifted, ""},
	} {
		rows := list(decodedText(t, `[{"key":"mode","data_type":"state",`+c.server+`}]`))
		pointMap := decodedText(t, `{"readings":[{"key":"mode","name":"Mode","command":{"states":`+c.states+`}}]}`)
		display := commandDisplay(get(get(pointMap, "readings"), "0"), decodedText(t, `{"states":`+c.kept+`}`), statesOf(rows)["mode"])
		got, _ := display.Get("states")
		if text := string(php.Encode(got)); text != c.want {
			t.Errorf("%s: the labels are %s, not %s", name, text, c.want)
		}
		after := "" // corrected, or a person's and still refused
		if c.kept == c.want {
			after = c.review
		}
		for labels, review := range map[string]string{c.kept: c.review, c.want: after} {
			definition := decodedText(t, `{"parameters":[{"key":"mode","display":{"states":`+labels+`}}]}`)
			said := reviewOf(definition, pointMap, rows)
			if (said == "") != (review == "") || !strings.Contains(said, review) {
				t.Errorf("%s: the review of %s says %q", name, labels, said)
			}
		}
	}
}

// reviewOf is what a review of this equipment says of a map's one command, or empty.
func reviewOf(definition, pointMap php.Value, equipment ...php.List) string {
	checked := php.List{}
	for i, rows := range equipment {
		one := php.NewObject()
		one.Set("source_id", "AHU-"+strconv.Itoa(i+1))
		one.Set("readings", rows)
		checked = append(checked, one)
	}
	result := php.NewObject()
	result.Set("equipment", checked)
	said := ""
	for _, problem := range mislabelledCommands(definition, pointMap, result) {
		said += text(get(problem, "source_id")) + ": " + text(get(problem, "problem"))
	}

	return said
}

// Labels that fit other equipment, as those of a device type two data sources share, are
// not the save's to change: they are kept, and the review says who can.
func TestLabelsOfOtherEquipmentAreRefusedNotReplaced(t *testing.T) {
	const labels = `[{"value":1,"label":"Off"},{"value":2,"label":"Auto"}]`
	fits := list(decodedText(t, `[{"key":"mode","data_type":"state","states":[null,"Off","Auto","Hand"],"listed_states":["Off","Auto","Hand"]}]`))
	other := list(decodedText(t, `[{"key":"mode","data_type":"state","states":["Off","Auto","Hand"]}]`))
	pointMap := decodedText(t, `{"readings":[{"key":"mode","name":"Mode","command":{"states":[1,2]}}]}`)
	display := commandDisplay(get(get(pointMap, "readings"), "0"), decodedText(t, `{"states":`+labels+`}`), statesOf(other)["mode"])
	if got, _ := display.Get("states"); string(php.Encode(got)) != labels {
		t.Errorf("the labels are %s", php.Encode(got))
	}
	const refused = "The command Mode calls state 1 Off, which is another state on the server. Correct the label in the device type, or collect this equipment with a device type whose labels fit it."
	definition := decodedText(t, `{"parameters":[{"key":"mode","display":{"states":`+labels+`}}]}`)
	for want, equipment := range map[string][]php.List{"": {fits, fits}, "AHU-1: " + refused: {other, fits, other}, "AHU-2: " + refused: {fits, other}, "AHU-3: " + refused: {fits, nil, other}} {
		if said := reviewOf(definition, pointMap, equipment...); said != want {
			t.Errorf("the review says %q, not %q", said, want)
		}
	}
	// What a save would correct on the first equipment is a person's to correct on another.
	shifted := decodedText(t, `{"parameters":[{"key":"mode","display":{"states":[{"value":1,"label":"Auto"},{"value":2,"label":"Hand"}]}}]}`)
	if said := reviewOf(shifted, pointMap, fits, fits); !strings.HasPrefix(said, "AHU-1: ") || !strings.HasSuffix(said, "Save this data source again to correct its labels.") {
		t.Errorf("the review says %q", said)
	}
	if said := reviewOf(shifted, pointMap, nil, fits); !strings.HasPrefix(said, "AHU-2: ") || strings.Contains(said, "Save this") {
		t.Errorf("the review says %q", said)
	}
}
