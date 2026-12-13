package adapters

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/manager"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// An OPC UA connection tried and browsed through the adapter manager (spec 041, Part
// 13f): Connections::endpoints, ::test, ::browse, ::read and ::search. Every call
// carries the connection, its secrets and the networks the organization may reach.

// browseKey counts the `opcua-browse` limiter: per organization and connection.
func browseKey(r *web.Request) string {
	return "opcua-browse-organization:" + r.PathValue("organization") + ":" + r.PathValue("connection")
}

// BrowseLimit is the `opcua-browse` limiter: sixty a minute on one connection
// (`adapters.opcua.browse_per_minute`'s default).
var BrowseLimit = api.Throttle{Name: "opcua-browse", Rules: []api.Rule{api.PerMinute(60, "organization", browseKey)}}

// connectionPayload is Connections::payload: what the manager needs.
func connectionPayload(ctx context.Context, c *connectionRow) (*php.Object, error) {
	secrets, err := openArray(ctx, &c.Secrets)
	if err != nil {
		return nil, err
	}
	tenants, err := db.Select[struct {
		UUID   string
		Ranges *string
	}](ctx, `select uuid::text as uuid, private_ranges::text as ranges from public.device_adapter_tenants where organization_id = ? order by id limit 1`, c.OrganizationID)
	if err != nil {
		return nil, err
	}
	connection := php.NewObject()
	connection.Set("uuid", c.UUID)
	connection.Set("endpoint_url", c.EndpointURL)
	connection.Set("security_policy", c.SecurityPolicy)
	connection.Set("security_mode", c.SecurityMode)
	connection.Set("identity", c.Identity)
	connection.Set("server_fingerprint", get(decoded(c.ServerCert), "fingerprint"))
	sent := php.NewObject()
	for _, key := range []string{"username", "password", "user_certificate", "user_private_key", "client_certificate", "client_private_key"} {
		value := get(secrets, key)
		if key == "client_certificate" {
			value = c.ClientCert
		}
		// array_filter: anything PHP reads as false is left out.
		if rules.Truthy(value) {
			sent.Set(key, value)
		}
	}
	payload := php.NewObject()
	payload.Set("connection", connection)
	payload.Set("secrets", sent)
	var ranges php.Value = php.List{}
	if len(tenants) > 0 && tenants[0].Ranges != nil {
		ranges = or(decoded(tenants[0].Ranges), php.List{})
	}
	payload.Set("private_ranges", ranges)
	platform := php.List{}
	for _, one := range settings.From(ctx).PlatformRanges {
		platform = append(platform, one)
	}
	payload.Set("platform_ranges", platform)
	if len(tenants) > 0 {
		tenant := php.NewObject()
		tenant.Set("uuid", tenants[0].UUID)
		payload.Set("tenant", tenant)
	}

	return payload, nil
}

// callConnection is Connections::call: a manager call that needs a working connection;
// an answer with a reason becomes a 422 with its reason and fix.
func callConnection(ctx context.Context, c *connectionRow, path string, extra *php.Object) (php.Value, *web.Response, error) {
	if c.State == "paused" {
		return nil, api.Message(http.StatusConflict, "Resume the connection first."), nil
	}
	payload, err := connectionPayload(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	// `$payload + $extra`: the payload's keys win.
	if extra != nil {
		for _, key := range extra.Keys {
			if _, taken := payload.Get(key); !taken {
				payload.Set(key, extra.Values[key])
			}
		}
	}
	result, refused, err := manager.Post(ctx, path, payload)
	if refused != nil || err != nil {
		return nil, refused, err
	}
	if reason := get(result, "reason"); reason != nil {
		out := php.NewObject()
		out.Set("message", or(get(result, "message"), "The server could not be reached."))
		out.Set("reason", reason)
		out.Set("fix", get(result, "fix"))

		return nil, answerWith(out).WithStatus(http.StatusUnprocessableEntity), nil
	}

	return result, nil, nil
}

// nodeAddress matches a node in OPC UA's expanded notation with a namespace URI.
var nodeAddress = regexp.MustCompile(`(?s)^nsu=([^;]+);((?:i|s|g|b)=.+)\z`)

// address is AdapterConnectionController::address: null for the Objects folder, a
// refusal for a node not written as nsu=<uri>;<id>.
func address(node php.Value) (php.Value, *web.Response) {
	text, _ := node.(string)
	if node == nil || text == "" {
		return nil, nil
	}
	found := nodeAddress.FindStringSubmatch(text)
	if found == nil {
		return nil, api.Message(http.StatusUnprocessableEntity, "Name nodes as nsu=<namespace URI>;<node id>, for example nsu=urn:example:bms;s=L03-VAV-2.")
	}
	out := php.NewObject()
	out.Set("node_id", found[2])
	out.Set("namespace_uri", found[1])

	return out, nil
}

// connectionAllowed checks the route and reads the connection.
func connectionAllowed(r *web.Request) (*connectionRow, *web.Response) {
	if refused := allowed(r, "connection", authorization.DeviceManage); refused != nil {
		return nil, refused
	}
	connection, err := pathConnection(r)
	if err != nil {
		return nil, failed(err)
	}

	return connection, nil
}

// ConnectionNodes answers GET .../adapter-connections/{connection}/nodes: one page of
// the nodes under parent (the Objects folder when none).
func ConnectionNodes(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	fields := queryFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"parent", "sometimes|nullable|string|max:4200"}, {"cursor", "sometimes|nullable|string|max:4096"}}); invalid.Any() {
		return invalid.Response()
	}
	parent, refused := address(fields.Values["parent"])
	if refused != nil {
		return refused
	}
	extra := php.NewObject()
	extra.Set("parent", parent)
	extra.Set("cursor", fields.Values["cursor"])

	return browsed(r.Context(), connection, "/opcua/browse", extra)
}

