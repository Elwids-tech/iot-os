package feature_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"app/support/conformance"
	"app/tests"
)

// What a person reads of an organization's data sources (spec 041, T065): the answers
// the PHP application gave to each person, replayed operation by operation. Fixtures
// are the recording's SQL; times in them count from the moment it runs.

// adapterReadsRecorded are the recorded requests, in the order they were sent.
func adapterReadsRecorded(t *testing.T) []string {
	t.Helper()
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 50 {
		t.Fatalf("only %d requests were recorded", len(order))
	}

	return order
}

// adapterReadsEnv is the deployment a recorded request was answered in: adapters on
// and webhooks offered, unless its name says otherwise.
func adapterReadsEnv(name string) (string, map[string]string) {
	switch {
	case strings.HasPrefix(name, "adapter-reads.off."):
		return "off", map[string]string{"IOT_ADAPTERS_ENABLED": "false", "IOT_WEBHOOK_PUBLIC_URL": "https://hooks.example.test"}
	case strings.HasPrefix(name, "adapter-reads.no-webhooks."):
		return "no-webhooks", map[string]string{"IOT_ADAPTERS_ENABLED": "true"}
	}

	return "on", map[string]string{"IOT_ADAPTERS_ENABLED": "true", "IOT_WEBHOOK_PUBLIC_URL": "https://hooks.example.test"}
}

// adapterReadsPerson is who sent a recorded request, by its name: "" for nobody.
func adapterReadsPerson(name string) string {
	switch rest := strings.TrimPrefix(name, "adapter-reads."); {
	case strings.HasPrefix(rest, "viewer."), strings.HasPrefix(rest, "manager."):
		return "viewer@example.test"
	case strings.HasPrefix(rest, "nobody."):
		return "nobody@example.test"
	case strings.HasPrefix(rest, "super."):
		return "super@example.test"
	case strings.HasSuffix(rest, ".guest"):
		return ""
	}

	return "admin@example.test"
}

// replayAdapterReads replays, in order, the recorded requests of one operation, each
// in the deployment and from the person it was recorded with. Each deployment is a
// subtest of its own: its application's transaction ends before the next one loads
// the same fixtures.
func replayAdapterReads(t *testing.T, operation string) {
	t.Helper()
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	groups := []string{}
	byGroup := map[string][]string{}
	for _, name := range adapterReadsRecorded(t) {
		example := tests.Recorded(t, name)
		path, _, _ := strings.Cut(example.Request.Path, "?")
		if id, _ := conformance.Operation(example.Request.Method, path); id != operation {
			continue
		}
		group, _ := adapterReadsEnv(name)
		if byGroup[group] == nil {
			groups = append(groups, group)
		}
		byGroup[group] = append(byGroup[group], name)
	}
	if len(groups) == 0 {
		t.Fatalf("no recorded request of %s", operation)
	}
	for _, group := range groups {
		t.Run(group, func(t *testing.T) {
			names := byGroup[group]
			_, env := adapterReadsEnv(names[0])
			client := tests.NewWithEnv(t, env)
			exec(t, client, setup)
			browsers := map[string]*tests.Browser{}
			for _, name := range names {
				person := adapterReadsPerson(name)
				browser := browsers[person]
				if browser == nil {
					browser = tests.NewBrowser(t, client.Client)
					if person != "" {
						browser.SignIn(person)
					}
					browsers[person] = browser
				}
				switch name {
				case "adapter-reads.certificate.der":
					replayDER(t, browser, name)

					continue
				case "adapter-reads.certificate.pem":
					replayPEM(t, browser, name)

					continue
				}
				browser.Replay(name)
			}
		})
	}
}

// replayPEM replays the certificate as PEM: text, kept as the text sent.
func replayPEM(t *testing.T, browser *tests.Browser, name string) {
	t.Helper()
	example := tests.Recorded(t, name)
	res := browser.Send(example.Request.Method, example.Request.Path, nil, example.Request.Headers)
	var want string
	if err := json.Unmarshal(example.Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK || res.Body != want {
		t.Errorf("the certificate as PEM answers %d %q, the PHP application %q", res.Status, res.Body, want)
	}
	for header, value := range example.Response.Headers {
		if got := res.Header.Get(header); got != value {
			t.Errorf("the certificate as PEM: %s is %q, the PHP application sends %q", header, got, value)
		}
	}
}

// replayDER replays the certificate as DER, which is no text: the recording keeps it
// as base64.
func replayDER(t *testing.T, browser *tests.Browser, name string) {
	t.Helper()
	example := tests.Recorded(t, name)
	res := browser.Send(example.Request.Method, example.Request.Path, nil, example.Request.Headers)
	var want string
	if err := json.Unmarshal(example.Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK || base64.StdEncoding.EncodeToString([]byte(res.Body)) != want {
		t.Errorf("the certificate as DER answers %d %q", res.Status, res.Body)
	}
	for header, value := range example.Response.Headers {
		if got := res.Header.Get(header); got != value {
			t.Errorf("the certificate as DER: %s is %q, the PHP application sends %q", header, got, value)
		}
	}
}

func Test_adapter_index(t *testing.T)           { replayAdapterReads(t, "adapter.index") }
func Test_adapter_profiles(t *testing.T)        { replayAdapterReads(t, "adapter.profiles") }
func Test_adapter_show(t *testing.T)            { replayAdapterReads(t, "adapter.show") }
func Test_adapter_credentials(t *testing.T)     { replayAdapterReads(t, "adapter.credentials") }
func Test_adapter_candidates(t *testing.T)      { replayAdapterReads(t, "adapter.candidates") }
func Test_adapter_lastReport(t *testing.T)      { replayAdapterReads(t, "adapter.lastReport") }
func Test_adapter_proposals(t *testing.T)       { replayAdapterReads(t, "adapter.proposals") }
func Test_polling_runs(t *testing.T)            { replayAdapterReads(t, "polling.runs") }
func Test_adapterConnection_index(t *testing.T) { replayAdapterReads(t, "adapterConnection.index") }
func Test_adapterConnection_show(t *testing.T)  { replayAdapterReads(t, "adapterConnection.show") }
func Test_adapterConnection_clientCertificate(t *testing.T) {
	replayAdapterReads(t, "adapterConnection.clientCertificate")
}
func Test_domain_deviceAdapters_webhook_show(t *testing.T) {
	replayAdapterReads(t, "domain.deviceAdapters.webhook.show")
}
func Test_domain_deviceAdapters_webhook_deliveries(t *testing.T) {
	replayAdapterReads(t, "domain.deviceAdapters.webhook.deliveries")
}

// A secret the PHP application sealed opens here: what each source has saved shows,
// and no secret is answered.
func Test_adapter_show_opens_the_secrets_PHP_sealed(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn("admin@example.test")
	res := browser.Send(http.MethodGet, tests.Recorded(t, "adapter-reads.show.api").Request.Path, nil, nil)
	if res.Status != http.StatusOK || !strings.Contains(res.Body, `"saved_secrets":{"api_key":true,"token":false,"username":false,"password":false,"ca_certificate":false}`) {
		t.Fatalf("the polling source answers %d %s", res.Status, res.Body)
	}
	if strings.Contains(res.Body, "recorded-api-key") {
		t.Error("the answer holds the secret")
	}
}
