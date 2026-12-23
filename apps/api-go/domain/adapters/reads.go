package adapters

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// What a person reads of an organization's data sources (spec 041, T065): the PHP
// application's AdapterController, PollingController, WebhookController and
// AdapterConnectionController, the parts that change nothing.

// allowed answers as the controllers' `authorize` does: 404 where adapters are off or
// the path's record belongs to another organization, 403 without each permission.
// Nil means go on.
func allowed(r *web.Request, parameter string, permissions ...string) *web.Response {
	if !settings.From(r.Context()).Adapters {
		return api.Message(http.StatusNotFound, "")
	}
	in := access.In(r.Context())
	if parameter != "" {
		if bound := in.BoundAt(parameter); bound == nil || bound.OrganizationID != in.OrganizationID {
			return api.Message(http.StatusNotFound, "")
		}
	}
	for _, permission := range permissions {
		if refused := access.Authorize(r.Context(), permission); refused != nil {
			return refused
		}
	}

	return nil
}

// pathAdapter is the data source the path names; allowed has checked it is here.
func pathAdapter(r *web.Request) (*adapterRow, error) {
	adapter, err := adapterByID(r.Context(), access.In(r.Context()).BoundAt("adapter").ID)
	if err == nil && adapter == nil {
		err = errGone
	}

	return adapter, err
}

var errGone = &answer{status: http.StatusNotFound, message: ""}

// queryFields are the query's fields as Laravel's middleware leaves them.
func queryFields(r *web.Request) *php.Object {
	fields := php.NewObject()
	for name, values := range r.URL.Query() {
		fields.Set(name, input.Trimmed(values[len(values)-1]))
	}

	return fields
}

// devicePermissions are the capabilities DeviceAuthorization::capabilities names.
var devicePermissions = [][2]string{
	{"view", authorization.DeviceView}, {"manage", authorization.DeviceManage}, {"connections", authorization.DeviceConnections},
	{"activate", authorization.DeviceActivate}, {"command", authorization.DeviceCommand}, {"move", authorization.DeviceMove},
	{"write_access", authorization.DeviceWriteAccess}, {"release_override", authorization.DeviceReleaseOverride},
}