// ReadNodes answers POST .../adapter-connections/{connection}/nodes/read: the values of
// up to 200 nodes.
func ReadNodes(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"nodes", "required|array|min:1|max:200"}, {"nodes.*", "required|string|max:4200"}}); invalid.Any() {
		return invalid.Response()
	}
	points := php.List{}
	for _, node := range list(fields.Values["nodes"]) {
		point, refused := address(node)
		if refused != nil {
			return refused
		}
		points = append(points, point)
	}
	extra := php.NewObject()
	extra.Set("points", points)

	return browsed(r.Context(), connection, "/opcua/read", extra)
}

// SearchNodes answers POST .../adapter-connections/{connection}/nodes/search: nodes
// whose names hold the text, under root.
func SearchNodes(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"text", "required|string|min:1|max:120"}, {"root", "sometimes|nullable|string|max:4200"}}); invalid.Any() {
		return invalid.Response()
	}
	root, refused := address(fields.Values["root"])
	if refused != nil {
		return refused
	}
	extra := php.NewObject()
	extra.Set("root", root)
	extra.Set("text", fields.Values["text"])

	return browsed(r.Context(), connection, "/opcua/search", extra)
}

// browsed is `['data' => $this->connections-><call>(...)]`.
func browsed(ctx context.Context, connection *connectionRow, path string, extra *php.Object) *web.Response {
	result, refused, err := callConnection(ctx, connection, path, extra)
	if refused != nil || err != nil {
		return answered(refused, err)
	}

	return data(result)
}

// ConnectionEndpoints answers POST .../adapter-connections/{connection}/endpoints: what
// the server offers. A certificate not yet accepted waits for review.
func ConnectionEndpoints(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	result, refused, err := callConnection(ctx, connection, "/opcua/endpoints", nil)
	if refused != nil || err != nil {
		return answered(refused, err)
	}
	offered := list(get(result, "endpoints"))
	var chosen php.Value
	for _, endpoint := range offered {
		if looselySame(get(endpoint, "policy"), connection.SecurityPolicy) && looselySame(get(endpoint, "mode"), connection.SecurityMode) {
			chosen = endpoint

			break
		}
	}
	if chosen == nil {
		for _, endpoint := range offered {
			if !rules.Truthy(get(endpoint, "refused")) && filled(get(endpoint, "server_certificate")) {
				chosen = endpoint

				break
			}
		}
	}
	presented := get(chosen, "server_certificate")
	if rules.Truthy(presented) && !strictlySame(get(decoded(connection.ServerCert), "fingerprint"), get(presented, "fingerprint")) {
		sets, args := []string{}, []any{}
		if connection.PendingCert == nil || php.EncodeCanonical(decoded(connection.PendingCert)) != php.EncodeCanonical(presented) {
			sets, args = append(sets, "pending_server_certificate = ?"), append(args, php.EncodeStored(presented, false))
		}
		if connection.SecurityPolicy != "None" && connection.State != "paused" {
			state := "awaiting_trust"
			if connection.ServerCert != nil && rules.Truthy(decoded(connection.ServerCert)) {
				state = "stopped"
			}
			if state != connection.State {
				sets, args = append(sets, "state = ?"), append(args, state)
			}
		}
		if len(sets) > 0 {
			query := `update public.adapter_connections set `
			for _, one := range sets {
				query += one + ", "
			}
			if _, err := db.Exec(ctx, query+`updated_at = ? where id = ?`, append(args, wall(nowIn(ctx)), connection.ID)...); err != nil {
				return web.Fail(err)
			}
		}
	}
	endpoints := php.List{}
	for _, endpoint := range offered {
		shown := spread(endpoint)
		var certificate php.Value
		if inside, isArray := php.ObjectOf(get(endpoint, "server_certificate")); isArray && len(inside.Keys) > 0 {
			trimmed := spread(inside)
			trimmed.Delete("der")
			certificate = php.Array(trimmed)
		}
		shown.Set("server_certificate", certificate)
		endpoints = append(endpoints, shown)
	}
	fresh, err := connectionByID(ctx, connection.ID)
	if err != nil {
		return failed(err)
	}
	view, err := connectionView(ctx, fresh)
	if err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("endpoints", endpoints)
	out.Set("connection", view)

	return data(out)
}

