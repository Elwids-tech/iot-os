package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/httpclienttest"

	"app/support/webpush"
	"app/tests"
)

// The browsers a person turned push on in (spec 041, T070 Part 9b), replayed against
// what the PHP application answered, with the test pushes it sent.
func Test_v1_push_devices(t *testing.T) {
	recorded := tests.Recorded(t, "browsers.setup")
	var setup string
	if err := json.Unmarshal(recorded.Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var keys struct {
		VAPID struct {
			PublicKey  string `json:"publicKey"`
			PrivateKey string `json:"privateKey"`
		}
		Devices map[string]struct{ Public, Private, Auth string }
	}
	if err := json.Unmarshal(recorded.Response.Body, &keys); err != nil {
		t.Fatal(err)
	}

	// While push is off: Nora's refusals, which come before any device is looked up.
	off := tests.NewWithEnv(t, nil)
	nora := tests.NewBrowser(t, off.Client)
	nora.Replay("browsers.login.nobody.csrf-cookie")
	nora.Replay("browsers.login.nobody")
	nora.Replay("browsers.store.unavailable")
	nora.Replay("browsers.test.unavailable")

	client := tests.NewWithEnv(t, map[string]string{"WEBPUSH_VAPID_PUBLIC_KEY": keys.VAPID.PublicKey, "WEBPUSH_VAPID_PRIVATE_KEY": keys.VAPID.PrivateKey})
	services := httpclienttest.New(client).
		Respond("push.example.test/accept", httpclienttest.Status(201)).
		Respond("push.example.test/gone", httpclienttest.Status(410)).
		Respond("push.example.test/refused", httpclienttest.Text("bad request").WithStatus(400)).
		PreventStrayRequests()
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("browsers.csrf-cookie")
	for _, name := range []string{"store", "sync", "destroy", "test"} {
		guest.Replay("browsers." + name + ".guest")
	}

	// The UUIDs this build made in place of PHP's, for the paths that name them.
	made := map[string]string{}
	open := func(name string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made
		browser.Replay("browsers.login." + name + ".csrf-cookie")
		browser.Replay("browsers.login." + name)

		return browser
	}
	store := func(browser *tests.Browser, name string) {
		res := browser.Replay("browsers.store." + name)
		var ours, theirs struct{ Data struct{ UUID string } }
		if err := json.Unmarshal([]byte(res.Body), &ours); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := json.Unmarshal(tests.Recorded(t, "browsers.store."+name).Response.Body, &theirs); err != nil {
			t.Fatal(err)
		}
		made[theirs.Data.UUID] = ours.Data.UUID
	}

	asha := open("admin")
	for _, name := range []string{"empty", "text", "insecure", "not-a-url", "long", "keys", "keys.text", "keys.missing"} {
		asha.Replay("browsers.store.check." + name)
	}
	store(asha, "first")
	asha.Replay("browsers.store.again")
	store(asha, "gone")
	store(asha, "refused")
	for _, name := range []string{"unknown", "mine", "empty"} {
		asha.Replay("browsers.sync." + name)
	}
	for _, name := range []string{"accept", "gone", "refused", "not-a-uuid", "not-hers", "again", "limited"} {
		asha.Replay("browsers.test." + name)
	}

	vik := open("viewer")
	store(vik, "limit")
	store(vik, "taken")
	vik.Replay("browsers.destroy.not-his")
	asha.Replay("browsers.sync.released")

	kept := open("kept")
	store(kept, "kept")
	asha.Replay("browsers.destroy.kept")
	kept.Replay("browsers.kept.after")
	for _, name := range []string{"gone", "not-a-uuid", "accept"} {
		asha.Replay("browsers.destroy." + name)
	}
	organizationEffects(t, client, "browsers.effects")

	// The test pushes went where PHP's went, with its headers, and read as PHP's do.
	var want []struct {
		URL     string
		Headers map[string]*string
		Body    []byte
	}
	if err := json.Unmarshal(tests.Recorded(t, "browsers.pushes").Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	var got []*httpclienttest.Request
	for _, sent := range services.Sent() {
		if strings.HasPrefix(sent.URL, "https://push.example.test/") {
			got = append(got, sent)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("sent %d pushes, PHP sent %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.URL != w.URL {
			t.Errorf("push %d went to %s, PHP's to %s", i, g.URL, w.URL)
			continue
		}
		ourHeaders, theirHeaders := map[string]string{}, map[string]string{}
		for name, value := range w.Headers {
			ourHeaders[name] = g.Header.Get(name)
			if value != nil {
				theirHeaders[name] = *value
			}
			switch name {
			case "Authorization":
				header := g.Header.Get(name)
				token, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(header, "WebPush "), "vapid t="), ", k=")
				if claims, err := webpush.Verify(token, keys.VAPID.PublicKey); err != nil || claims["aud"] != "https://push.example.test" ||
					(value != nil && strings.HasPrefix(*value, "WebPush ") != strings.HasPrefix(header, "WebPush ")) {
					t.Errorf("push %d is signed %q: %v %v", i, header, claims, err)
				}
			case "Content-Length", "Encryption", "Crypto-Key":
				// Made for each push: the keys and salt it was sealed with.
			default:
				if value != nil && g.Header.Get(name) != *value {
					t.Errorf("push %d's %s is %q, PHP's %q", i, name, g.Header.Get(name), *value)
				}
			}
		}
		answer := strings.TrimPrefix(w.URL, "https://push.example.test/")
		device := keys.Devices[answer]
		subscription := webpush.Subscription{PublicKey: device.Public, Auth: device.Auth, Encoding: theirHeaders["Content-Encoding"]}
		// What the browser reads, less the moment the test was sent.
		read := func(body []byte, headers map[string]string) string {
			text, err := webpush.Decrypt(subscription, device.Private, body, headers)
			if err != nil {
				t.Fatalf("push %d does not decrypt: %v", i, err)
			}
			// The portal's service worker reads the same contract, alert-push.v1.
			tests.AssertConforms(t, tests.SharedSchema(t, "push/v1/alert-push.v1.schema.json"), string(text))
			var payload map[string]any
			if err := json.Unmarshal(text, &payload); err != nil {
				t.Fatal(err)
			}
			if at, _ := payload["occurred_at"].(string); !strings.HasSuffix(at, "Z") {
				t.Errorf("push %d happened at %v", i, payload["occurred_at"])
			}
			delete(payload, "occurred_at")
			out, _ := json.Marshal(payload)

			return string(out)
		}
		if ours, theirs := read(g.Body, ourHeaders), read(w.Body, theirHeaders); ours != theirs {
			t.Errorf("push %d reads %s, PHP's %s", i, ours, theirs)
		}
	}
}
