package feature_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/support/platformsettings"
	"app/tests"
)

// Product analytics on the Platform features page (spec 055, US1): the switch, PostHog's
// project key and region, and the privacy notice people are sent to.

const projectKey = "phc_Example0123456789"

func Test_v1_admin_platformSetting_product_analytics_starts_off_whatever_the_server_says(t *testing.T) {
	// No environment variable turns it on: a copied one must not send anybody's activity.
	client := tests.NewWithEnv(t, signingOnly(t, map[string]string{"IOT_PRODUCT_ANALYTICS_ENABLED": "true", "PRODUCT_ANALYTICS": "true",
		"IOT_PRODUCT_ANALYTICS_KEY": projectKey, "PRIVACY_NOTICE_URL": "https://www.example.com/privacy"}))
	mona := superIn(t, client)
	if got := settingsOf(t, mona)["product_analytics"]; got.Value || got.ServerValue || got.Source != "server" || got.Revision != 0 || !got.lacks("no_analytics_key") || !got.Working || len(got.Effects) != 0 {
		t.Errorf("the switch: %+v", got)
	}
	before := preferencesOf(t, mona)
	for key, want := range map[string]string{"product_analytics_key": "", "product_analytics_region": "eu", "privacy_notice_url": ""} {
		if got := before[key]; !reflect.DeepEqual(got, preference{Key: key, Value: want, Source: "server", ServerValue: want, Available: true, Working: true}) {
			t.Errorf("%s before anything is saved: %+v", key, got)
		}
	}
}

func Test_v1_admin_platformSetting_product_analytics_needs_a_key_and_a_notice(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, nil))
	mona := superIn(t, client)
	refuses(t, mona, "product_analytics", "no project key")
	prefer(t, mona, "product_analytics_key", projectKey)
	refuses(t, mona, "product_analytics", "no address of a privacy notice")
	if got := settingsOf(t, mona)["product_analytics"]; got.Value || !got.lacks("no_privacy_notice") {
		t.Errorf("with only a key: %+v", got)
	}
	prefer(t, mona, "privacy_notice_url", "https://www.example.com/privacy")
	prefer(t, mona, "product_analytics_region", "us")
	if on := turn(t, mona, "product_analytics", true); !on.Value || !on.Available || on.Reason != nil || !on.Working {
		t.Errorf("turned on: %+v", on)
	}
	got := platformsettings.Effective(client.Context())
	if !got.ProductAnalytics || got.ProductAnalyticsKey != projectKey || got.ProductAnalyticsRegion != "us" || got.PrivacyNoticeURL != "https://www.example.com/privacy" {
		t.Errorf("in effect: %+v", got)
	}

	// What it needs can be taken away while it is on, and it can then still be turned off.
	for key, reason := range map[string]string{"product_analytics_key": "no_analytics_key", "privacy_notice_url": "no_privacy_notice"} {
		held := preferencesOf(t, mona)[key].Value
		prefer(t, mona, key, "")
		if got := settingsOf(t, mona)["product_analytics"]; !got.Value || got.Working || !got.lacks(reason) {
			t.Errorf("on without %s: %+v", key, got)
		}
		prefer(t, mona, key, held)
	}
	prefer(t, mona, "product_analytics_key", "")
	if off := turn(t, mona, "product_analytics", false); off.Value || !off.Working {
		t.Errorf("turned off: %+v", off)
	}
	refuses(t, mona, "product_analytics", "no project key")

	recorded := strings.Join(settingEntries(t, client), "\n")
	for _, want := range []string{"product_analytics_key  " + projectKey + " saved", "privacy_notice_url  https://www.example.com/privacy saved",
		"product_analytics_region eu us saved", "product_analytics false true saved", "product_analytics true false saved"} {
		if !strings.Contains(recorded, want) {
			t.Errorf("%q is not in the activity log:\n%s", want, recorded)
		}
	}
}

func Test_v1_admin_platformSetting_product_analytics_values_have_a_form(t *testing.T) {
	accepted := map[string]any{"product_analytics_key": "phc_" + strings.Repeat("a", 96), "product_analytics_region": "us", "privacy_notice_url": nil}
	for key, values := range map[string][]any{
		// phx_ begins a personal key, which is a secret.
		"product_analytics_key":    {"phx_Example0123456789", "phc_", "Example0123456789", "phc_" + strings.Repeat("a", 97), "phc_exam ple", "phc_exam-ple", "phc_exämple", "phc_a\nb", 7, true, []string{projectKey}},
		"product_analytics_region": {"", nil, "EU", "de", "https://eu.i.posthog.com", 7, true, []string{"eu"}},
		"privacy_notice_url":       {"http://www.example.com/privacy", "/privacy", "javascript:alert(1)", 7, []string{"https://www.example.com/privacy"}},
	} {
		t.Run(key, func(t *testing.T) {
			mona := superIn(t, tests.NewWithEnv(t, signingOnly(t, nil)))
			for _, value := range values {
				if res := mona.Send(http.MethodPut, platformSettings+"/"+key, map[string]any{"value": value, "revision": 0}, nil); res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, `"value"`) {
					t.Errorf("%s as %#v: %d %s", key, value, res.Status, res.Body)
				}
			}
			if got := preferencesOf(t, mona)[key]; got.Source != "server" || got.Revision != 0 {
				t.Errorf("%s was changed: %+v", key, got)
			}
			prefer(t, mona, key, accepted[key])
		})
	}
}

func Test_v1_admin_platformSetting_product_analytics_is_a_super_administrators(t *testing.T) {
	client := tests.NewWithEnv(t, signingOnly(t, nil))
	admin := signedInPerson(t, client, "admin@example.test")
	for _, key := range []string{"product_analytics", "product_analytics_key", "product_analytics_region", "privacy_notice_url"} {
		if res := admin.Send(http.MethodPut, platformSettings+"/"+key, map[string]any{"value": "", "revision": 0}, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s: an organization's administrator got %d: %s", key, res.Status, res.Body)
		}
	}
	if saved, err := db.SelectOne[int64](client.Context(), `select count(*) from public.platform_settings`); err != nil || saved != 0 {
		t.Errorf("%d saved, %v", saved, err)
	}
}
