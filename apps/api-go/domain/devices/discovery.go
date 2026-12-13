package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Discovery (spec 041, T065): the PHP application's DiscoveryController reads, and a
// discovered source's review. An organization's Sparkplug connections, its gateways and
// the sources they reported, each a page of a directory a search narrows.

func init() {
	access.Bind(access.Binding{Parameter: "candidate", After: "discovery-candidates", Table: "device_discovery_candidates",
		Class: php.DiscoveryCandidate, Organization: "organization_id"})
}

// directoryFilters is DiscoveryController::directory's validation, the same for each list.
var directoryFilters = [][2]string{
	{"search", "nullable|string|max:255"}, {"page", "sometimes|integer|min:1"}, {"per_page", "sometimes|integer|min:1|max:100"},
	{"gateway_uuid", "nullable|uuid"}, {"status", "nullable|in:pending,approved,rejected"}, {"unassigned", "sometimes|in:0,1,true,false"},
}

// directoryQuery is a directory's filters as the request gave them.
func directoryQuery(r *web.Request) *php.Object {
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range []string{"kind", "search", "page", "per_page", "gateway_uuid", "status", "unassigned", "available"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// filledText is a validated filter's text: "" when it is missing, null or empty, as
// `! empty(...)` reads it ("0" too).
func filledText(fields *php.Object, name string) string {
	text, _ := fields.Values[name].(string)
	if text == "0" {
		return ""
	}

	return text
}

// queryBoolean is `$request->boolean($name)`: FILTER_VALIDATE_BOOLEAN of the value.
func queryBoolean(fields *php.Object, name string) bool {
	text, _ := fields.Values[name].(string)
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

// directoryPage is the page and its size: `paginate($request->integer('per_page', 100))`.
func directoryPage(r *web.Request, fields *php.Object) (page, perPage int) {
	perPage = 100
	if value, sent := fields.Get("per_page"); sent && value != nil {
		perPage = int(rules.Whole(value))
	}

	return api.PageNumber(r), perPage
}

// directory is the page's answer: its items and where it is among them.
func directory[T any](items []T, page, perPage, total int) *web.Response {
	if items == nil {
		items = []T{}
	}
	type meta struct {
		CurrentPage int `json:"current_page"`
		LastPage    int `json:"last_page"`
		Total       int `json:"total"`
	}

	return web.JSON(struct {
		Data []T  `json:"data"`
		Meta meta `json:"meta"`
	}{items, meta{page, max((total+perPage-1)/perPage, 1), total}})
}

// searched adds the search over the columns: each lower-cased, holding the search.
func searched(where []string, args []any, fields *php.Object, columns []string, more func(needle string) (string, []any)) ([]string, []any) {
	search := filledText(fields, "search")
	if search == "" {
		return where, args
	}
	needle := "%" + strings.ToLower(search) + "%"
	var any []string
	for _, column := range columns {
		any, args = append(any, "lower("+column+") like ?"), append(args, needle)
	}
	if more != nil {
		clause, extra := more(needle)
		any, args = append(any, clause), append(args, extra...)
	}

	return append(where, "("+strings.Join(any, " or ")+")"), args
}

// connectionView is a Sparkplug connection as the directory lists it.
type connectionView struct {
	UUID       string  `json:"uuid"`
	Name       string  `json:"name"`
	GroupID    string  `json:"group_id"`
	HostID     string  `json:"host_id"`
	Status     string  `json:"status"`
	Diagnostic *string `json:"diagnostic"`
}

// SparkplugConnections answers GET /v1/organizations/{organization}/sparkplug-connections.
func SparkplugConnections(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	fields := directoryQuery(r)
	if invalid := rules.Validate(fields, directoryFilters); invalid.Any() {
		return invalid.Response()
	}
	where, args := searched([]string{"organization_id = ?"}, []any{access.In(ctx).OrganizationID}, fields, []string{"name", "group_id"}, nil)
	condition := strings.Join(where, " and ")
	page, perPage := directoryPage(r, fields)
	total, err := db.SelectOne[int](ctx, `select count(*) from public.sparkplug_connections where `+condition, args...)
	if err != nil {
		return web.Fail(err)
	}
	var rows []connectionView
	if total > 0 {
		rows, err = db.Select[connectionView](ctx, `select uuid::text as uuid, name, group_id, host_id, status, diagnostic
			from public.sparkplug_connections where `+condition+` order by name limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
		if err != nil {
			return web.Fail(err)
		}
	}

	return directory(rows, page, perPage, total)
}

// gatewayListed is a gateway as the directory lists it.
type gatewayListed struct {
	*Gateway
	DevicesCount      int             `json:"devices_count"`
	FirmwareSelection json.RawMessage `json:"firmware_selection"`
}

// SparkplugGateways answers GET /v1/organizations/{organization}/gateways: the gateways
// people run (`kind=gateway`), the device adapters' publishers (`kind=adapter`), or both.
func SparkplugGateways(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	fields := directoryQuery(r)
	if invalid := rules.Validate(fields, [][2]string{{"kind", "nullable|in:gateway,adapter"}}); invalid.Any() {
		return invalid.Response()
	}
	if invalid := rules.Validate(fields, directoryFilters); invalid.Any() {
		return invalid.Response()
	}
	where, args := []string{"gateway.organization_id = ?"}, []any{in.OrganizationID}
	const publishes = `exists (select 1 from public.device_adapters adapter where adapter.sparkplug_gateway_id = gateway.id)`
	switch kind, _ := fields.Values["kind"].(string); kind {
	case "gateway":
		where = append(where, "not "+publishes)
	case "adapter":
		where = append(where, publishes)
	}
	where, args = searched(where, args, fields, []string{"gateway.name", "gateway.edge_node_id"}, nil)
	condition := strings.Join(where, " and ")
	page, perPage := directoryPage(r, fields)
	total, err := db.SelectOne[int](ctx, `select count(*) from public.sparkplug_gateways gateway where `+condition, args...)
	if err != nil {
		return web.Fail(err)
	}
	items := []gatewayListed{}
	if total == 0 {
		return directory(items, page, perPage, total)
	}
	rows, err := db.Select[struct {
		gatewayRow
		DevicesCount      int
		FirmwareSelection *string
	}](ctx, `select `+gatewayColumns+`,
		(select count(*) from public.devices device join public.device_discovery_candidates source on source.id = device.device_discovery_candidate_id
			where source.sparkplug_gateway_id = gateway.id and device.organization_id = ?) as devices_count,
		gateway.firmware_selection::text as firmware_selection`+gatewayTables+`
		where `+condition+` order by gateway.name limit ? offset ?`, append(append([]any{in.OrganizationID}, args...), perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	gateways := map[int64]gatewayRow{}
	for _, row := range rows {
		gateways[row.ID] = row.gatewayRow
	}
	set, err := withGateways(ctx, gateways)
	if err != nil {
		return web.Fail(err)
	}
	selection := firmwareViewer(ctx, in)
	now := date.Now(ctx)
	for _, row := range rows {
		chosen, err := selection(row.FirmwareSelection)
		if err != nil {
			return web.Fail(err)
		}
		items = append(items, gatewayListed{Gateway: set.view(row.gatewayRow, now), DevicesCount: row.DevicesCount, FirmwareSelection: php.Encode(chosen)})
	}

	return directory(items, page, perPage, total)
}

// firmwareViewer is FirmwareSelection::viewer: a gateway's saved firmware choice as the
// person may see it. Profiles are named only to someone who may view profiles, and only
// while the organization still has them.
func firmwareViewer(ctx context.Context, in *access.Context) func(saved *string) (php.Value, error) {
	exists := map[string]bool{}
	visible := func(uuid php.Value) (bool, error) {
		text, isText := uuid.(string)
		if !isText || !in.Can("DeviceProfile.view") {
			return false, nil
		}
		if known, asked := exists[text]; asked {
			return known, nil
		}
		found, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_profiles where uuid::text = ? and organization_id = ?)`, text, in.OrganizationID)
		exists[text] = found

		return found, err
	}

	return func(saved *string) (php.Value, error) {
		if saved == nil {
			return nil, nil
		}
		value, _ := php.Decode([]byte(*saved))
		choice, isArray := php.ObjectOf(value)
		if !isArray || choice == nil {
			return nil, nil
		}
		if format, _ := choice.Get("format"); format != php.Int(1) {
			return nil, nil
		}
		target, _ := choice.Get("target")
		out := php.NewObject()
		out.Set("target", target)
		node, _ := choice.Get("node_profile_uuid")
		shown, err := visible(node)
		if err != nil {
			return nil, err
		}
		if !shown {
			node = nil
		}
		out.Set("node_profile_uuid", node)
		profiles := php.List{}
		if listed, _ := choice.Get("device_profile_uuids"); listed != nil {
			if array, isArray := php.ObjectOf(listed); isArray && array != nil {
				for _, key := range array.Keys {
					uuid := array.Values[key]
					shown, err := visible(uuid)
					if err != nil {
						return nil, err
					}
					if shown {
						profiles = append(profiles, uuid)
					}
				}
			}
		}
		out.Set("device_profile_uuids", profiles)

		return out, nil
	}
}

const sourceColumns = `source.id, source.uuid::text as uuid, source.organization_id, source.sparkplug_gateway_id, source.source_device_id,
	source.status, source.presence, source.session_id, source.birth_revision, source.metrics::text as metrics, source.last_seen_at`

// candidateViews writes discovered sources as DeviceView::candidate does for their
// pipe owner.
func candidateViews(ctx context.Context, sources []sourceRow) ([]*Candidate, error) {
	var gatewayIDs []int64
	var uuids []string
	for _, source := range sources {
		gatewayIDs, uuids = append(gatewayIDs, source.SparkplugGatewayID), append(uuids, source.UUID)
	}
	set, err := loadGateways(ctx, gatewayIDs)
	if err != nil {
		return nil, err
	}
	holders, settingUp, err := loadClaims(ctx, uuids, gatewayIDs)
	if err != nil {
		return nil, err
	}
	var others []int64
	for _, holder := range holders {
		others = append(others, holder.OrganizationID)
	}
	names, err := first[struct {
		ID   int64
		Name string
	}](ctx, `select id, name from public.organizations where id in (?)`, others, func(n struct {
		ID   int64
		Name string
	}) int64 {
		return n.ID
	})
	if err != nil {
		return nil, err
	}
	now := date.Now(ctx)
	views := make([]*Candidate, 0, len(sources))
	for _, source := range sources {
		views = append(views, set.candidate(source, false, holders, settingUp, func(organization int64) string { return names[organization].Name }, now))
	}

	return views, nil
}

// DiscoveryCandidates answers GET /v1/organizations/{organization}/discovery-candidates:
// the sources the organization's gateways reported, oldest first. An adapter's
// publisher is no device itself, so its node-level source is left out.
func DiscoveryCandidates(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	fields := directoryQuery(r)
	if invalid := rules.Validate(fields, directoryFilters); invalid.Any() {
		return invalid.Response()
	}
	where := []string{"source.organization_id = ?", `(source.source_device_id != '' or not exists (select 1 from public.sparkplug_gateways gateway
		join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.id = source.sparkplug_gateway_id and connection.group_id like 'adapters-%'))`}
	args := []any{access.In(ctx).OrganizationID}
	where, args = searched(where, args, fields, []string{"source_device_id"}, func(needle string) (string, []any) {
		// Adapter sources are found by the manufacturer serial people know.
		return `exists (select 1 from public.sparkplug_gateways gateway where gateway.id = source.sparkplug_gateway_id
				and (lower(gateway.name) like ? or lower(gateway.edge_node_id) like ?))
			or source.source_device_id in (select physical.sparkplug_device_id from public.device_adapter_candidates physical
				where lower(physical.source_device_id) like ?)`, []any{needle, needle, needle}
	})
	if gateway := filledText(fields, "gateway_uuid"); gateway != "" {
		where, args = append(where, `exists (select 1 from public.sparkplug_gateways gateway where gateway.id = source.sparkplug_gateway_id and gateway.uuid = ?)`), append(args, gateway)
	}
	const held = `exists (select 1 from public.devices device where device.reserved_source_uuid = source.uuid)`
	if queryBoolean(fields, "available") {
		where = append(where, "source.status = 'pending'", "not "+held, `not exists (select 1 from public.device_onboardings onboarding
			join public.devices device on device.id = onboarding.device_id
			where device.lifecycle != 'archived' and onboarding.sparkplug_gateway_id = source.sparkplug_gateway_id
			and onboarding.source_device_id = source.source_device_id)`)
	}
	if status := filledText(fields, "status"); status != "" {
		where, args = append(where, "source.status = ?"), append(args, status)
	}
	// Sources no device has reserved yet: what the Devices page asks operators to review.
	if queryBoolean(fields, "unassigned") {
		where = append(where, "not "+held)
	}
	condition := strings.Join(where, " and ")
	page, perPage := directoryPage(r, fields)
	total, err := db.SelectOne[int](ctx, `select count(*) from public.device_discovery_candidates source where `+condition, args...)
	if err != nil {
		return web.Fail(err)
	}
	if total == 0 {
		return directory([]*Candidate{}, page, perPage, total)
	}
	sources, err := db.Select[sourceRow](ctx, `select `+sourceColumns+` from public.device_discovery_candidates source
		where `+condition+` order by source.id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	views, err := candidateViews(ctx, sources)
	if err != nil {
		return web.Fail(err)
	}

	return directory(views, page, perPage, total)
}

// pathCandidate is the path's discovered source, refused when it is another
// organization's (before the permission, as DeviceAuthorization checks).
func pathCandidate(r *web.Request, permission string) (*access.Bound, *web.Response) {
	in := access.In(r.Context())
	bound := in.BoundAt("candidate")
	if bound.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, refused
	}

	return bound, nil
}

// candidateAnswer is the source shown as the directory shows it.
func candidateAnswer(ctx context.Context, id int64) *web.Response {
	sources, err := db.Select[sourceRow](ctx, `select `+sourceColumns+` from public.device_discovery_candidates source where source.id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	views, err := candidateViews(ctx, sources)
	if err != nil {
		return web.Fail(err)
	}
	// Read alone, the adapter is read with its source: an OPC UA source goes by its
	// equipment's name.
	if behind := views[0].Adapter; behind != nil && behind.Serial != nil {
		if behind.SourceName, err = adapterSourceName(ctx, behind.UUID, *behind.Serial); err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(struct {
		Data *Candidate `json:"data"`
	}{views[0]})
}

// DiscoveryCandidate answers GET /v1/organizations/{organization}/discovery-candidates/{candidate}.
func DiscoveryCandidate(r *web.Request) *web.Response {
	bound, refused := pathCandidate(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}

	return candidateAnswer(r.Context(), bound.ID)
}

// ReviewDiscoveryCandidate answers PATCH /v1/organizations/{organization}/discovery-candidates/{candidate}:
// a source approved, rejected or put back to pending, at the birth revision the person
// reviewed. A source a device holds, or one a guided setup targets, is not rejected.
func ReviewDiscoveryCandidate(r *web.Request) *web.Response {
	bound, refused := pathCandidate(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"status", "required|in:pending,approved,rejected"}, {"birth_revision", "required|integer|min:0"},
	}); invalid.Any() {
		return invalid.Response()
	}
	status, _ := fields.Values["status"].(string)
	// `$locked->birth_revision === $values['birth_revision']`: the same number sent as
	// text, or as a whole float, has changed.
	revision, sentWhole := fields.Values["birth_revision"].(php.Int)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.SelectOne[struct {
			UUID               string
			Status             string
			BirthRevision      int64
			SparkplugGatewayID int64
			SourceDeviceID     string
		}](ctx, `select uuid::text as uuid, status, birth_revision, sparkplug_gateway_id, source_device_id
			from public.device_discovery_candidates where id = ? for update`, bound.ID)
		if err != nil {
			return err
		}
		if !sentWhole || locked.BirthRevision != int64(revision) {
			return input.Refuse(api.Message(http.StatusConflict, "The discovery candidate changed."))
		}
		reserved, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.devices where reserved_source_uuid::text = ?)`, locked.UUID)
		if err != nil {
			return err
		}
		if reserved {
			return input.Refuse(api.Message(http.StatusUnprocessableEntity, "This source is assigned to a device."))
		}
		if status == "rejected" {
			settingUp, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_onboardings onboarding
				join public.devices device on device.id = onboarding.device_id
				where onboarding.sparkplug_gateway_id = ? and onboarding.source_device_id = ? and device.lifecycle != 'archived')`,
				locked.SparkplugGatewayID, locked.SourceDeviceID)
			if err != nil {
				return err
			}
			if settingUp {
				return input.Refuse(api.Message(http.StatusUnprocessableEntity, "This source is being set up as a device. Resume or archive that device first."))
			}
		}
		if locked.Status != status {
			if _, err := db.Exec(ctx, `update public.device_discovery_candidates set status = ?, updated_at = ? where id = ?`,
				status, date.Now(ctx).Truncate(time.Second), bound.ID); err != nil {
				return err
			}
		}

		return audit.Record(ctx, audit.Entry{Action: "discovery." + status, Organization: &in.OrganizationID, Actor: &in.User.ID, SubjectUUID: locked.UUID})
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return candidateAnswer(ctx, bound.ID)
}
