package adapters_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"app/domain/adapters"
	"app/support/php"
	"app/tests"
)

const sourceContract = "../../../../contracts/adapters/v1/source-settings.v1"

func normalized(t *testing.T, ctx context.Context, source []byte) string {
	t.Helper()
	decoded, ok := php.Decode(source)
	object, isArray := php.ObjectOf(decoded)
	if !ok || !isArray {
		t.Fatalf("not an object: %s", source)
	}
	settings, refused := adapters.SourceSettings(ctx, object)
	if refused != nil {
		t.Fatalf("the settings are refused: %+v", refused)
	}

	return sameJSON(t, php.Encode(settings))
}

func sameJSON(t *testing.T, text []byte) string {
	t.Helper()
	var value any
	if err := json.Unmarshal(text, &value); err != nil {
		t.Fatal(err)
	}
	written, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(written)
}

// The settings an adapter is given are source-settings.v1 (contracts/adapters): saving what
// it already accepts changes nothing, and the least a person writes becomes its fixture.
func TestSourceSettingsAreTheContracts(t *testing.T) {
	raw, err := os.ReadFile(sourceContract + ".cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Description string          `json:"description"`
		Valid       bool            `json:"valid"`
		Data        json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	ctx := tests.NewWithEnv(t, map[string]string{"IOT_WEBHOOK_PUBLIC_URL": "https://hooks.example.test"}).Context()
	for _, one := range cases {
		if one.Valid {
			t.Run(one.Description, func(t *testing.T) {
				if got, want := normalized(t, ctx, one.Data), sameJSON(t, one.Data); got != want {
					t.Errorf("became\n%s\nfrom\n%s", got, want)
				}
			})
		}
	}

	golden, err := os.ReadFile(sourceContract + ".fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	least := `{"type": "poll", "request": {"method": "GET", "url": "https://api.example.com/accounts/A1/streams/history",
		"query": [{"name": "start", "value": "{cursor}"}, {"name": "end", "value": "{now}"}]},
		"credentials": {"placement": "header", "name": "x-api-key"}, "page": {"size": 500, "size_param": "limit"}, "records": "/data",
		"cursor": {"kind": "timestamp", "pointer": "/maxDate"}}`
	if got, want := normalized(t, ctx, []byte(least)), sameJSON(t, golden); got != want {
		t.Errorf("the least settings became\n%s\nnot\n%s", got, want)
	}
}