// Index answers GET /v1/organizations/{organization}/device-adapters.
func Index(r *web.Request) *web.Response {
	if refused := allowed(r, "", authorization.DeviceView); refused != nil {
		return refused
	}
	ctx, in, now := r.Context(), access.In(r.Context()), date.Now(r.Context())
	adapters, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters where organization_id = ?
		order by created_at desc, id desc limit 100`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	listed := php.List{}
	for i := range adapters {
		adapter := &adapters[i]
		profile, err := db.SelectOne[string](ctx, `select p.name from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where a.id = ?`, adapter.ArtifactID)
		if err != nil {
			return web.Fail(err)
		}
		webhook, err := webhookSummary(ctx, adapter, now)
		if err != nil {
			return web.Fail(err)
		}
		polling, err := pollingSummary(ctx, adapter)
		if err != nil {
			return web.Fail(err)
		}
		reason, err := inUse(ctx, adapter)
		if err != nil {
			return web.Fail(err)
		}
		row := php.NewObject()
		row.Set("uuid", adapter.UUID)
		row.Set("name", adapter.Name)
		row.Set("status", adapter.Status)
		row.Set("source", decoded(&adapter.Source))
		row.Set("health", decoded(adapter.Health))
		row.Set("diagnostic", textOrNull(adapter.Diagnostic))
		row.Set("profile_name", profile)
		row.Set("source_state", sourceState(adapter, webhook, polling, now))
		row.Set("deletable", reason == nil)
		listed = append(listed, row)
	}
	tenants, err := db.Select[struct {
		UUID       string
		Status     string
		BrokerURL  *string
		Diagnostic *string
	}](ctx, `select uuid::text as uuid, status, broker_url, diagnostic from public.device_adapter_tenants where organization_id = ? limit 1`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	var tenant php.Value
	if len(tenants) > 0 {
		found := php.NewObject()
		found.Set("uuid", tenants[0].UUID)
		found.Set("status", tenants[0].Status)
		found.Set("broker_url", textOrNull(tenants[0].BrokerURL))
		found.Set("diagnostic", textOrNull(tenants[0].Diagnostic))
		tenant = found
	}
	capabilities := php.NewObject()
	for _, permission := range devicePermissions {
		capabilities.Set(permission[0], in.Can(permission[1]))
	}
	out := php.NewObject()
	out.Set("data", listed)
	out.Set("webhooks_available", webhookAvailable(ctx))
	out.Set("tenant", tenant)
	out.Set("capabilities", capabilities)

	return answerWith(out)
}

// answerWith writes a PHP array as the answer's JSON.
func answerWith(value php.Value) *web.Response {
	return web.Text(string(php.Encode(value))).WithHeader("Content-Type", "application/json")
}

// data is `['data' => $value]`.
func data(value php.Value) *web.Response {
	out := php.NewObject()
	out.Set("data", value)

	return answerWith(out)
}

// Profiles answers GET .../device-adapter-profiles: the device types a data source can
// be built from.
func Profiles(r *web.Request) *web.Response {
	if refused := allowed(r, "", authorization.DeviceView); refused != nil {
		return refused
	}
	artifacts, err := db.Select[struct {
		UUID       string
		Name       string
		Revision   int64
		Definition string
	}](r.Context(), `select a.uuid::text as uuid, p.name, a.revision, a.definition::text as definition
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id
		where p.organization_id = ? and p.status <> 'archived' and p.deleted_at is null
		order by a.created_at desc, a.id desc limit 100`, access.In(r.Context()).OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	listed := php.List{}
	for _, artifact := range artifacts {
		row := php.NewObject()
		row.Set("uuid", artifact.UUID)
		row.Set("name", artifact.Name)
		row.Set("revision", php.Int(artifact.Revision))
		row.Set("definition", decoded(&artifact.Definition))
		listed = append(listed, row)
	}

	return data(listed)
}

// Show answers GET .../device-adapters/{adapter}.
func Show(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceView); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	view, err := adapterView(r.Context(), adapter, date.Now(r.Context()))
	if err != nil {
		return web.Fail(err)
	}
	if view == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.AdapterRevision+"].")
	}

	return data(view)
}

// failed answers a refusal carried as an error, or fails.
func failed(err error) *web.Response {
	if refusal, isAnswer := err.(*answer); isAnswer {
		return api.Message(refusal.status, refusal.message)
	}

	return web.Fail(err)
}

// Credentials answers GET .../device-adapters/{adapter}/credentials.
func Credentials(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	credentials, err := db.Select[struct {
		UUID      string
		Name      string
		Username  string
		RevokedAt *time.Time
	}](r.Context(), `select uuid::text as uuid, name, username, revoked_at from public.device_adapter_credentials where device_adapter_id = ?
		order by created_at desc, id desc limit 100`, access.In(r.Context()).BoundAt("adapter").ID)
	if err != nil {
		return web.Fail(err)
	}
	listed := php.List{}
	for _, credential := range credentials {
		row := php.NewObject()
		row.Set("uuid", credential.UUID)
		row.Set("name", credential.Name)
		row.Set("username", credential.Username)
		row.Set("revoked_at", stampOrNull(credential.RevokedAt))
		listed = append(listed, row)
	}

	return data(listed)
}

// Proposals answers GET .../device-adapters/{adapter}/proposals: what the assistant
// proposed to this person, as the model writes itself.
func Proposals(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceManage); refused != nil {
		return refused
	}
	in := access.In(r.Context())
	proposals, err := db.Select[struct {
		ID              int64
		UUID            string
		DeviceAdapterID *int64
		ConversationID  string
		UserID          int64
		DraftRevision   *int64
		Code            *string
		Summary         string
		Evidence        string
		ContentHash     string
		Status          string
		CreatedAt       *time.Time
		UpdatedAt       *time.Time
		OrganizationID  *int64
		Kind            string
		Name            *string
		ArtifactUUID    *string
		Source          *string
		Fixtures        *string
		RemovedFixtures *string
	}](r.Context(), `select id, uuid::text as uuid, device_adapter_id, conversation_id::text as conversation_id, user_id, draft_revision, code, summary,
		evidence::text as evidence, content_hash, status, created_at, updated_at, organization_id, kind, name, artifact_uuid::text as artifact_uuid,
		source::text as source, fixtures::text as fixtures, removed_fixtures::text as removed_fixtures
		from public.device_adapter_proposals where device_adapter_id = ? and user_id = ? order by created_at desc, id desc limit 30`, in.BoundAt("adapter").ID, in.User.ID)
	if err != nil {
		return web.Fail(err)
	}
	number := func(value *int64) php.Value {
		if value == nil {
			return nil
		}

		return php.Int(*value)
	}
	listed := php.List{}
	for _, proposal := range proposals {
		row := php.NewObject()
		row.Set("id", php.Int(proposal.ID))
		row.Set("uuid", proposal.UUID)
		row.Set("device_adapter_id", number(proposal.DeviceAdapterID))
		row.Set("conversation_id", proposal.ConversationID)
		row.Set("user_id", php.Int(proposal.UserID))
		row.Set("draft_revision", number(proposal.DraftRevision))
		row.Set("code", textOrNull(proposal.Code))
		row.Set("summary", proposal.Summary)
		row.Set("evidence", decoded(&proposal.Evidence))
		row.Set("content_hash", proposal.ContentHash)
		row.Set("status", proposal.Status)
		row.Set("created_at", stampOrNull(proposal.CreatedAt))
		row.Set("updated_at", stampOrNull(proposal.UpdatedAt))
		row.Set("organization_id", number(proposal.OrganizationID))
		row.Set("kind", proposal.Kind)
		row.Set("name", textOrNull(proposal.Name))
		row.Set("artifact_uuid", textOrNull(proposal.ArtifactUUID))
		row.Set("source", decoded(proposal.Source))
		row.Set("fixtures", decoded(proposal.Fixtures))
		row.Set("removed_fixtures", decoded(proposal.RemovedFixtures))
		listed = append(listed, row)
	}

	return data(listed)
}

// PollRuns answers GET .../device-adapters/{adapter}/poll-runs: the last twenty runs
// and what polling does now.
func PollRuns(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceView); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	runs, err := db.Select[struct {
		UUID         string
		RunID        string
		Outcome      string
		HTTPStatus   *int64
		Pages        int64
		Records      int64
		Published    int64
		Failed       int64
		Duplicates   int64
		CursorBefore *string
		CursorAfter  *string
		Error        *string
		StartedAt    *time.Time
		FinishedAt   *time.Time
		NextAttempt  *time.Time
	}](r.Context(), `select uuid::text as uuid, run_id, outcome, http_status, pages, records, published, failed, duplicates, cursor_before, cursor_after, error,
		started_at, finished_at, next_attempt_at as next_attempt from public.device_adapter_poll_runs where device_adapter_id = ?
		order by started_at desc, id desc limit 20`, adapter.ID)
	if err != nil {
		return web.Fail(err)
	}
	listed := php.List{}
	for _, run := range runs {
		row := php.NewObject()
		row.Set("uuid", run.UUID)
		row.Set("run_id", run.RunID)
		row.Set("outcome", run.Outcome)
		if run.HTTPStatus == nil {
			row.Set("http_status", nil)
		} else {
			row.Set("http_status", php.Int(*run.HTTPStatus))
		}
		for _, count := range []struct {
			key   string
			value int64
		}{{"pages", run.Pages}, {"records", run.Records}, {"published", run.Published}, {"failed", run.Failed}, {"duplicates", run.Duplicates}} {
			row.Set(count.key, php.Int(count.value))
		}
		row.Set("cursor_before", textOrNull(run.CursorBefore))
		row.Set("cursor_after", textOrNull(run.CursorAfter))
		row.Set("error", textOrNull(run.Error))
		row.Set("started_at", isoOrNull(run.StartedAt))
		row.Set("finished_at", isoOrNull(run.FinishedAt))
		row.Set("next_attempt_at", isoOrNull(run.NextAttempt))
		listed = append(listed, row)
	}
	polling, err := pollingSummary(r.Context(), adapter)
	if err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("data", listed)
	if polling == nil {
		out.Set("polling", nil)
	} else {
		out.Set("polling", polling)
	}

	return answerWith(out)
}

// Webhook answers GET .../device-adapters/{adapter}/webhook: a webhook source's address,
// how it checks deliveries, its secrets and what it received.
func Webhook(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceView); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	if adapter.sourceType() != "webhook" {
		return api.Message(http.StatusNotFound, "")
	}
	ctx, now := r.Context(), date.Now(r.Context())
	webhook, err := webhookSummary(ctx, adapter, now)
	if err != nil {
		return web.Fail(err)
	}
	secrets, err := webhookSecrets(ctx, adapter.ID, now)
	if err != nil {
		return web.Fail(err)
	}
	day, week, err := outcomeCounts(ctx, adapter, now)
	if err != nil {
		return web.Fail(err)
	}
	asObject := func(counts *php.Object) json.RawMessage {
		if len(counts.Keys) == 0 {
			return json.RawMessage(`{}`)
		}

		return raw(counts)
	}
	body := map[string]any{"data": map[string]any{
		"ingest_url": raw(get(webhook, "ingest_url")), "auth": raw(get(adapter.source(), "auth")), "state": raw(get(webhook, "state")),
		"secrets": raw(secrets), "counts": map[string]any{"24h": asObject(day), "7d": asObject(week)},
	}}

	return web.JSON(body)
}

// webhookSecrets are a webhook source's last twenty secrets as WebhookSecret::view
// writes them: never the secret.
func webhookSecrets(ctx context.Context, adapter int64, now time.Time) (php.List, error) {
	return secretViews(ctx, `s.device_adapter_id = ?`, []any{adapter}, now)
}

// secretViews are the secrets the condition picks, newest first, twenty at most.
func secretViews(ctx context.Context, condition string, args []any, now time.Time) (php.List, error) {
	secrets, err := db.Select[struct {
		UUID        string
		Label       string
		Origin      string
		CreatedAt   *time.Time
		CreatedBy   *int64
		CreatorName *string
		LastUsedAt  *time.Time
		ExpiresAt   *time.Time
		RevokedAt   *time.Time
	}](ctx, `select s.uuid::text as uuid, s.label, s.origin, s.created_at, u.id as created_by, u.name as creator_name, s.last_used_at, s.expires_at, s.revoked_at
		from public.device_adapter_webhook_secrets s left join public.users u on u.id = s.created_by
		where `+condition+` order by s.created_at desc, s.id desc limit 20`, args...)
	if err != nil {
		return nil, err
	}
	listed := php.List{}
	for _, secret := range secrets {
		row := php.NewObject()
		row.Set("uuid", secret.UUID)
		row.Set("label", secret.Label)
		row.Set("origin", secret.Origin)
		row.Set("created_at", isoOrNull(secret.CreatedAt))
		if secret.CreatedBy == nil {
			row.Set("created_by", nil)
		} else {
			creator := php.NewObject()
			creator.Set("user_id", php.Int(*secret.CreatedBy))
			creator.Set("name", textOrNull(secret.CreatorName))
			row.Set("created_by", creator)
		}
		row.Set("last_used_at", isoOrNull(secret.LastUsedAt))
		row.Set("expires_at", isoOrNull(secret.ExpiresAt))
		row.Set("revoked_at", isoOrNull(secret.RevokedAt))
		row.Set("active", secret.RevokedAt == nil && (secret.ExpiresAt == nil || secret.ExpiresAt.After(now)))
		listed = append(listed, row)
	}

	return listed, nil
}

// Deliveries answers GET .../device-adapters/{adapter}/deliveries: the last week's
// captured samples, rejected deliveries and failed inputs, twenty of each at most.
func Deliveries(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceView); refused != nil {
		return refused
	}
	fields := queryFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"kind", "nullable|in:sample,rejected,failed"}}); invalid.Any() {
		return invalid.Response()
	}
	kinds := []string{"sample", "rejected", "failed"}
	if kind, _ := fields.Get("kind"); kind != nil {
		kinds = []string{rules.String(kind)}
	}
	type delivery struct {
		ID            int64
		UUID          string
		Kind          string
		Reason        *string
		Source        string
		SourceAddress *string
		Path          *string
		ContentType   *string
		Size          int64
		DeliveryID    *string
		Error         *string
		Input         *string
		ReceivedAt    time.Time
	}
	var all []delivery
	for _, kind := range kinds {
		found, err := db.Select[delivery](r.Context(), `select id, uuid::text as uuid, kind, reason, source, source_address, path, content_type, size, delivery_id, error,
			input::text as input, received_at from public.device_adapter_deliveries where device_adapter_id = ? and kind = ? and received_at >= ?
			order by received_at desc, id desc limit 20`, access.In(r.Context()).BoundAt("adapter").ID, kind, wall(date.Now(r.Context()).Add(-7*24*time.Hour)))
		if err != nil {
			return web.Fail(err)
		}
		all = append(all, found...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].ReceivedAt.Equal(all[j].ReceivedAt) {
			return all[i].ReceivedAt.After(all[j].ReceivedAt)
		}

		return all[i].ID > all[j].ID
	})
	listed := php.List{}
	for _, d := range all {
		row := php.NewObject()
		row.Set("uuid", d.UUID)
		row.Set("kind", d.Kind)
		row.Set("reason", textOrNull(d.Reason))
		row.Set("source", d.Source)
		row.Set("source_address", textOrNull(d.SourceAddress))
		row.Set("path", textOrNull(d.Path))
		row.Set("content_type", textOrNull(d.ContentType))
		row.Set("size", php.Int(d.Size))
		row.Set("delivery_id", textOrNull(d.DeliveryID))
		row.Set("error", textOrNull(d.Error))
		row.Set("input", decoded(d.Input))
		row.Set("received_at", stamp(d.ReceivedAt))
		listed = append(listed, row)
	}

	return data(listed)
}

// Connections answers GET .../adapter-connections.
func Connections(r *web.Request) *web.Response {
	if refused := allowed(r, "", authorization.DeviceManage); refused != nil {
		return refused
	}
	found, err := connectionsWhere(r.Context(), `c.organization_id = ? order by c.name, c.id`, access.In(r.Context()).OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	listed := php.List{}
	for i := range found {
		view, err := connectionView(r.Context(), &found[i])
		if err != nil {
			return web.Fail(err)
		}
		listed = append(listed, view)
	}

	return data(listed)
}

// pathConnection is the connection the path names; allowed has checked it is here.
func pathConnection(r *web.Request) (*connectionRow, error) {
	found, err := connectionsWhere(r.Context(), `c.id = ?`, access.In(r.Context()).BoundAt("connection").ID)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, errGone
	}

	return &found[0], nil
}

// Connection answers GET .../adapter-connections/{connection}.
func Connection(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage); refused != nil {
		return refused
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	view, err := connectionView(r.Context(), connection)
	if err != nil {
		return web.Fail(err)
	}

	return data(view)
}

// ClientCertificate answers GET .../adapter-connections/{connection}/client-certificate:
// the platform's certificate for the connection, to add to the server's trusted list,
// as DER or PEM.
func ClientCertificate(r *web.Request) *web.Response {
	if refused := allowed(r, "connection", authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := queryFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"format", "sometimes|in:pem,der"}}); invalid.Any() {
		return invalid.Response()
	}
	connection, err := pathConnection(r)
	if err != nil {
		return failed(err)
	}
	name := "iot-os-" + connection.UUID[:8]
	if format, _ := fields.Get("format"); format == "pem" {
		return web.Text(connection.ClientCert).WithHeader("Content-Type", "application/x-pem-file").
			WithHeader("Content-Disposition", `attachment; filename="`+name+`.pem"`)
	}

	return web.Text(string(certificateDER(connection.ClientCert))).WithHeader("Content-Type", "application/pkix-cert").
		WithHeader("Content-Disposition", `attachment; filename="`+name+`.der"`)
}
