package feature_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/domain/adapters"
	"app/tests"
)

const (
	lineMeters = acmeManagedPath + "/device-adapters/00000000-0000-4000-8000-0000000ad020" // adapter-reads.setup
	vendorAPI  = acmeManagedPath + "/device-adapters/00000000-0000-4000-8000-0000000ad040" // adapter-reads.setup
	recordedCA = "/contracts/firmware/fixtures/settings/test-ca.crt"
)

// batching is a batch of three sources of the line's meters: two that wait to be
// activated, and one between them and after them that is active.
type batching struct {
	t       *testing.T
	client  *laraveltest.Client
	manager *tests.Browser
	job     adapters.ActivateSources
}

func newBatching(t *testing.T) *batching {
	t.Helper()
	client, _ := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-sources-activate.setup"))
	b := &batching{t: t, client: client, manager: signedInPerson(t, client, "admin@example.test")}
	sources := []adapters.BatchSource{{UUID: "00000000-0000-4000-8000-0000000b1012", Name: "M-6"}, {UUID: "00000000-0000-4000-8000-0000000b1013", Name: "M-7"},
		{UUID: "00000000-0000-4000-8000-0000000ad025", Name: "M-1"}}
	asked := []any{}
	for _, source := range sources {
		asked = append(asked, map[string]any{"candidate_uuid": source.UUID, "name": source.Name})
	}
	res := b.manager.Send(http.MethodPost, lineMeters+"/candidates/activate", map[string]any{"sources": asked}, nil)
	answers(t, res, http.StatusAccepted)
	var queued struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(res.Body), &queued); err != nil {
		t.Fatal(err)
	}
	b.job = adapters.ActivateSources{Batch: queued.Data.UUID, Sources: sources, Adapter: 970041,
		Actor: value[int64](t, client, `select id from public.users where email = 'admin@example.test'`)}

	return b
}

