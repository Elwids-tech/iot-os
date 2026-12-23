package devices

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Telemetry captures (spec 041, T065): the PHP application's TelemetryCaptureController.
// A capture records what a gateway sends, raw, for a few minutes; the runtime keeps it.
// Raw gateway captures may include values no device is assigned, so reading them needs
// device management as well as viewing.

const (
	noGateway          = `No query results for model [App\Domain\Devices\Models\SparkplugGateway].`
	captureOutsideGate = "The device is not assigned to this gateway."
)

// errCaptureAnswer is a runtime answer a capture's code reads into and PHP cannot: no
// `data`, or no `data.id`. PHP fails with a server error.
var errCaptureAnswer = errors.New("the device runtime's capture answer has no data")

// captureAllowed is the controller's authorize: view, then manage. Nil means go on.
func captureAllowed(r *web.Request) *web.Response {
	for _, permission := range []string{authorization.DeviceView, authorization.DeviceManage} {
		if refused := access.Authorize(r.Context(), permission); refused != nil {
			return refused
		}
	}

	return nil
}

// capturePath is the runtime's path of one capture, its id encoded as rawurlencode does.
func capturePath(capture string) string {
	return "/internal/telemetry/captures/" + url.PathEscape(capture)
}

// captureAnswer is a runtime answer passed on, or the response for what went wrong.
func captureAnswer(r *web.Request, answer php.Value, refused *web.Response, err error) *web.Response {
	switch {
	case err != nil:
		r.Report(err)

		return api.ServerError()
	case refused != nil:
		return refused
	}

	return runtime.JSON(answer)
}

// TelemetryCaptures answers GET /v1/organizations/{organization}/telemetry-captures.
func TelemetryCaptures(r *web.Request) *web.Response {
	if refused := captureAllowed(r); refused != nil {
		return refused
	}
	organization := access.In(r.Context()).OrganizationUUID
	answer, refused, err := runtime.Get(r.Context(), "/internal/telemetry/captures", []runtime.Param{{Name: "organization_uuid", Value: &organization}})

	return captureAnswer(r, answer, refused, err)
}

// TelemetryCapture answers GET /v1/organizations/{organization}/telemetry-captures/{capture}.
func TelemetryCapture(r *web.Request) *web.Response {
	if refused := captureAllowed(r); refused != nil {
		return refused
	}
	answer, refused, err := captureSession(r, r.PathValue("capture"))

	return captureAnswer(r, answer, refused, err)
}

// captureSession asks the runtime for a capture.
func captureSession(r *web.Request, capture string) (php.Value, *web.Response, error) {
	organization := access.In(r.Context()).OrganizationUUID

	return runtime.Get(r.Context(), capturePath(capture), []runtime.Param{{Name: "organization_uuid", Value: &organization}})
}

// captureGateway is the gateway a capture is taken from, with its broker connection.
type captureGateway struct {
	ID             int64
	UUID           string
	EdgeNodeID     string
	ConnectionUUID string
}

// ShownCapture is `$this->show($request, $organization, $capture)['data']` for another
// domain: authorized as show is, the runtime asked for the path's capture, and its
// `data`. A response means the request ends with it.
func ShownCapture(r *web.Request) (php.Value, *web.Response) {
	return CaptureShown(r, r.PathValue("capture"))
}

// CaptureShown is ShownCapture of a capture the path does not name.
func CaptureShown(r *web.Request, capture string) (php.Value, *web.Response) {
	if refused := captureAllowed(r); refused != nil {
		return nil, refused
	}
	shown, refused, err := captureSession(r, capture)
	if err != nil || refused != nil {
		return nil, captureAnswer(r, shown, refused, err)
	}
	result, _ := php.ObjectOf(shown)
	if result == nil {
		r.Report(errCaptureAnswer)

		return nil, api.ServerError()
	}
	data, found := result.Get("data")
	if !found {
		r.Report(errCaptureAnswer)

		return nil, api.ServerError()
	}

	return data, nil
}