// TestConnection answers POST .../adapter-connections/{connection}/test: connect and
// sign in once, `connected` or one reason with its fix.
func TestConnection(r *web.Request) *web.Response {
	connection, refused := connectionAllowed(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	if connection.State == "paused" {
		return api.Message(http.StatusConflict, "Resume the connection before testing it.")
	}
	payload, err := connectionPayload(ctx, connection)
	if err != nil {
		return web.Fail(err)
	}
	check, err := writeCheck(ctx, connection, payload)
	if err != nil {
		return web.Fail(err)
	}
	body := spread(payload)
	for _, key := range check.Keys {
		body.Set(key, check.Values[key])
	}
	result, refused, err := manager.Post(ctx, "/opcua/test", body)
	if refused != nil || err != nil {
		return answered(refused, err)
	}
	now := nowIn(ctx)
	at := stamp(now)
	previous := stored(connection.Status)
	connected := rules.Truthy(get(result, "connected"))
	status := collecting(previous)
	state := connection.State
	pending := connection.PendingCert
	switch {
	case connected:
		state = "connected"
		status.Set("since", at)
		status.Set("reason", nil)
		status.Set("security", get(result, "security"))
		status.Set("limits", get(result, "limits"))
		status.Set("clock_difference_ms", get(result, "clock_difference_ms"))
		status.Set("checked_at", at)
		var write php.Value
		if said := get(result, "write"); said != nil {
			checked := spread(said)
			checked.Set("checked_at", at)
			write = checked
		}
		status.Set("write", write)
		status.Set("problems", or(get(previous, "problems"), php.List{}))
	case runtimeCollecting(connection, previous, now) && get(result, "reason") != "server_certificate_changed":
		// The data sources' own session is working: a second session the server refuses
		// does not make the connection unreachable.
		out := php.NewObject()
		out.Set("connected", false)
		answer := spread(result)
		for _, key := range answer.Keys {
			if key == "reason" || key == "message" || key == "fix" {
				out.Set(key, answer.Values[key])
			}
		}
		out.Set("collecting", true)
		out.Set("message", strings.Trim(text(get(result, "message"))+" The data sources reading through this connection keep collecting.", " \t\n\r\x00\x0b"))
		view, err := connectionView(ctx, connection)
		if err != nil {
			return web.Fail(err)
		}
		out.Set("connection", view)

		return data(out)
	default:
		reason := or(get(result, "reason"), "unreachable")
		if reason == "server_certificate_changed" && filled(get(result, "server_certificate")) {
			encoded := php.EncodeStored(get(result, "server_certificate"), false)
			pending = &encoded
		}
		state = "unreachable"
		if reason == "server_certificate_changed" {
			state = "stopped"
		}
		status.Set("since", at)
		status.Set("reason", reason)
		status.Set("message", get(result, "message"))
		status.Set("fix", get(result, "fix"))
		status.Set("checked_at", at)
		status.Set("problems", problem(get(previous, "problems"), at, reason))
	}
	if _, err := db.Exec(ctx, `update public.adapter_connections set state = ?, status = ?, pending_server_certificate = ?, updated_at = ? where id = ?`,
		state, document(status), pending, wall(now), connection.ID); err != nil {
		return web.Fail(err)
	}
	out := php.NewObject()
	out.Set("connected", connected)
	answer := spread(result)
	for _, key := range answer.Keys {
		switch key {
		case "reason", "message", "fix", "limits", "clock_difference_ms", "security", "write":
			out.Set(key, answer.Values[key])
		}
	}
	fresh, err := connectionByID(ctx, connection.ID)
	if err != nil {
		return failed(err)
	}
	view, err := connectionView(ctx, fresh)
	if err != nil {
		return web.Fail(err)
	}
	out.Set("connection", view)

	return data(out)
}

// collecting is Connections::collecting: what the runtime last said about collecting.
func collecting(status *php.Object) *php.Object {
	out := php.NewObject()
	for _, key := range status.Keys {
		switch key {
		case "points_read", "points_bad", "values_last_minute", "values_last_hour", "sources":
			out.Set(key, status.Values[key])
		}
	}

	return out
}

// runtimeCollecting is Connections::runtimeCollecting: the tenant runtime reported the
// connection connected within the last two minutes.
func runtimeCollecting(c *connectionRow, status *php.Object, now time.Time) bool {
	if c.State != "connected" {
		return false
	}
	since := stamp(now.Add(-2 * time.Minute))
	for _, source := range list(get(status, "sources")) {
		if checked, isText := or(get(source, "checked_at"), "").(string); isText && checked > since {
			return true
		}
	}

	return false
}

// writeCheck is Connections::writeCheck: for a connection with a write sign-in, the
// identity, its secrets, and one command point of a data source reading through it,
// so the manager can read what that identity may do. Nothing is written.
func writeCheck(ctx context.Context, c *connectionRow, payload *php.Object) (*php.Object, error) {
	out := php.NewObject()
	if c.WriteIdentity == nil {
		return out, nil
	}
	writeSecrets, err := openArray(ctx, c.WriteSecrets)
	if err != nil {
		return nil, err
	}
	adapters, err := db.Select[string](ctx, `select source::text from public.device_adapters where adapter_connection_id = ? order by applied_revision_uuid desc`, c.ID)
	if err != nil {
		return nil, err
	}
	var probe *php.Object
	for _, source := range adapters {
		pointMap := spread(get(stored(&source), "point_map"))
		var reading php.Value
		for _, one := range list(get(pointMap, "readings")) {
			if get(one, "command") != nil {
				reading = one

				break
			}
		}
		if reading == nil {
			continue
		}
		key := get(reading, "key")
		var equipment php.Value
		for _, one := range list(get(pointMap, "equipment")) {
			missing := false
			for _, absent := range list(get(one, "missing")) {
				if strictlySame(absent, key) {
					missing = true
				}
			}
			if !missing {
				equipment = one

				break
			}
		}
		if equipment == nil {
			continue
		}
		kept := spread(equipment)
		kept.Delete("missing")
		kept.Delete("overrides")
		keyText := text(key)
		if override := get(get(equipment, "overrides"), keyText); override != nil {
			if _, taken := kept.Get("overrides"); !taken {
				overrides := php.NewObject()
				overrides.Set(keyText, override)
				kept.Set("overrides", overrides)
			}
		}
		probe = pointMap
		probe.Set("readings", php.List{reading})
		probe.Set("equipment", php.List{kept})

		break
	}
	write := php.NewObject()
	write.Set("identity", *c.WriteIdentity)
	if probe != nil {
		write.Set("point_map", probe)
	}
	secrets := spread(get(payload, "secrets"))
	for _, key := range writeSecrets.Keys {
		if _, taken := secrets.Get("write_" + key); !taken {
			secrets.Set("write_"+key, writeSecrets.Values[key])
		}
	}
	out.Set("write", write)
	out.Set("secrets", secrets)

	return out, nil
}

// strictlySame is PHP's `===` for two decoded values.
func strictlySame(a, b php.Value) bool {
	return php.EncodeCanonical(a) == php.EncodeCanonical(b) && sameKind(a, b)
}

// looselySame is `===` where the value is compared with text.
func looselySame(value php.Value, want string) bool {
	text, isText := value.(string)

	return isText && text == want
}

func sameKind(a, b php.Value) bool {
	switch a.(type) {
	case nil:
		return b == nil
	case string:
		_, same := b.(string)

		return same
	case bool:
		_, same := b.(bool)

		return same
	case php.Int:
		_, same := b.(php.Int)

		return same
	case php.Float:
		_, same := b.(php.Float)

		return same
	}

	return true
}