// is fails the test unless the batch reads so (its status, then each source's outcome and
// message) and the data source has that many deployments queued.
func (b *batching) is(want string, deployments int64) {
	b.t.Helper()
	res := b.manager.Send(http.MethodGet, lineMeters+"/candidates/activations/"+b.job.Batch, nil, nil)
	answers(b.t, res, http.StatusOK)
	var read struct {
		Data struct {
			Status  string
			Results []struct {
				Outcome string
				Message *string
			}
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &read); err != nil {
		b.t.Fatal(err)
	}
	got := read.Data.Status
	for _, one := range read.Data.Results {
		got += ", " + one.Outcome
		if one.Message != nil {
			got += ": " + *one.Message
		}
	}
	if got != want {
		b.t.Errorf("the batch reads %q, not %q", got, want)
	}
	if queued := value[int64](b.t, b.client, `select count(*) from public.device_adapter_operations where device_adapter_id = 970041 and action = 'deploy' and status = 'queued'`); queued != deployments {
		b.t.Errorf("%d deployments are queued, not %d", queued, deployments)
	}
}

// A source the billing account's device limit refuses fails alone, with the reason: the
// sources after it are still activated, and the data source is deployed for those that were.
func Test_adapter_activation_batch_goes_on_past_the_device_limit(t *testing.T) {
	b := newBatching(t)
	exec(t, b.client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note)
		select 1, 'devices', count(*) + 1, 'One place left.' from public.devices d join public.organizations o on o.id = d.organization_id where o.billing_account_id = 1 and d.limit_place_at is not null`)
	limit := value[int64](t, b.client, `select value from public.billing_allowance_overrides where billing_account_id = 1 and kind = 'devices'`)
	if err := b.job.Handle(b.client.Context()); err != nil {
		t.Errorf("the batch failed: %v", err)
	}
	b.is(fmt.Sprintf("done, activated, failed: Your billing account's device limit (%d) is reached. Deactivate a device or contact the platform operator., already_active", limit), 1)
	if made := value[int64](t, b.client, `select count(*) from public.devices where name = 'M-7'`); made != 0 {
		t.Error("the refused source left a device")
	}
}

// A batch that stops for another reason still deploys the data source for the sources it
// had activated: until then their devices publish nothing.
func Test_adapter_activation_batch_that_fails_deploys_what_it_activated(t *testing.T) {
	b := newBatching(t)
	b.job.Sources[1].Name = strings.Repeat("M", 300) // more than the database keeps
	// As the worker carries it out.
	err := b.job.Handle(b.client.Context())
	if err == nil {
		t.Fatal("the batch did not fail")
	}
	if err := b.job.Failed(b.client.Context(), err); err != nil {
		t.Fatal(err)
	}
	b.is("failed, activated", 1)

	// Nothing was activated since the data source was last deployed.
	exec(t, b.client, `update public.device_adapter_operations set status = 'applied' where device_adapter_id = 970041;
		update public.device_adapters set status = 'running' where id = 970041`)
	b.client.Travel(time.Minute)
	b.job.Sources = b.job.Sources[1:]
	if err := b.job.Failed(b.client.Context(), errors.New("stopped")); err != nil {
		t.Fatal(err)
	}
	b.is("failed, activated", 0)
}

// polling is a polling source that was never deployed.
type polling struct {
	t       *testing.T
	client  *laraveltest.Client
	service *agreeable
	manager *tests.Browser
	asked   int
}

func newPolling(t *testing.T) *polling {
	t.Helper()
	client, service := newAgreeable(t, map[string]string{"DEVICE_MQTT_CA_FILE": tests.Root() + recordedCA})
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	exec(t, client, recordedSQL(t, "adapter-workers.setup"))
	exec(t, client, `update public.device_adapters set applied_revision_uuid = null, desired_revision_uuid = null, status = 'draft', poll_state = null where id = 970043`)

	return &polling{t: t, client: client, service: service, manager: signedInPerson(t, client, "admin@example.test")}
}

// back is a time that long ago, as the portal sends it.
func (p *polling) back(ago time.Duration) string {
	return p.client.Now().Add(-ago).UTC().Truncate(time.Second).Format(time.RFC3339)
}

// deploy asks for a deployment that starts polling at the time, or names none.
func (p *polling) deploy(start string) int {
	p.t.Helper()
	p.asked++

	return p.repeat(start)
}

// repeat asks for the last deployment again.
func (p *polling) repeat(start string) int {
	p.t.Helper()
	body := map[string]any{"request_uuid": fmt.Sprintf("b5c0ffee-0000-4000-8000-00000000f1%02d", p.asked), "draft_revision": 1}
	if start != "" {
		body["cursor_start_at"] = start
	}

	return p.manager.Send(http.MethodPost, vendorAPI+"/deploy", body, nil).Status
}

// sent is the job of the latest deployment and what it sent the runtime of the cursor.
func (p *polling) sent() string {
	p.t.Helper()
	if err := (adapters.DeployAdapter{Operation: p.latest()}).Handle(p.client.Context()); err != nil {
		p.t.Fatal(err)
	}
	var body struct {
		Cursor struct {
			Generation int
			StartAt    string `json:"start_at"`
		}
	}
	if err := json.Unmarshal([]byte(p.service.last["/deploy"]), &body); err != nil {
		p.t.Fatal(err)
	}

	return fmt.Sprintf("%d from %s", body.Cursor.Generation, strings.Replace(body.Cursor.StartAt, "+00:00", "Z", 1))
}

func (p *polling) latest() int64 {
	p.t.Helper()

	return value[int64](p.t, p.client, `select max(id) from public.device_adapter_operations where device_adapter_id = 970043`)
}

// fails is the latest deployment not confirmed by the runtime.
func (p *polling) fails() {
	p.t.Helper()
	if err := (adapters.DeployAdapter{Operation: p.latest()}).Failed(p.client.Context(), nil); err != nil {
		p.t.Fatal(err)
	}
}

// Where polling starts can be chosen again until the source has run: each choice is a
// generation of its own, which is what makes the runtime take it. A deployment that is
// refused, or asked for twice, chooses nothing.
func Test_polling_start_is_chosen_again_until_the_source_ran(t *testing.T) {
	const day = 24 * time.Hour
	t.Run("after a deployment that failed", func(t *testing.T) {
		p := newPolling(t)
		hour, week := p.back(time.Hour), p.back(7*day)
		if status := p.deploy(hour); status != http.StatusAccepted {
			t.Fatalf("the deployment answered %d", status)
		}
		if status := p.repeat(week); status != http.StatusAccepted {
			t.Errorf("the same request answered %d", status)
		}
		if status := p.deploy(week); status != http.StatusConflict {
			t.Errorf("a deployment beside another answered %d", status)
		}
		if got := value[string](t, p.client, `select cursor_generation || ' ' || to_char(cursor_start, 'YYYY-MM-DD"T"HH24:MI:SS"Z"') from public.device_adapters where id = 970043`); got != "1 "+hour {
			t.Errorf("the start is %s, not 1 %s", got, hour)
		}
		p.fails()
		// The same start, or none, leaves what was chosen.
		for _, start := range []string{hour, ""} {
			p.deploy(start)
			p.fails()
		}
		p.deploy(week)
		if got := p.sent(); got != "2 from "+week {
			t.Errorf("the runtime was sent %s, not 2 from %s", got, week)
		}
		// It runs now: only a reset moves it.
		p.deploy(p.back(2 * day))
		if got := p.sent(); got != "2 from "+week {
			t.Errorf("a source that runs was sent %s", got)
		}
	})
	t.Run("not after a run", func(t *testing.T) {
		p := newPolling(t)
		hour := p.back(time.Hour)
		p.deploy(hour)
		p.fails()
		// The runtime had taken the deployment, and says it polled.
		exec(t, p.client, `update public.device_adapters set poll_state = '{"state": "polling", "cursor": {"value": "2026-03-01T00:00:00Z"}}' where id = 970043`)
		p.deploy(p.back(7 * day))
		if got := p.sent(); got != "1 from "+hour {
			t.Errorf("a source that ran was sent %s", got)
		}
	})
	t.Run("not with a deployment that is refused", func(t *testing.T) {
		p := newPolling(t)
		exec(t, p.client, `update public.device_adapter_revisions set tested_at = null where id = 970054`)
		if status := p.deploy(p.back(time.Hour)); status != http.StatusUnprocessableEntity {
			t.Fatalf("an untested revision answered %d", status)
		}
		if generation := value[int64](t, p.client, `select cursor_generation from public.device_adapters where id = 970043`); generation != 0 {
			t.Errorf("the refused deployment left generation %d", generation)
		}
	})
}

// A start given in another time zone is the same moment in UTC.
func Test_polling_start_with_an_offset_is_kept_in_utc(t *testing.T) {
	p := newPolling(t)
	colombo := time.FixedZone("", 5*3600+30*60)
	at := p.client.Now().Add(-9 * time.Hour).Truncate(time.Second)
	p.deploy(at.In(colombo).Format(time.RFC3339))
	if got, want := p.sent(), "1 from "+at.UTC().Format(time.RFC3339); got != want {
		t.Errorf("the first deployment sent %s, not %s", got, want)
	}
	at = at.Add(-time.Hour)
	answers(t, p.manager.Send(http.MethodPost, vendorAPI+"/cursor", map[string]any{"request_uuid": "b5c0ffee-0000-4000-8000-00000000f1aa",
		"start_at": at.In(colombo).Format(time.RFC3339)}, nil), http.StatusAccepted)
	if got, want := p.sent(), "2 from "+at.UTC().Format(time.RFC3339); got != want {
		t.Errorf("the reset sent %s, not %s", got, want)
	}
}

// A certificate that is not PEM is refused as a key that is not.
func Test_v1_organizations_adapterConnections_RefuseACertificateThatIsNotPEM(t *testing.T) {
	client, _ := newAgreeable(t, nil)
	exec(t, client, recordedSQL(t, "adapter-reads.setup"))
	manager := signedInPerson(t, client, "admin@example.test")
	notPEM := map[string]any{"identity": "certificate", "user_certificate": "not a certificate", "user_private_key": "not a key"}
	connection := map[string]any{"name": "Roof BMS", "endpoint_url": "opc.tcp://roof.example.test:4840", "security_policy": "Basic256Sha256", "security_mode": "SignAndEncrypt"}
	for name, one := range notPEM {
		connection[name] = one
	}
	answers(t, manager.Send(http.MethodPost, acmeManagedPath+"/adapter-connections", connection, nil), http.StatusUnprocessableEntity, `{"message":"The user certificate and key must be PEM."}`)
	answers(t, manager.Send(http.MethodPut, floorConnection, connection, nil), http.StatusUnprocessableEntity, `{"message":"The user certificate and key must be PEM."}`)
	answers(t, manager.Send(http.MethodPut, floorConnection+"/write-sign-in", notPEM, nil), http.StatusUnprocessableEntity, `{"message":"The certificate and key must be PEM."}`)
}