// StartTelemetryCapture answers POST /v1/organizations/{organization}/telemetry-captures:
// a capture of a whole gateway, or of one device on it.
func StartTelemetryCapture(r *web.Request) *web.Response {
	if refused := captureAllowed(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"gateway_uuid", "required|uuid"}, {"device_uuid", "nullable|uuid"}, {"duration_seconds", "required|integer|min:60|max:600"},
	}); invalid.Any() {
		return invalid.Response()
	}
	gatewayUUID, _ := fields.Get("gateway_uuid")
	deviceUUID, _ := fields.Get("device_uuid")
	duration, _ := fields.Get("duration_seconds")

	gateways, err := db.Select[captureGateway](ctx, `select g.id, g.uuid::text as uuid, g.edge_node_id, c.uuid::text as connection_uuid
		from public.sparkplug_gateways g join public.sparkplug_connections c on c.id = g.sparkplug_connection_id
		where g.organization_id = ? and g.uuid = ? limit 1`, in.OrganizationID, gatewayUUID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if len(gateways) == 0 {
		return api.Message(http.StatusNotFound, noGateway)
	}
	gateway := gateways[0]

	var source *string
	if deviceUUID != nil {
		devices, err := db.Select[struct {
			GatewayID *int64
			SourceID  *string
		}](ctx, `select c.sparkplug_gateway_id as gateway_id, c.source_device_id as source_id
			from public.devices d left join public.device_discovery_candidates c on c.id = d.device_discovery_candidate_id
			where d.organization_id = ? and d.uuid = ? limit 1`, in.OrganizationID, deviceUUID)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(devices) == 0 {
			return api.Message(http.StatusNotFound, noDevice)
		}
		if devices[0].GatewayID == nil || *devices[0].GatewayID != gateway.ID {
			return api.Message(http.StatusUnprocessableEntity, captureOutsideGate)
		}
		source = devices[0].SourceID
	}

	sentDevice := deviceUUID
	if sentDevice == nil {
		sentDevice = ""
	}
	var sentSource php.Value
	if source != nil {
		sentSource = *source
	}
	body := php.NewObject()
	body.Set("organization_uuid", in.OrganizationUUID)
	body.Set("connection_uuid", gateway.ConnectionUUID)
	body.Set("gateway_uuid", gateway.UUID)
	body.Set("edge_node_id", gateway.EdgeNodeID)
	body.Set("source_device_id", sentSource)
	body.Set("device_uuid", sentDevice)
	body.Set("user_id", php.Int(in.User.ID))
	body.Set("duration_seconds", duration)
	answer, refused, err := runtime.Post(ctx, "/internal/telemetry/captures", body)
	if err != nil || refused != nil {
		return captureAnswer(r, answer, refused, err)
	}

	id, found := captureID(answer)
	if !found {
		r.Report(errCaptureAnswer)

		return api.ServerError()
	}
	if err := audit.Record(ctx, audit.Entry{Action: "telemetry.capture.started", Organization: &in.OrganizationID, Actor: &in.User.ID, SubjectUUID: id,
		Details: map[string]any{"gateway_uuid": gateway.UUID, "device_uuid": deviceUUID, "duration_seconds": duration}}); err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return runtime.JSON(answer).WithStatus(http.StatusCreated)
}

// captureID is `$result['data']['id']` as text: false where PHP fails to read it.
func captureID(answer php.Value) (string, bool) {
	result, _ := php.ObjectOf(answer)
	if result == nil {
		return "", false
	}
	data, found := result.Get("data")
	if !found {
		return "", false
	}
	object, isArray := php.ObjectOf(data)
	if !isArray {
		return "", false
	}
	id, found := object.Get("id")
	if !found {
		return "", false
	}
	switch id := id.(type) {
	case nil:
		return "", true
	case string:
		return id, true
	}

	return "", false
}

// UpdateTelemetryCapture answers POST /v1/organizations/{organization}/telemetry-captures/{capture}:
// stop or delete a capture, or suspend or resume it, which needs activation too, as
// does anything done to a suspended one.
func UpdateTelemetryCapture(r *web.Request) *web.Response {
	if refused := captureAllowed(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"action", "required|in:stop,delete,suspend,resume"}, {"confirm", "accepted_if:action,suspend"},
	}); invalid.Any() {
		return invalid.Response()
	}
	action, _ := fields.Get("action")
	actionText, _ := action.(string)

	shown, refused, err := captureSession(r, r.PathValue("capture"))
	if err != nil || refused != nil {
		return captureAnswer(r, shown, refused, err)
	}
	result, _ := php.ObjectOf(shown)
	if result == nil {
		r.Report(errCaptureAnswer)

		return api.ServerError()
	}
	data, found := result.Get("data")
	if !found {
		r.Report(errCaptureAnswer)

		return api.ServerError()
	}
	session, _ := php.ObjectOf(data)
	var suspended, device php.Value
	if session != nil {
		suspended, _ = session.Get("suspended")
		if scope, _ := session.Get("scope"); scope != nil {
			if object, isArray := php.ObjectOf(scope); isArray {
				device, _ = object.Get("device_uuid")
			}
		}
	}
	if actionText == "suspend" || actionText == "resume" || rules.Truthy(suspended) {
		if refused := access.Authorize(ctx, authorization.DeviceActivate); refused != nil {
			return refused
		}
	}

	body := php.NewObject()
	body.Set("organization_uuid", in.OrganizationUUID)
	body.Set("action", action)
	answer, refused, err := runtime.Post(ctx, capturePath(r.PathValue("capture")), body)
	if err != nil || refused != nil {
		return captureAnswer(r, answer, refused, err)
	}
	if err := audit.Record(ctx, audit.Entry{Action: "telemetry.capture." + actionText, Organization: &in.OrganizationID, Actor: &in.User.ID,
		SubjectUUID: r.PathValue("capture"), Details: map[string]any{"device_uuid": device}}); err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return runtime.JSON(answer)
}

// CaptureLimiter is starting a capture's `throttle:20,1`: twenty a minute for each
// person, counted with the person's other routes limited on the route itself.
var CaptureLimiter = api.Throttle{
	Rules: []api.Rule{api.PerMinute(20, "user", func(r *web.Request) string {
		if user := authentication.Current(r); user != nil {
			return "person:" + strconv.FormatInt(user.ID, 10)
		}

		return "person:" + r.IP()
	})},
}
