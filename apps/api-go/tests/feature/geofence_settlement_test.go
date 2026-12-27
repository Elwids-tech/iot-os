package feature_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/tests"
)

const (
	fencedPump  = "c354d3d8-bf57-42ce-a07a-1e09a3021d95"
	fencedMeter = "45038a8a-673a-4aea-abf5-bcf9f14d67dd"
)

// fencing is a geofence saved through the portal's API, with a runtime that compiles
// whatever it is sent and answers a deployment only when the test says so.
type fencing struct {
	t        *testing.T
	client   *laraveltest.Client
	asha     *tests.Browser
	acme     string
	fence    string
	revision int
	saves    int
	reports  int
}

func newFencing(t *testing.T) *fencing {
	t.Helper()

	return fencingOn(t, tests.NewWithEnv(t, fencingEnv(t)))
}

func fencingEnv(t *testing.T) map[string]string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked struct{ Workflow json.RawMessage }
		var graph struct {
			Nodes []struct {
				Config struct{ Binding json.RawMessage }
			}
		}
		if err := errors.Join(json.NewDecoder(r.Body).Decode(&asked), json.Unmarshal(asked.Workflow, &graph)); err != nil {
			w.WriteHeader(http.StatusBadRequest)

			return
		}
		// A geofence's rule is compiled to its binding; an automation to itself.
		definition := asked.Workflow
		if len(graph.Nodes) > 0 && graph.Nodes[0].Config.Binding != nil {
			definition = json.RawMessage(`{"binding":` + string(graph.Nodes[0].Config.Binding) + `}`)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"valid":true,"definition":%s,"definition_hash":"hash"}`, definition)
	}))
	t.Cleanup(server.Close)

	return map[string]string{"DEVICE_RUNTIME_URL": server.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken}
}

func fencingOn(t *testing.T, client *laraveltest.Client) *fencing {
	t.Helper()
	exec(t, client, recordedSQL(t, "fences.setup"))
	// Each binding is of what its device runs.
	exec(t, client, `update public.device_location_bindings b set generation = d.applied_generation from public.devices d where d.id = b.device_id and d.applied_generation is not null`)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")

	return &fencing{t: t, client: client, asha: asha, acme: value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)}
}

// save saves the geofence for the devices and answers its activation.
func (f *fencing) save(devices ...string) string {
	f.t.Helper()
	operation, res := f.saved(devices...)
	if res.Status != http.StatusAccepted {
		f.t.Fatalf("the save answered %d %s", res.Status, res.Body)
	}
	f.revision++
	f.fence = value[string](f.t, f.client, `select uuid::text from public.geofences where name = 'Yard'`)

	return operation
}

// saved asks for the save, and says what it was answered.
func (f *fencing) saved(devices ...string) (string, *webtest.Response) {
	f.t.Helper()
	f.saves++
	operation := fmt.Sprintf("00000000-0000-4000-8000-0000000fc%03d", f.saves)
	assignments := []any{}
	for _, device := range devices {
		assignments = append(assignments, map[string]any{"device_uuid": device,
			"policy": map[string]any{"outside_for_seconds": 60, "max_gap_seconds": 300, "minimum_samples": 2, "uncertainty_metres": 10}})
	}
	method, path := http.MethodPost, "/api/v1/organizations/"+f.acme+"/geofences"
	if f.fence != "" {
		method, path = http.MethodPut, path+"/"+f.fence
	}

	return operation, f.asha.Send(method, path, map[string]any{"operation_uuid": operation, "expected_revision": f.revision, "name": "Yard",
		"geometry":    map[string]any{"type": "Polygon", "coordinates": []any{[]any{[]any{79.85, 6.92}, []any{79.86, 6.92}, []any{79.86, 6.93}, []any{79.85, 6.92}}}},
		"assignments": assignments}, nil)
}

const fenceItem = `from public.geofence_activation_items i join public.geofence_activation_batches b on b.id = i.geofence_activation_batch_id
	where b.uuid = ? and i.device_uuid = ?`

// answered is the runtime's report of the deployment the activation asked for the device.
func (f *fencing) answered(activation, device, status, diagnostic string) {
	f.t.Helper()
	f.reported(f.acme, value[string](f.t, f.client, `select i.operation_uuid::text `+fenceItem, activation, device), status, diagnostic)
}

// reported is the runtime's report of a deployment of the organization.
func (f *fencing) reported(organization, operation, status, diagnostic string) {
	f.t.Helper()
	f.reports++
	payload := map[string]any{"organization_uuid": organization, "operation_uuid": operation, "status": status, "diagnostic": nil,
		"rule_uuid":  value[string](f.t, f.client, `select w.uuid::text from public.automation_deployments d join public.automation_workflows w on w.id = d.automation_workflow_id where d.uuid = ?`, operation),
		"generation": value[int64](f.t, f.client, `select generation from public.automation_deployments where uuid = ?`, operation),
		"target":     value[string](f.t, f.client, `select target from public.automation_deployments where uuid = ?`, operation)}
	if diagnostic != "" {
		payload["diagnostic"] = diagnostic
	}
	res := tests.NewBrowser(f.t, f.client.Client).Send(http.MethodPost, "/api/internal/devices/events",
		map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-0000000fd%03d", f.reports), "type": "workflow.deployment.v1", "payload": payload}, asRuntime)
	if res.Status != http.StatusOK {
		f.t.Fatalf("the report answered %d %s", res.Status, res.Body)
	}
}

// unread leaves the deployment answered and nothing else, as an activation answered
// before answers were settled as they arrive.
func (f *fencing) unread(activation, device, status string) {
	f.t.Helper()
	operation := value[string](f.t, f.client, `select i.operation_uuid::text `+fenceItem, activation, device)
	exec(f.t, f.client, `update public.automation_deployments set status = ? where uuid = ?`, status, operation)
	exec(f.t, f.client, `update public.automation_workflows set pending_operation_uuid = null where pending_operation_uuid = ?`, operation)
}

// read reads the activation and answers its status.
func (f *fencing) read(activation string) string {
	f.t.Helper()
	res := f.asha.Send(http.MethodGet, "/api/v1/organizations/"+f.acme+"/geofences/"+f.fence+"/activations/"+activation, nil, nil)
	var answer struct{ Data struct{ Status string } }
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil || res.Status != http.StatusOK {
		f.t.Fatalf("the activation answered %d %s", res.Status, res.Body)
	}

	return answer.Data.Status
}

func (f *fencing) retry(activation, device string, status int) {
	f.t.Helper()
	path := fmt.Sprintf("/api/v1/organizations/%s/geofences/%s/activations/%s/items/%d/retry", f.acme, f.fence, activation,
		value[int64](f.t, f.client, `select i.id `+fenceItem, activation, device))
	if res := f.asha.Send(http.MethodPost, path, nil, nil); res.Status != status {
		f.t.Fatalf("the retry answered %d %s", res.Status, res.Body)
	}
}

// is fails the test unless the device's assignment stands so: its status, the revision
// applied of the one wanted, and its diagnostic; "none" when the geofence has none.
func (f *fencing) is(when, device, want string) {
	f.t.Helper()
	got := value[string](f.t, f.client, `select coalesce((select a.status || ' ' || coalesce(a.applied_geofence_revision::text, '-') || '/' || a.desired_geofence_revision || coalesce(' ' || a.diagnostic, '')
		from public.geofence_assignments a join public.geofences g on g.id = a.geofence_id join public.device_location_bindings b on b.id = a.device_location_binding_id
		join public.devices d on d.id = b.device_id where g.name = 'Yard' and d.uuid = ?), 'none')`, device)
	if got != want {
		f.t.Errorf("%s the assignment is %q, not %q", when, got, want)
	}
}

func (f *fencing) stored(when, activation, want string) {
	f.t.Helper()
	if got := value[string](f.t, f.client, `select status from public.geofence_activation_batches where uuid = ?`, activation); got != want {
		f.t.Errorf("%s the activation is kept as %s, not %s", when, got, want)
	}
}

// What the runtime answers stands on the geofence without anybody reading the
// activation: turned on, refused, and turned off.
func Test_geofence_activation_settles_when_the_runtime_answers(t *testing.T) {
	f := newFencing(t)
	first := f.save(fencedPump, fencedMeter)
	f.is("once saved", fencedPump, "pending -/1")
	f.answered(first, fencedPump, "succeeded", "")
	f.is("turned on", fencedPump, "active 1/1")
	f.is("still waiting", fencedMeter, "pending -/1")
	f.stored("with one answered", first, "pending")
	f.answered(first, fencedMeter, "failed", "binding_changed")
	f.is("refused", fencedMeter, "failed -/1 binding_changed")
	f.stored("with one refused", first, "partial_failure")

	second := f.save(fencedPump)
	f.is("taken off", fencedMeter, "removing -/2 binding_changed")
	f.answered(second, fencedMeter, "succeeded", "")
	f.is("turned off", fencedMeter, "none")
	f.answered(second, fencedPump, "succeeded", "")
	f.is("turned on again", fencedPump, "active 2/2")
	f.stored("with all answered", second, "succeeded")
	if status := f.read(second); status != "succeeded" {
		t.Errorf("the activation reads %s", status)
	}
}

// Reading an older activation says how it went and leaves the geofence as it is.
func Test_geofence_older_activation_read_again_changes_nothing(t *testing.T) {
	t.Run("a refused revision stays refused", func(t *testing.T) {
		f := newFencing(t)
		first := f.save(fencedPump)
		f.answered(first, fencedPump, "succeeded", "")
		f.read(first)
		second := f.save(fencedPump)
		f.answered(second, fencedPump, "failed", "definition refused")
		f.read(second)
		if status := f.read(first); status != "succeeded" {
			t.Errorf("the older activation reads %s", status)
		}
		f.is("after the older activation is read", fencedPump, "failed 1/2 definition refused")
	})
	for _, last := range []struct{ status, want string }{{"succeeded", "active 3/3"}, {"pending", "pending -/3"}} {
		t.Run("a device added back stays while its activation is "+last.status, func(t *testing.T) {
			f := newFencing(t)
			f.unread(f.save(fencedPump, fencedMeter), fencedMeter, "failed")
			removal := f.save(fencedPump)
			f.unread(removal, fencedMeter, "succeeded")
			again := f.save(fencedPump, fencedMeter)
			if last.status != "pending" {
				f.answered(again, fencedMeter, last.status, "")
				f.read(again)
			}
			f.read(removal)
			f.is("after the removal is read", fencedMeter, last.want)
		})
	}
}

// An activation answered before answers were settled as they arrive is settled by
// whoever reads it first.
func Test_geofence_activation_answered_earlier_settles_when_read(t *testing.T) {
	f := newFencing(t)
	first := f.save(fencedPump)
	f.unread(first, fencedPump, "succeeded")
	f.is("unread", fencedPump, "pending -/1")
	if status := f.read(first); status != "succeeded" {
		t.Errorf("the activation reads %s", status)
	}
	f.is("read", fencedPump, "active 1/1")
}

// A device added back while its removal waits for the runtime cannot be asked for yet:
// the removal's answer leaves the assignment for the retry.
func Test_geofence_device_added_back_during_its_removal_is_kept(t *testing.T) {
	f := newFencing(t)
	first := f.save(fencedPump, fencedMeter)
	f.answered(first, fencedPump, "succeeded", "")
	f.answered(first, fencedMeter, "succeeded", "")
	removal := f.save(fencedPump)
	again := f.save(fencedPump, fencedMeter)
	f.is("added back too soon", fencedMeter, "failed 1/3 "+fenceWaits)
	f.answered(removal, fencedMeter, "succeeded", "")
	f.read(removal)
	f.is("once the removal is confirmed", fencedMeter, "failed 1/3 "+fenceWaits)
	f.retry(again, fencedMeter, http.StatusOK)
	f.answered(again, fencedMeter, "succeeded", "")
	f.is("retried", fencedMeter, "active 3/3")
}

// A failed item of an older activation deploys the geofence as it is now, so its answer
// is the assignment's; refused before it is asked, it says nothing of the newer one.
func Test_geofence_older_activation_retried(t *testing.T) {
	f := newFencing(t)
	first := f.save(fencedPump)
	f.answered(first, fencedPump, "failed", "first")
	second := f.save(fencedPump)
	f.answered(second, fencedPump, "failed", "second")
	f.retry(first, fencedPump, http.StatusOK)
	f.answered(first, fencedPump, "succeeded", "")
	f.is("the older one retried", fencedPump, "active 2/2")

	third := f.save(fencedPump)
	f.answered(third, fencedPump, "succeeded", "")
	exec(t, f.client, `update public.devices set applied_generation = applied_generation + 1 where uuid = ?`, fencedPump)
	f.retry(second, fencedPump, http.StatusOK)
	f.is("the older one refused", fencedPump, "active 3/3")
	if status := f.read(second); status != "partial_failure" {
		t.Errorf("the refused retry reads %s", status)
	}
}

const fenceWaits = "Wait for the pending deployment."

// Someone who reads the geofence can tell a device that could not be taken off from one
// whose rule could not be turned on: both are failed.
func Test_geofence_says_what_was_asked_of_a_failed_assignment(t *testing.T) {
	f := newFencing(t)
	targets := func(when, want string) {
		t.Helper()
		var read struct {
			Data struct {
				Assignments []struct {
					Status, Target string
					Device         struct{ UUID string }
				}
			}
		}
		res := f.asha.Send(http.MethodGet, "/api/v1/organizations/"+f.acme+"/geofences/"+f.fence, nil, nil)
		if err := json.Unmarshal([]byte(res.Body), &read); err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, one := range read.Data.Assignments {
			name := map[string]string{fencedPump: "pump", fencedMeter: "meter"}[one.Device.UUID]
			got = append(got, name+" "+one.Status+" "+one.Target)
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s the assignments are %q, not %q", when, strings.Join(got, ", "), want)
		}
	}
	first := f.save(fencedPump, fencedMeter)
	targets("once saved", "pump pending active, meter pending active")
	f.answered(first, fencedPump, "succeeded", "")
	f.answered(first, fencedMeter, "failed", "binding_changed")
	targets("when a rule was refused", "pump active active, meter failed active")
	f.retry(first, fencedMeter, http.StatusOK)
	f.answered(first, fencedMeter, "succeeded", "")
	removal := f.save(fencedPump)
	targets("while it is taken off", "pump pending active, meter removing inactive")
	f.answered(removal, fencedPump, "succeeded", "")
	f.answered(removal, fencedMeter, "failed", "definition refused")
	targets("when its removal was refused", "pump active active, meter failed inactive")
	f.save(fencedPump, fencedMeter)
	targets("once it is added back", "pump pending active, meter pending active")
}

// A removal the runtime confirms is over, though the geofence was saved without the
// device again meanwhile and that second removal was refused.
func Test_geofence_removal_confirmed_after_another_was_refused(t *testing.T) {
	for name, between := range map[string][]string{"saved again": nil, "added back and removed again": {fencedPump, fencedMeter}} {
		t.Run(name, func(t *testing.T) {
			f := newFencing(t)
			first := f.save(fencedPump, fencedMeter)
			f.answered(first, fencedPump, "succeeded", "")
			f.answered(first, fencedMeter, "succeeded", "")
			removal := f.save(fencedPump)
			if between != nil {
				f.save(between...)
			}
			f.save(fencedPump)
			f.is("removed again too soon", fencedMeter, fmt.Sprintf("failed 1/%d %s", f.revision, fenceWaits))
			f.answered(removal, fencedMeter, "succeeded", "")
			f.is("once the removal is confirmed", fencedMeter, "none")
		})
	}
}

// foreign has a person of an organization make an automation there and deploy it under an
// operation UUID of their choice, which the runtime then confirms.
func (f *fencing) foreign(email, slug, operation, target string) {
	f.t.Helper()
	organization := value[string](f.t, f.client, `select uuid::text from public.organizations where slug = ?`, slug)
	exec(f.t, f.client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select r.id, 'App\Domain\Shared\Models\User', u.id, o.id from public.organizations o join public.roles r on r.organization_id = o.id and r.name = 'organization-admin', public.users u
		where o.slug = ? and u.email = ? on conflict do nothing`, slug, email)
	exec(f.t, f.client, `insert into public.automation_settings (organization_id, enabled, stopped) select id, true, false from public.organizations where slug = ?
		on conflict (organization_id) do update set enabled = true`, slug)
	person := browserOf(f.t, f.client, email)
	res := person.Send(http.MethodPost, "/api/v1/organizations/"+organization+"/workflows", map[string]any{"name": "Elsewhere",
		"workflow": map[string]any{"schema_version": "automation-workflow.v2", "bindings": []any{}, "edges": []any{},
			"nodes": []any{map[string]any{"id": "one", "type": "source.parameter.v1", "config": map[string]any{}}, map[string]any{"id": "two", "type": "action.alert.v1", "config": map[string]any{}}}}}, nil)
	answers(f.t, res, http.StatusCreated)
	var made struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(res.Body), &made); err != nil {
		f.t.Fatal(err)
	}
	answers(f.t, person.Send(http.MethodPost, "/api/v1/organizations/"+organization+"/workflows/"+made.Data.UUID+"/deployments",
		map[string]any{"operation_uuid": operation, "target_state": target, "draft_revision": 1, "expected_generation": 0}, nil), http.StatusAccepted)
	f.reported(organization, operation, "succeeded", "")
}

