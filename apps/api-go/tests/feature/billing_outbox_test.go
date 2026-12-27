package feature_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// An invoice's email and its charge, and a credit note's email, are queued with the
// change that owes them: when the queue refuses them, nothing is issued, and asking
// again issues it.
func Test_billing_jobs_are_queued_with_the_change_that_owes_them(t *testing.T) {
	const group = "invoice-issuing"
	for _, request := range []string{group + ".issue.covered", group + ".issue.january", group + ".credit.part"} {
		t.Run(request, func(t *testing.T) {
			client := tests.NewWithEnv(t, map[string]string{"STRIPE_SECRET": "sk_test_issuing", "STRIPE_WEBHOOK_SECRET": "whsec_issuing",
				"QUEUE_CONNECTION": "database"})
			tests.ExpectServerError(t)
			exec(t, client, recordedSQL(t, group+".setup"))
			people := billingBrowsers{guest: tests.NewBrowser(t, client.Client), asha: tests.NewBrowser(t, client.Client),
				mona: tests.NewBrowser(t, client.Client), rewrite: map[string]string{}}
			for _, browser := range []*tests.Browser{people.guest, people.asha, people.mona} {
				browser.Rewrite = people.rewrite
				browser.Clock = func(at time.Time) { client.TravelTo(at) }
			}
			mona := people.mona
			mona.Replay(group + ".login.manager.csrf-cookie")
			mona.Replay(group + ".login.manager")
			order := recordedOrder(t, group+".order")
			for _, name := range order[:slices.Index(order, request)] {
				switch {
				case strings.HasSuffix(name, ".two-step"):
					tests.Matches(t, name, mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, billingManagerSecret, 0)}, nil))
				case strings.Contains(name, ".guest"), strings.Contains(name, ".admin"):
				default:
					res := mona.Replay(name)
					if res.Status == http.StatusCreated {
						learnMadeUUID(t, name, []byte(res.Body), people.rewrite)
					}
				}
			}
			left := func() string {
				return value[string](t, client, `select concat_ws(' ', (select count(*) from public.billing_invoices where status = 'issued'),
					(select count(*) from public.billing_credit_notes), (select count(*) from public.billing_notices), (select count(*) from api_go.jobs))`)
			}
			before := left()
			exec(t, client, `alter table api_go.jobs add constraint refuse_jobs check (false) not valid`)

			recorded := tests.Recorded(t, request).Request
			var body any
			if len(recorded.Body) > 0 {
				body = json.RawMessage(recorded.Body)
			}
			if res := mona.Send(http.MethodPost, recorded.Path, body, nil); res.Status != http.StatusInternalServerError {
				t.Errorf("answered %d %s", res.Status, res.Body)
			}
			if after := left(); after != before {
				t.Errorf("issued invoices, credit notes, notices and jobs went from %s to %s", before, after)
			}

			exec(t, client, `alter table api_go.jobs drop constraint refuse_jobs`)
			if res := mona.Send(http.MethodPost, recorded.Path, body, nil); res.Status >= 300 {
				t.Fatalf("asked again: %d %s", res.Status, res.Body)
			}
			if after := left(); after == before {
				t.Errorf("asking again left %s", after)
			}
		})
	}
}
