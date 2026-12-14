package contracts

import (
	"os"
	"testing"

	"app/support/php"
)

// The point map contract's own cases: the valid ones pass, every other one is refused.
func TestThePointMapCasesAreJudgedAsTheContractSays(t *testing.T) {
	schema, err := Load("../../../../contracts", "pointmaps/v1/point-map.v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../../../contracts/pointmaps/v1/point-map.v1.cases.json")
	if err != nil {
		t.Fatal(err)
	}
	cases, _ := php.Decode(raw)
	for _, one := range cases.(php.List) {
		c := one.(*php.Object)
		description, _ := c.Get("description")
		valid, _ := c.Get("valid")
		data, _ := c.Get("data")
		violations := schema.Validate(data)
		if valid.(bool) != (len(violations) == 0) {
			t.Errorf("%s: valid is %v, found %v", description, valid, violations)
		}
	}
}

// What PHP's opis CompliantValidator reports, as ContractValidator sorts it: the leaf
// keywords and anyOf, an additionalProperties only when a property is undeclared, and an
// empty object read as PHP's empty array (PHP's own answer for this value).
func TestViolationsAreReportedAsOpisReportsThem(t *testing.T) {
	schema, err := Load("../../../../contracts", "pointmaps/v1/point-map.v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	value, _ := php.Decode([]byte(`{"version":2,"protocol":"opcua","rhythm_seconds":"x","readings":[{"key":"k","name":"K","data_type":"number","unit":null,
		"report":{"sample_ms":10000,"deadband":{"kind":"none","value":0}},"address":{"relative_path":[{"name":"n"}]}}],"equipment":{}}`))
	got := []Violation{}
	for _, v := range schema.Validate(value) {
		v.Missing = append([]string(nil), v.Missing...)
		got = append(got, v)
	}
	want := []string{
		"minItems /equipment ",
		"additionalProperties /readings/0/address/relative_path/0 ",
		"anyOf /readings/0/address/relative_path/0 ",
		"required /readings/0/address/relative_path/0 namespace_uri",
		"required /readings/0/address/relative_path/0 pattern",
		"type /rhythm_seconds ",
		"const /version ",
	}
	if len(got) != len(want) {
		t.Fatalf("found %v", got)
	}
	for i, v := range got {
		line := v.Keyword + " " + v.InstanceLocation + " "
		for j, m := range v.Missing {
			if j > 0 {
				line += ","
			}
			line += m
		}
		if line != want[i] {
			t.Errorf("violation %d is %q, want %q", i, line, want[i])
		}
	}
}