// item is the activation's item for the device as the API shows it: its operation and
// its status.
func (f *fencing) item(activation, device string) (operation, status string) {
	f.t.Helper()
	res := f.asha.Send(http.MethodGet, "/api/v1/organizations/"+f.acme+"/geofences/"+f.fence+"/activations/"+activation, nil, nil)
	answers(f.t, res, http.StatusOK)
	var answer struct {
		Data struct {
			Items []struct {
				DeviceUUID    string `json:"device_uuid"`
				OperationUUID string `json:"operation_uuid"`
				Status        string
			}
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
		f.t.Fatal(err)
	}
	for _, item := range answer.Data.Items {
		if item.DeviceUUID == device {
			return item.OperationUUID, item.Status
		}
	}
	f.t.Fatalf("the activation has no item for %s: %s", device, res.Body)

	return "", ""
}

// A person chooses the operation UUID of an automation they deploy. One that names an
// item of a geofence settles nothing there: not from another organization, and not from
// another automation of the same one.
func Test_geofence_item_is_settled_by_its_own_deployment_alone(t *testing.T) {
	for _, from := range []struct{ email, slug string }{{"nobody@example.test", "harbour-shop"}, {"admin@example.test", "acme-manufacturing"}} {
		for _, target := range []string{"active", "inactive"} {
			t.Run(from.slug+" "+target, func(t *testing.T) {
				f := newFencing(t)
				f.save(fencedPump)
				refused := f.save(fencedPump)
				operation, _ := f.item(refused, fencedPump)
				f.foreign(from.email, from.slug, operation, target)
				if _, status := f.item(refused, fencedPump); status != "failed" {
					t.Errorf("the refused item reads %s", status)
				}
				f.is("after the other deployment", fencedPump, "failed -/2 "+fenceWaits)
			})
		}
	}
	t.Run("the geofence's own automation turned off", func(t *testing.T) {
		f := newFencing(t)
		first := f.save(fencedPump)
		refused := f.save(fencedPump)
		f.answered(first, fencedPump, "succeeded", "")
		operation, _ := f.item(refused, fencedPump)
		rule := value[string](t, f.client, `select w.uuid::text from public.automation_workflows w join public.geofence_assignments a on a.automation_workflow_id = w.id
			join public.geofences g on g.id = a.geofence_id where g.name = 'Yard'`)
		answers(t, f.asha.Send(http.MethodPost, "/api/v1/organizations/"+f.acme+"/workflows/"+rule+"/deployments",
			map[string]any{"operation_uuid": operation, "target_state": "inactive", "draft_revision": 2, "expected_generation": 1}, nil), http.StatusAccepted)
		f.reported(f.acme, operation, "succeeded", "")
		if _, status := f.item(refused, fencedPump); status != "failed" {
			t.Errorf("the refused item reads %s", status)
		}
		f.is("turned off elsewhere", fencedPump, "failed -/2 "+fenceWaits)
	})
	t.Run("the assignment is gone", func(t *testing.T) {
		f := newFencing(t)
		first := f.save(fencedPump, fencedMeter)
		f.answered(first, fencedMeter, "succeeded", "")
		removal := f.save(fencedPump)
		refused := f.save(fencedPump)
		f.answered(removal, fencedMeter, "succeeded", "")
		f.is("removed", fencedMeter, "none")
		operation, _ := f.item(refused, fencedMeter)
		f.foreign("nobody@example.test", "harbour-shop", operation, "inactive")
		if _, status := f.item(refused, fencedMeter); status != "failed" {
			t.Errorf("the refused item reads %s", status)
		}
	})
}

// A failed removal of a device added back since is not asked again: it would turn off
// what the geofence now wants.
func Test_geofence_old_removal_of_a_device_added_back_is_not_retried(t *testing.T) {
	f := newFencing(t)
	first := f.save(fencedPump, fencedMeter)
	f.answered(first, fencedPump, "succeeded", "")
	f.answered(first, fencedMeter, "succeeded", "")
	removal := f.save(fencedPump)
	f.answered(removal, fencedMeter, "failed", "definition refused")
	again := f.save(fencedPump, fencedMeter)
	f.answered(again, fencedMeter, "succeeded", "")
	f.retry(removal, fencedMeter, http.StatusConflict)
	f.is("after the retry", fencedMeter, "active 3/3")
	if _, status := f.item(removal, fencedMeter); status != "failed" {
		t.Errorf("the old removal reads %s", status)
	}
}

// A save and the runtime's report of the same device can each hold what the other waits
// for: the report its automation and then the organization its audit names, the save the
// organization first. The save is tried again.
func Test_geofence_save_survives_a_deadlock_with_a_report(t *testing.T) {
	client, owner := tests.NewCommitted(t, fencingEnv(t))
	f := fencingOn(t, client)
	first := f.save(fencedPump)
	f.answered(first, fencedPump, "succeeded", "")
	ctx := context.Background()
	connect := func() *pgx.Conn {
		conn, err := pgx.Connect(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(ctx) })

		return conn
	}
	holder, watcher := connect(), connect()
	report, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer report.Rollback(ctx)
	if _, err := report.Exec(ctx, `select 1 from public.automation_workflows w join public.geofence_assignments a on a.automation_workflow_id = w.id
		join public.geofences g on g.id = a.geofence_id where g.name = 'Yard' for update of w, a`); err != nil {
		t.Fatal(err)
	}
	answered := make(chan *webtest.Response, 1)
	go func() {
		_, res := f.saved(fencedPump)
		answered <- res
	}()
	for tries, waiting := 0, 0; waiting == 0; tries++ {
		if err := watcher.QueryRow(ctx, `select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if tries == 500 {
			t.Fatal("the save never waited for the report")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The save waited first, so the database ends it and not the report.
	if _, err := report.Exec(ctx, `select 1 from public.organizations where uuid = $1 for key share`, f.acme); err != nil {
		t.Fatal(err)
	}
	if err := report.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	answers(t, <-answered, http.StatusAccepted)
	f.is("saved after the deadlock", fencedPump, "pending 1/2")
	if got := value[string](t, client, `select g.revision || ' ' || count(*) from public.geofences g join public.geofence_activation_batches b on b.geofence_id = g.id where g.name = 'Yard' group by g.revision`); got != "2 2" {
		t.Errorf("the geofence's revision and activations are %s", got)
	}
}
