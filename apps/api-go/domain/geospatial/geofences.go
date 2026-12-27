// Package geospatial keeps geofences (spec 039): a polygon over devices whose location
// is bound, each device watched by a workflow of its own that the runtime compiles,
// saved and turned on in one request under the caller's operation UUID. It is the PHP
// application's GeofenceService.
package geospatial

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/devices"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The models a missing row is named by.
const (
	geofenceModel   = `App\Domain\Geospatial\Models\Geofence`
	bindingModel    = `App\Domain\Geospatial\Models\LocationBinding`
	batchModel      = `App\Domain\Geospatial\Models\GeofenceActivationBatch`
	assignmentModel = `App\Domain\Geospatial\Models\GeofenceAssignment`
	workflowModel   = `App\Domain\Automation\Models\Workflow`
)

// Organization is the organization a geofence belongs to.
type Organization struct {
	ID   int64
	UUID string
}

// Fence is a row of `geofences`.
type Fence struct {
	ID             int64      `db:"id"`
	UUID           string     `db:"uuid"`
	OrganizationID int64      `db:"organization_id"`
	Name           string     `db:"name"`
	Geometry       string     `db:"geometry"`
	Revision       int64      `db:"revision"`
	CreatedBy      *int64     `db:"created_by"`
	UpdatedBy      *int64     `db:"updated_by"`
	CreatedAt      *time.Time `db:"created_at"`
	UpdatedAt      *time.Time `db:"updated_at"`
}

const fenceColumns = `id, uuid::text as uuid, organization_id, name, geometry::text as geometry, revision, created_by, updated_by, created_at, updated_at`

// FenceOf is the organization's geofence with the UUID, or nil.
func FenceOf(ctx context.Context, organization int64, uuid string) (*Fence, error) {
	found, err := db.Select[Fence](ctx, `select `+fenceColumns+` from public.geofences where organization_id = ? and uuid = ? limit 1`, organization, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// NoFence is the answer to a path that names no geofence.
func NoFence() *web.Response {
	return api.Message(http.StatusNotFound, "No query results for model ["+geofenceModel+"].")
}

// Input is a geofence as the request validated it, its numbers made numbers.
type Input struct {
	Operation   string
	Expected    int64
	Name        string
	Geometry    php.Value
	Assignments []Assignment
}

// Assignment is a device the geofence watches, with its policy.
type Assignment struct {
	Device string
	Policy *php.Object
	// Keys are the assignment's fields in the order the request sent them, when the
	// rules keep the whole assignment (the portal's `assignments.*` rule); nil writes
	// the device, then the policy.
	Keys []string
}

// inputRules are GeospatialController::input's.
var inputRules = [][2]string{
	{"operation_uuid", "required|uuid"},
	{"expected_revision", "sometimes|integer|min:0"},
	{"name", "required|string|max:255"},
	{"geometry", "required|array:type,coordinates"},
	{"geometry.type", "required|in:Polygon"},
	{"geometry.coordinates", "required|array|size:1"},
	{"geometry.coordinates.0", "required|array|min:4|max:257"},
	{"geometry.coordinates.0.*", "required|array|size:2"},
	{"geometry.coordinates.0.*.0", "required|numeric|between:-180,180"},
	{"geometry.coordinates.0.*.1", "required|numeric|between:-75,75"},
	{"assignments", "required|array|min:1|max:100"},
	{"assignments.*.device_uuid", "required|uuid|distinct"},
	{"assignments.*.policy.outside_for_seconds", "required|integer|between:0,86400"},
	{"assignments.*.policy.max_gap_seconds", "required|integer|between:1,86400"},
	{"assignments.*.policy.minimum_samples", "required|integer|between:1,1000"},
	{"assignments.*.policy.uncertainty_metres", "required|numeric|between:0,100000"},
}

// policyKeys are a policy's fields, in the order the rules name them.
var policyKeys = []string{"outside_for_seconds", "max_gap_seconds", "minimum_samples", "uncertainty_metres"}

// ReadInput validates the request's geofence, as the controller does, with revision
// as the expected revision when the request names none.
func ReadInput(r *web.Request, revision int64) (Input, *web.Response) {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, inputRules); invalid.Any() {
		return Input{}, invalid.Response()
	}

	return InputOf(fields, revision), nil
}

// InputOf is a validated request's geofence, as validated() writes it.
func InputOf(fields *php.Object, revision int64) Input {
	operation, _ := fields.Get("operation_uuid")
	name, _ := fields.Get("name")
	geometry, _ := fields.Get("geometry")
	in := Input{Operation: rules.String(operation), Expected: revision, Name: rules.String(name), Geometry: numberedGeometry(geometry)}
	if expected, sent := fields.Get("expected_revision"); sent {
		in.Expected = rules.Whole(expected)
	}
	// validated() writes each assignment from its rules: the device, then the policy's
	// four fields, whatever else was sent left out.
	sent, _ := fields.Get("assignments")
	assignments, _ := php.ObjectOf(sent)
	for _, key := range assignments.Keys {
		one, _ := php.ObjectOf(assignments.Values[key])
		device, _ := one.Get("device_uuid")
		given, _ := one.Get("policy")
		policy, _ := php.ObjectOf(given)
		kept := php.NewObject()
		for _, field := range policyKeys {
			value, _ := policy.Get(field)
			kept.Set(field, number(value))
		}
		in.Assignments = append(in.Assignments, Assignment{Device: rules.String(device), Policy: kept})
	}

	return in
}

// numberedGeometry is the geometry as it was sent, its positions' numeric strings made
// numbers (GeofenceService::numbers).
func numberedGeometry(geometry php.Value) php.Value {
	object, isArray := php.ObjectOf(geometry)
	if !isArray {
		return geometry
	}
	coordinates, has := object.Get("coordinates")
	if !has {
		return php.Array(object)
	}
	rings, _ := php.ObjectOf(coordinates)
	for _, ring := range rings.Keys {
		positions, _ := php.ObjectOf(rings.Values[ring])
		for _, position := range positions.Keys {
			numbers, _ := php.ObjectOf(positions.Values[position])
			for _, key := range numbers.Keys {
				numbers.Values[key] = number(numbers.Values[key])
			}
			positions.Values[position] = php.Array(numbers)
		}
		rings.Values[ring] = php.Array(positions)
	}
	object.Set("coordinates", php.Array(rings))

	return php.Array(object)
}

var wholeNumber = regexp.MustCompile(`^[+-]?[0-9]+$`)

// number is `is_string($value) ? $value + 0 : $value`: a numeric string as the integer
// or float it spells.
func number(value php.Value) php.Value {
	text, isText := value.(string)
	if !isText {
		return value
	}
	text = strings.TrimFunc(text, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' })
	if wholeNumber.MatchString(text) {
		if whole, err := strconv.ParseInt(text, 10, 64); err == nil {
			return php.Int(whole)
		}
	}
	float, _ := strconv.ParseFloat(text, 64)

	return php.Float(float)
}

// RequestHash is what an operation UUID is held to: the geofence, the revision it
// expects and everything saved, the assignments by device.
func RequestHash(fence *Fence, in Input) string {
	hashed := php.NewObject()
	if fence != nil {
		hashed.Set("geofence_uuid", fence.UUID)
	} else {
		hashed.Set("geofence_uuid", nil)
	}
	hashed.Set("expected_revision", php.Int(in.Expected))
	hashed.Set("name", in.Name)
	hashed.Set("geometry", in.Geometry)
	sorted := append([]Assignment(nil), in.Assignments...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Device < sorted[j].Device })
	assignments := php.List{}
	for _, one := range sorted {
		assignments = append(assignments, one.view())
	}
	hashed.Set("assignments", assignments)

	sum := sha256.Sum256([]byte(php.EncodeStored(hashed, false)))

	return hex.EncodeToString(sum[:])
}

func (a Assignment) view() *php.Object {
	view := php.NewObject()
	keys := a.Keys
	if keys == nil {
		keys = []string{"device_uuid", "policy"}
	}
	for _, key := range keys {
		if key == "device_uuid" {
			view.Set("device_uuid", a.Device)
		} else {
			view.Set("policy", a.Policy)
		}
	}

	return view
}

// refuse carries an answer out of a transaction.
func refuse(answer *web.Response) error { return input.Refuse(answer) }

// batchRow is a row of `geofence_activation_batches`.
type batchRow struct {
	ID              int64      `db:"id"`
	UUID            string     `db:"uuid"`
	OrganizationID  int64      `db:"organization_id"`
	GeofenceID      int64      `db:"geofence_id"`
	Revision        int64      `db:"geofence_revision"`
	RequestHash     string     `db:"request_hash"`
	Status          string     `db:"status"`
	CreatedBy       *int64     `db:"created_by"`
	ApplicationUUID *string    `db:"application_uuid"`
	CreatedAt       *time.Time `db:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at"`
}

const batchColumns = `id, uuid::text as uuid, organization_id, geofence_id, geofence_revision, request_hash, status, created_by,
	application_uuid::text as application_uuid, created_at, updated_at`

func batchWhere(ctx context.Context, where string, args ...any) (*batchRow, error) {
	found, err := db.Select[batchRow](ctx, `select `+batchColumns+` from public.geofence_activation_batches where `+where+` limit 1`, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// BatchOf is the geofence's activation with the UUID, or nil.
func BatchOf(ctx context.Context, fence int64, uuid string) (*Batch, error) {
	found, err := batchWhere(ctx, `geofence_id = ? and uuid = ?`, fence, uuid)
	if err != nil || found == nil {
		return nil, err
	}

	return &Batch{found}, nil
}

// Batch is an activation of a geofence.
type Batch struct{ row *batchRow }

// NoBatch is the answer to a path that names no activation of the geofence.
func NoBatch() *web.Response {
	return api.Message(http.StatusNotFound, "No query results for model ["+batchModel+"].")
}

// existingBatch is the activation already made under the operation UUID, refused when
// it was made for another request.
func existingBatch(ctx context.Context, organization Organization, fence *Fence, operation, hash string, actor *int64, application *string) (*batchRow, error) {
	existing, err := batchWhere(ctx, `uuid = ?`, operation)
	if err != nil || existing == nil {
		return nil, err
	}
	sameFence := fence == nil || existing.GeofenceID == fence.ID
	sameActor := (existing.CreatedBy == nil && actor == nil) || (existing.CreatedBy != nil && actor != nil && *existing.CreatedBy == *actor)
	sameApplication := (existing.ApplicationUUID == nil && application == nil) ||
		(existing.ApplicationUUID != nil && application != nil && *existing.ApplicationUUID == *application)
	if existing.OrganizationID != organization.ID || !sameFence || existing.RequestHash != hash || !sameActor || !sameApplication {
		return nil, refuse(api.Message(http.StatusConflict, "The operation UUID was already used for a different geofence activation."))
	}

	return existing, nil
}

// bindingRow is a device's location binding, with the device.
type bindingRow struct {
	ID                     int64   `db:"id"`
	UUID                   string  `db:"uuid"`
	ConfigurationUUID      string  `db:"configuration_uuid"`
	Generation             int64   `db:"generation"`
	LatitudeParameterUUID  string  `db:"latitude_parameter_uuid"`
	LongitudeParameterUUID string  `db:"longitude_parameter_uuid"`
	AccuracyParameterUUID  *string `db:"accuracy_parameter_uuid"`
	MaxAgeSeconds          int64   `db:"max_age_seconds"`
	MaxFutureSkewSeconds   int64   `db:"max_future_skew_seconds"`
	AllowUnknownAccuracy   bool    `db:"allow_unknown_accuracy"`
	Revision               int64   `db:"revision"`
	DeviceUUID             string  `db:"device_uuid"`
	DeviceName             string  `db:"device_name"`
}

const bindingColumns = `b.id, b.uuid::text as uuid, b.configuration_uuid::text as configuration_uuid, b.generation,
	b.latitude_parameter_uuid::text as latitude_parameter_uuid, b.longitude_parameter_uuid::text as longitude_parameter_uuid,
	b.accuracy_parameter_uuid::text as accuracy_parameter_uuid, b.max_age_seconds, b.max_future_skew_seconds, b.allow_unknown_accuracy, b.revision,
	d.uuid::text as device_uuid, d.name as device_name`

// view is the binding as a geofence's workflow carries it (`location-binding.v1`).
func (b bindingRow) view(organization string) *php.Object {
	view := php.NewObject()
	view.Set("schema_version", "location-binding.v1")
	view.Set("uuid", b.UUID)
	view.Set("revision", php.Int(b.Revision))
	view.Set("configuration_uuid", b.ConfigurationUUID)
	view.Set("generation", php.Int(b.Generation))
	view.Set("latitude_parameter_uuid", b.LatitudeParameterUUID)
	view.Set("longitude_parameter_uuid", b.LongitudeParameterUUID)
	if b.AccuracyParameterUUID != nil {
		view.Set("accuracy_parameter_uuid", *b.AccuracyParameterUUID)
	} else {
		view.Set("accuracy_parameter_uuid", nil)
	}
	view.Set("max_age_seconds", php.Int(b.MaxAgeSeconds))
	view.Set("max_future_skew_seconds", php.Int(b.MaxFutureSkewSeconds))
	view.Set("allow_unknown_accuracy", b.AllowUnknownAccuracy)
	view.Set("organization_uuid", organization)
	view.Set("device_uuid", b.DeviceUUID)
	view.Set("pairing", "same_event")

	return view
}

// workflowRow is what a geofence keeps of a device's workflow.
type workflowRow struct {
	ID                   int64  `db:"id"`
	UUID                 string `db:"uuid"`
	DraftRevision        int64  `db:"draft_revision"`
	DeploymentGeneration int64  `db:"deployment_generation"`
	UpdatedBy            *int64 `db:"updated_by"`
}

func workflowOf(ctx context.Context, id int64) (*workflowRow, error) {
	found, err := db.Select[workflowRow](ctx, `select id, uuid::text as uuid, draft_revision, deployment_generation, updated_by
		from public.automation_workflows where id = ?`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// compiled is one assignment, its workflow compiled.
type compiled struct {
	binding    bindingRow
	workflow   *workflowRow
	graph      *php.Object
	definition php.Value
	hash       php.Value
	assignment Assignment
}

// now is the time a model would stamp, to the second.
func now(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// stored is a time as a `timestamp` column without a zone holds it.
func stored(at time.Time) string { return at.Format(time.DateTime) }

// SaveAndActivate is GeofenceService::saveAndActivate: the geofence saved, a workflow
// per device compiled and written, the removed devices' turned off, every one asked of
// the runtime once the transaction commits; asked again under the same operation UUID,
// the activation already made. actor is the person, application the application's
// UUID, whichever asked.
func SaveAndActivate(ctx context.Context, organization Organization, fence *Fence, in Input, actor *int64, application *string) (*php.Object, error) {
	hash := RequestHash(fence, in)
	if existing, err := existingBatch(ctx, organization, fence, in.Operation, hash, actor, application); err != nil {
		return nil, err
	} else if existing != nil {
		found, err := db.Select[Fence](ctx, `select `+fenceColumns+` from public.geofences where organization_id = ? and id = ?`, organization.ID, existing.GeofenceID)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, refuse(NoFence())
		}

		return answer(ctx, found[0].ID, existing.ID)
	}

	var items []compiled
	for _, assignment := range in.Assignments {
		bindings, err := db.Select[bindingRow](ctx, `select `+bindingColumns+` from public.device_location_bindings b join public.devices d on d.id = b.device_id
			where b.organization_id = ? and d.uuid = ? limit 1`, organization.ID, assignment.Device)
		if err != nil {
			return nil, err
		}
		if len(bindings) == 0 {
			return nil, refuse(api.Message(http.StatusNotFound, "No query results for model ["+bindingModel+"]."))
		}
		binding := bindings[0]
		var workflow *workflowRow
		if fence != nil {
			kept, err := db.Select[int64](ctx, `select automation_workflow_id from public.geofence_assignments
				where geofence_id = ? and device_location_binding_id = ? limit 1`, fence.ID, binding.ID)
			if err != nil {
				return nil, err
			}
			if len(kept) > 0 {
				if workflow, err = workflowOf(ctx, kept[0]); err != nil {
					return nil, err
				}
			}
		}
		uuid := str.UUID()
		if workflow != nil {
			uuid = workflow.UUID
		}
		graph := graphOf(uuid, binding.view(organization.UUID), in.Geometry, assignment.Policy)
		body := php.NewObject()
		body.Set("workflow", graph)
		result, refused, err := runtime.Post(ctx, "/internal/workflows/compile", body)
		if err != nil {
			return nil, err
		}
		if refused != nil {
			return nil, refuse(refused)
		}
		compiledAs, _ := php.ObjectOf(result)
		if compiledAs == nil {
			compiledAs = php.NewObject()
		}
		valid, _ := compiledAs.Get("valid")
		definition, _ := compiledAs.Get("definition")
		definitionHash, _ := compiledAs.Get("definition_hash")
		if !rules.Truthy(valid) || definition == nil || definitionHash == nil {
			return nil, refuse(api.Message(http.StatusUnprocessableEntity, "The runtime rejected this geofence."))
		}
		items = append(items, compiled{binding: binding, workflow: workflow, graph: graph, definition: definition, hash: definitionHash, assignment: assignment})
	}

	var fenceID, batchID int64
	created := false
	// Tried again after a deadlock: the runtime's report of a device holds its workflow and
	// assignment while its audit waits for the organization, which is locked first here.
	err := db.TransactionWithAttempts(ctx, 3, func(ctx context.Context) error {
		if _, err := db.SelectOne[int64](ctx, `select id from public.organizations where id = ? for update`, organization.ID); err != nil {
			return err
		}
		if existing, err := existingBatch(ctx, organization, fence, in.Operation, hash, actor, application); err != nil {
			return err
		} else if existing != nil {
			fenceID, batchID = existing.GeofenceID, existing.ID

			return nil
		}
		at := now(ctx)
		geometry := php.EncodeStored(in.Geometry, false)
		saved := Fence{}
		if fence != nil {
			locked, err := db.Select[Fence](ctx, `select `+fenceColumns+` from public.geofences where id = ? for update`, fence.ID)
			if err != nil {
				return err
			}
			if len(locked) == 0 {
				return refuse(NoFence())
			}
			saved = locked[0]
			if saved.OrganizationID != organization.ID {
				return refuse(api.Message(http.StatusNotFound, ""))
			}
			if saved.Revision != in.Expected {
				return refuse(api.Message(http.StatusConflict, "The geofence changed. Reload before saving."))
			}
			by := saved.UpdatedBy
			if actor != nil {
				by = actor
			}
			saved.Name, saved.Revision, saved.UpdatedBy = in.Name, saved.Revision+1, by
			if _, err := db.Exec(ctx, `update public.geofences set name = ?, geometry = ?::json, revision = ?, updated_by = ?, updated_at = ? where id = ?`,
				saved.Name, geometry, saved.Revision, by, at, saved.ID); err != nil {
				return err
			}
		} else {
			if in.Expected != 0 {
				return refuse(api.Message(http.StatusConflict, "A new geofence must start at revision zero."))
			}
			saved = Fence{UUID: str.UUID(), OrganizationID: organization.ID, Name: in.Name, Revision: 1, CreatedBy: actor, UpdatedBy: actor}
			id, err := db.SelectOne[int64](ctx, `insert into public.geofences (uuid, organization_id, name, geometry, revision, created_by, updated_by, created_at, updated_at)
				values (?, ?, ?, ?::json, 1, ?, ?, ?, ?) returning id`, saved.UUID, organization.ID, saved.Name, geometry, actor, actor, at, at)
			if err != nil {
				return err
			}
			saved.ID = id
		}
		fenceID = saved.ID

		selected := make([]any, 0, len(items))
		for _, item := range items {
			selected = append(selected, item.binding.ID)
		}
		removed, err := db.Select[struct {
			ID        int64   `db:"id"`
			UUID      string  `db:"uuid"`
			Binding   int64   `db:"device_location_binding_id"`
			Status    string  `db:"status"`
			Desired   int64   `db:"desired_geofence_revision"`
			Workflow  int64   `db:"automation_workflow_id"`
			Diagnosis *string `db:"diagnostic"`
		}](ctx, `select id, uuid::text as uuid, device_location_binding_id, status, desired_geofence_revision, automation_workflow_id, diagnostic
			from public.geofence_assignments where geofence_id = ? and device_location_binding_id not in (`+marks(len(selected))+`) order by id for update`,
			append([]any{saved.ID}, selected...)...)
		if err != nil {
			return err
		}
		batchID, err = db.SelectOne[int64](ctx, `insert into public.geofence_activation_batches
			(uuid, organization_id, geofence_id, geofence_revision, status, request_hash, created_by, application_uuid, created_at, updated_at)
			values (?, ?, ?, ?, 'pending', ?, ?, ?, ?, ?) returning id`,
			in.Operation, organization.ID, saved.ID, saved.Revision, hash, actor, application, at, at)
		if err != nil {
			return err
		}

		for _, item := range items {
			name := saved.Name + " — " + item.binding.DeviceName
			workflowText := php.EncodeStored(item.graph, false)
			definition := php.EncodeStored(item.definition, false)
			hash := rules.String(item.hash)
			var workflowID, revision int64
			var workflowUUID string
			if item.workflow != nil {
				by := item.workflow.UpdatedBy
				if actor != nil {
					by = actor
				}
				workflowID, workflowUUID, revision = item.workflow.ID, item.workflow.UUID, item.workflow.DraftRevision+1
				if _, err := db.Exec(ctx, `update public.automation_workflows set name = ?, workflow = ?::json, definition = ?::json, definition_hash = ?,
					draft_revision = ?, updated_by = ?, updated_at = ? where id = ?`, name, workflowText, definition, hash, revision, by, stored(at), workflowID); err != nil {
					return err
				}
			} else {
				uuid, _ := item.graph.Get("uuid")
				workflowUUID, revision = rules.String(uuid), 1
				workflowID, err = db.SelectOne[int64](ctx, `insert into public.automation_workflows
					(uuid, organization_id, name, draft_revision, workflow, definition, definition_hash, updated_by, created_at, updated_at)
					values (?, ?, ?, 1, ?::json, ?::json, ?, ?, ?, ?) returning id`,
					workflowUUID, organization.ID, name, workflowText, definition, hash, actor, stored(at), stored(at))
				if err != nil {
					return err
				}
			}
			// The snapshot holds the graph as the model reads it back.
			graph, _ := php.Decode([]byte(workflowText))
			snapshot := php.NewObject()
			snapshot.Set("uuid", workflowUUID)
			snapshot.Set("name", name)
			snapshot.Set("draft_revision", php.Int(revision))
			snapshot.Set("workflow", graph)
			snapshot.Set("definition_hash", hash)
			if _, err := db.Exec(ctx, `insert into public.automation_workflow_revisions (automation_workflow_id, revision, snapshot, created_by, created_at)
				values (?, ?, ?::json, ?, ?)`, workflowID, revision, php.EncodeStored(snapshot, false), actor, stored(at)); err != nil {
				return err
			}

			policy := php.EncodeStored(item.assignment.Policy, false)
			assignment, err := keepAssignment(ctx, organization.ID, saved, item.binding.ID, workflowID, policy, at)
			if err != nil {
				return err
			}
			if err := addItem(ctx, batchID, assignment.id, assignment.uuid, item.binding.DeviceUUID, "active", at); err != nil {
				return err
			}
		}
		for _, assignment := range removed {
			if assignment.Status != "removing" || assignment.Desired != saved.Revision {
				if _, err := db.Exec(ctx, `update public.geofence_assignments set status = 'removing', desired_geofence_revision = ?, updated_at = ? where id = ?`,
					saved.Revision, at, assignment.ID); err != nil {
					return err
				}
			}
			device, err := db.Select[string](ctx, `select d.uuid::text from public.device_location_bindings b join public.devices d on d.id = b.device_id
				where b.id = ?`, assignment.Binding)
			if err != nil {
				return err
			}
			if len(device) == 0 {
				return refuse(api.Message(http.StatusNotFound, "No query results for model ["+bindingModel+"] "+strconv.FormatInt(assignment.Binding, 10)))
			}
			if err := addItem(ctx, batchID, assignment.ID, assignment.UUID, device[0], "inactive", at); err != nil {
				return err
			}
		}
		organizationID := organization.ID
		var applicationUUID any
		if application != nil {
			applicationUUID = *application
		}
		if err := audit.Record(ctx, audit.Entry{Action: "geofence.saved_and_activated", Organization: &organizationID, Actor: actor, SubjectUUID: saved.UUID,
			Details: map[string]any{"revision": saved.Revision, "operation_uuid": in.Operation, "application_uuid": applicationUUID}}); err != nil {
			return err
		}
		created = true

		return askLater(ctx, batchID)
	})
	if err != nil {
		return nil, err
	}
	if created {
		if err := dispatch(ctx, batchID, 0); err != nil {
			return nil, err
		}
	}

	return answer(ctx, fenceID, batchID)
}

// answer is what saving a geofence answers: the geofence and its activation.
func answer(ctx context.Context, fenceID, batchID int64) (*php.Object, error) {
	fence, err := db.SelectOne[Fence](ctx, `select `+fenceColumns+` from public.geofences where id = ?`, fenceID)
	if err != nil {
		return nil, err
	}
	view, err := View(ctx, &fence)
	if err != nil {
		return nil, err
	}
	batch, err := batchWhere(ctx, `id = ?`, batchID)
	if err != nil {
		return nil, err
	}
	activation, err := (&Batch{batch}).View(ctx)
	if err != nil {
		return nil, err
	}
	out := php.NewObject()
	out.Set("data", view)
	out.Set("activation", activation)

	return out, nil
}

func marks(n int) string {
	if n == 0 {
		return "null"
	}

	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

type keptAssignment struct {
	id   int64
	uuid string
}

// keepAssignment is GeofenceAssignment::updateOrCreate for the geofence and binding:
// what changed is written, and nothing when nothing did.
func keepAssignment(ctx context.Context, organization int64, fence Fence, binding, workflow int64, policy string, at time.Time) (keptAssignment, error) {
	found, err := db.Select[struct {
		ID           int64   `db:"id"`
		UUID         string  `db:"uuid"`
		Organization int64   `db:"organization_id"`
		Workflow     int64   `db:"automation_workflow_id"`
		Policy       string  `db:"policy"`
		Desired      int64   `db:"desired_geofence_revision"`
		Status       string  `db:"status"`
		Diagnostic   *string `db:"diagnostic"`
	}](ctx, `select id, uuid::text as uuid, organization_id, automation_workflow_id, policy::text as policy, desired_geofence_revision, status, diagnostic
		from public.geofence_assignments where geofence_id = ? and device_location_binding_id = ? limit 1`, fence.ID, binding)
	if err != nil {
		return keptAssignment{}, err
	}
	if len(found) == 0 {
		uuid := str.UUID()
		id, err := db.SelectOne[int64](ctx, `insert into public.geofence_assignments
			(uuid, geofence_id, device_location_binding_id, organization_id, automation_workflow_id, policy, desired_geofence_revision, status, diagnostic, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?::json, ?, 'pending', null, ?, ?) returning id`, uuid, fence.ID, binding, organization, workflow, policy, fence.Revision, at, at)

		return keptAssignment{id: id, uuid: uuid}, err
	}
	old := found[0]
	// The model compares a json column by what it decodes to.
	decoded, _ := php.Decode([]byte(old.Policy))
	if old.Organization != organization || old.Workflow != workflow || php.EncodeStored(decoded, false) != policy || old.Desired != fence.Revision ||
		old.Status != "pending" || old.Diagnostic != nil {
		if _, err := db.Exec(ctx, `update public.geofence_assignments set organization_id = ?, automation_workflow_id = ?, policy = ?::json,
			desired_geofence_revision = ?, status = 'pending', diagnostic = null, updated_at = ? where id = ?`,
			organization, workflow, policy, fence.Revision, at, old.ID); err != nil {
			return keptAssignment{}, err
		}
	}

	return keptAssignment{id: old.ID, uuid: old.UUID}, nil
}

func addItem(ctx context.Context, batch, assignment int64, assignmentUUID, device, target string, at time.Time) error {
	_, err := db.Exec(ctx, `insert into public.geofence_activation_items
		(geofence_activation_batch_id, geofence_assignment_id, assignment_uuid, device_uuid, operation_uuid, target, status, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, 'pending', ?, ?)`, batch, assignment, assignmentUUID, device, str.UUID(), target, at, at)

	return err
}

// graphOf is the workflow that watches one device: its location, inside the polygon or
// not, outside for long enough, an alert.
func graphOf(uuid string, binding *php.Object, geometry php.Value, policy *php.Object) *php.Object {
	node := func(id, kind string, config *php.Object) *php.Object {
		n := php.NewObject()
		n.Set("id", id)
		n.Set("type", kind)
		n.Set("config", config)

		return n
	}
	source := php.NewObject()
	source.Set("binding", binding)
	membership := php.NewObject()
	membership.Set("geometry", geometry)
	uncertainty, _ := policy.Get("uncertainty_metres")
	membership.Set("uncertainty_metres", uncertainty)
	sustained := php.NewObject()
	for _, key := range policyKeys[:3] {
		value, _ := policy.Get(key)
		sustained.Set(key, value)
	}
	edges := php.List{}
	for _, pair := range [][2]string{{"0", "1"}, {"1", "2"}, {"2", "3"}} {
		edge := php.NewObject()
		edge.Set("source", pair[0])
		edge.Set("target", pair[1])
		edges = append(edges, edge)
	}
	graph := php.NewObject()
	graph.Set("schema_version", "automation-workflow.v1")
	graph.Set("uuid", uuid)
	graph.Set("version_uuid", str.UUID())
	graph.Set("nodes", php.List{node("0", "location.source.v1", source), node("1", "geofence.membership.v1", membership),
		node("2", "condition.sustained.v1", sustained), node("3", "alert.condition.v1", php.NewObject())})
	graph.Set("edges", edges)

	return graph
}

// itemRow is a row of `geofence_activation_items`.
type itemRow struct {
	ID             int64   `db:"id"`
	AssignmentID   *int64  `db:"geofence_assignment_id"`
	AssignmentUUID string  `db:"assignment_uuid"`
	DeviceUUID     string  `db:"device_uuid"`
	OperationUUID  string  `db:"operation_uuid"`
	Target         string  `db:"target"`
	Status         string  `db:"status"`
	Diagnostic     *string `db:"diagnostic"`
}

const itemColumns = `id, geofence_assignment_id, assignment_uuid::text as assignment_uuid, device_uuid::text as device_uuid,
	operation_uuid::text as operation_uuid, target, status, diagnostic`

var missingModel = regexp.MustCompile(`^No query results for model \[(?:[A-Za-z]+\\)*([A-Za-z]+)\]`)

// dispatch asks the runtime for each item of the activation nobody asked for, or the one
// item: an item whose request is refused fails with the reason, and the rest are still
// asked.
func dispatch(ctx context.Context, batchID, only int64) error {
	batch, err := batchWhere(ctx, `id = ?`, batchID)
	if err != nil {
		return err
	}
	query, args := `select `+itemColumns+` from public.geofence_activation_items i where geofence_activation_batch_id = ? and `+unasked, []any{batchID}
	if only != 0 {
		query, args = query+` and id = ?`, append(args, only)
	}
	items, err := db.Select[itemRow](ctx, query+` order by id`, args...)
	if err != nil {
		return err
	}
	for _, item := range items {
		var assignment *int64
		diagnostic := ""
		failed := false
		if item.AssignmentID != nil {
			exists, err := db.Select[int64](ctx, `select automation_workflow_id from public.geofence_assignments where id = ?`, *item.AssignmentID)
			if err != nil {
				return err
			}
			if len(exists) > 0 {
				assignment = item.AssignmentID
				workflow, err := workflowOf(ctx, exists[0])
				if err != nil {
					return err
				}
				if workflow == nil {
					failed, diagnostic = true, gone(workflowModel)
				} else {
					by := batch.CreatedBy
					if by == nil {
						by = workflow.UpdatedBy
					}
					_, err := devices.RequestGeofenceDeployment(ctx, workflow.ID, by, item.OperationUUID, item.Target, workflow.DraftRevision, workflow.DeploymentGeneration)
					if refused := input.AnswerOf(err); refused != nil {
						failed, diagnostic = true, reasonOf(refused)
					} else if err != nil {
						return err
					}
				}
			} else {
				failed, diagnostic = true, gone(assignmentModel)
			}
		} else {
			failed, diagnostic = true, gone(assignmentModel)
		}
		if !failed {
			continue
		}
		at := now(ctx)
		// Asked by the other of the request and its job meanwhile, or retried, it did not fail.
		noted, err := db.Exec(ctx, `update public.geofence_activation_items i set status = 'failed', diagnostic = ?, updated_at = ?
			where id = ? and operation_uuid = ? and `+unasked, diagnostic, at, item.ID, item.OperationUUID)
		if err != nil {
			return err
		}
		if rows, _ := noted.RowsAffected(); rows > 0 && assignment != nil {
			// A retried item of an older activation says nothing of a newer one's.
			if _, err := db.Exec(ctx, `update public.geofence_assignments a set status = 'failed', diagnostic = ?, updated_at = ?
				where a.id = ? and (a.status <> 'failed' or a.diagnostic is distinct from ?)
					and not exists (select 1 from public.geofence_activation_items later where later.geofence_assignment_id = a.id and later.id > ?)`,
				diagnostic, at, *assignment, diagnostic, item.ID); err != nil {
				return err
			}
		}
	}

	return devices.RollUpGeofenceActivation(ctx, batchID)
}

// gone is why an item failed when a row it needs is not there.
func gone(class string) string {
	base := class[strings.LastIndex(class, `\`)+1:]
	var words strings.Builder
	for i, r := range base {
		if unicode.IsUpper(r) {
			if i > 0 {
				words.WriteByte(' ')
			}
			r = unicode.ToLower(r)
		}
		words.WriteRune(r)
	}

	return "The " + words.String() + " for this activation no longer exists."
}

// reasonOf is the message of a refused deployment request, as the exception carries
// it: a missing row named as the model it is.
func reasonOf(refused *web.Response) string {
	message := messageOf(refused)
	if refused.Status == http.StatusNotFound {
		if found := missingModel.FindStringSubmatch(message); found != nil {
			return gone(found[1])
		}
	}

	return message
}

// messageOf is an exception's message, from the answer it became: a validation
// failure's summary, or the message.
func messageOf(answer *web.Response) string {
	decoded, _ := php.Decode(answer.Body)
	body, _ := php.ObjectOf(decoded)
	if body == nil {
		return ""
	}
	message, _ := body.Get("message")

	return rules.String(message)
}

// Retry is GeofenceService::retry: a failed item asked of the runtime again, under a
// new operation UUID.
func (b *Batch) Retry(ctx context.Context, item int64) (*php.Object, error) {
	found, err := db.Select[itemRow](ctx, `select `+itemColumns+` from public.geofence_activation_items
		where geofence_activation_batch_id = ? and id = ? limit 1`, b.row.ID, item)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, refuse(api.Message(http.StatusNotFound, "Not found."))
	}
	if found[0].Status != "failed" {
		return nil, refuse(api.Message(http.StatusConflict, "Only a failed activation can be retried."))
	}
	// Asked again, an old removal would turn off a device added back since.
	overtaken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.geofence_activation_items
		where geofence_assignment_id = ? and id > ? and target <> ?)`, found[0].AssignmentID, item, found[0].Target)
	if err != nil {
		return nil, err
	}
	if overtaken {
		return nil, refuse(api.Message(http.StatusConflict, "A later activation has changed this device. Save the geofence again."))
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.geofence_activation_items set operation_uuid = ?, status = 'pending', diagnostic = null, updated_at = ? where id = ?`,
			str.UUID(), now(ctx), item); err != nil {
			return err
		}

		return askLater(ctx, b.row.ID)
	})
	if err != nil {
		return nil, err
	}
	if err := dispatch(ctx, b.row.ID, item); err != nil {
		return nil, err
	}
	fresh, err := batchWhere(ctx, `id = ?`, b.row.ID)
	if err != nil {
		return nil, err
	}

	return (&Batch{fresh}).View(ctx)
}

// View is GeofenceService::batch: the activation and its items. The runtime's answers
// are settled as they arrive (devices.SettleGeofenceActivation), so this only reads;
// answers that came before that was so are settled by whoever reads them first.
func (b *Batch) View(ctx context.Context) (*php.Object, error) {
	unsettled, err := devices.UnsettledGeofenceOperations(ctx, b.row.ID)
	if err != nil {
		return nil, err
	}
	for _, operation := range unsettled {
		if err := devices.SettleGeofenceActivation(ctx, operation); err != nil {
			return nil, err
		}
	}
	// The activation before its items: one still pending is read again, and one that is
	// over shows no item as pending.
	row, err := batchWhere(ctx, `id = ?`, b.row.ID)
	if err != nil {
		return nil, err
	}
	rows, err := db.Select[itemRow](ctx, `select `+itemColumns+` from public.geofence_activation_items where geofence_activation_batch_id = ? order by id`, b.row.ID)
	if err != nil {
		return nil, err
	}
	// A device move whose requests were all refused left its activation pending.
	if row.Status == "pending" && !slices.ContainsFunc(rows, func(item itemRow) bool { return item.Status == "pending" }) {
		if err := devices.RollUpGeofenceActivation(ctx, row.ID); err != nil {
			return nil, err
		}
		if row, err = batchWhere(ctx, `id = ?`, row.ID); err != nil {
			return nil, err
		}
	}
	items := php.List{}
	for _, item := range rows {
		view := php.NewObject()
		view.Set("id", php.Int(item.ID))
		view.Set("assignment_uuid", item.AssignmentUUID)
		view.Set("device_uuid", item.DeviceUUID)
		view.Set("operation_uuid", item.OperationUUID)
		view.Set("target", item.Target)
		view.Set("status", item.Status)
		view.Set("diagnostic", textOrNull(item.Diagnostic))
		items = append(items, view)
	}
	view := php.NewObject()
	view.Set("uuid", row.UUID)
	view.Set("geofence_revision", php.Int(row.Revision))
	view.Set("status", row.Status)
	view.Set("created_at", stamp(row.CreatedAt))
	view.Set("updated_at", stamp(row.UpdatedAt))
	view.Set("items", items)

	return view, nil
}

func contains(values []string, value string) bool {
	for _, one := range values {
		if one == value {
			return true
		}
	}

	return false
}

func sameText(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// View is GeofenceService::view: the geofence and every assignment, with its device and
// the state of its workflow.
func View(ctx context.Context, fence *Fence) (*php.Object, error) {
	geometry, _ := php.Decode([]byte(fence.Geometry))
	view := php.NewObject()
	view.Set("uuid", fence.UUID)
	view.Set("name", fence.Name)
	view.Set("geometry", geometry)
	view.Set("revision", php.Int(fence.Revision))
	view.Set("created_at", stamp(fence.CreatedAt))
	view.Set("updated_at", stamp(fence.UpdatedAt))
	rows, err := db.Select[struct {
		UUID         string  `db:"uuid"`
		Policy       string  `db:"policy"`
		Desired      int64   `db:"desired_geofence_revision"`
		Applied      *int64  `db:"applied_geofence_revision"`
		Status       string  `db:"status"`
		Target       string  `db:"target"`
		Diagnostic   *string `db:"diagnostic"`
		DeviceUUID   string  `db:"device_uuid"`
		DeviceName   string  `db:"device_name"`
		DeviceCode   *string `db:"device_code"`
		WorkflowUUID string  `db:"workflow_uuid"`
		Deployment   string  `db:"deployment_status"`
	}](ctx, `select a.uuid::text as uuid, a.policy::text as policy, a.desired_geofence_revision, a.applied_geofence_revision, a.status, a.diagnostic,
			-- A rule that failed was being turned on or off: what was last asked of it says which.
			case a.status when 'removing' then 'inactive' when 'failed' then coalesce((select i.target from public.geofence_activation_items i
				where i.geofence_assignment_id = a.id order by i.id desc limit 1), 'active') else 'active' end as target,
			d.uuid::text as device_uuid, d.name as device_name, d.code as device_code, w.uuid::text as workflow_uuid, w.deployment_status
		from public.geofence_assignments a
		join public.device_location_bindings b on b.id = a.device_location_binding_id
		join public.devices d on d.id = b.device_id
		join public.automation_workflows w on w.id = a.automation_workflow_id
		where a.geofence_id = ? order by a.id`, fence.ID)
	if err != nil {
		return nil, err
	}
	assignments := php.List{}
	for _, row := range rows {
		policy, _ := php.Decode([]byte(row.Policy))
		one := php.NewObject()
		one.Set("uuid", row.UUID)
		one.Set("policy", policy)
		one.Set("desired_geofence_revision", php.Int(row.Desired))
		if row.Applied != nil {
			one.Set("applied_geofence_revision", php.Int(*row.Applied))
		} else {
			one.Set("applied_geofence_revision", nil)
		}
		one.Set("status", row.Status)
		one.Set("target", row.Target)
		one.Set("diagnostic", textOrNull(row.Diagnostic))
		device := php.NewObject()
		device.Set("uuid", row.DeviceUUID)
		device.Set("name", row.DeviceName)
		device.Set("code", textOrNull(row.DeviceCode))
		one.Set("device", device)
		one.Set("workflow_uuid", row.WorkflowUUID)
		one.Set("deployment_status", row.Deployment)
		assignments = append(assignments, one)
	}
	view.Set("assignments", assignments)

	return view, nil
}

// Filtered is a geofence's view with only the assignments of the devices named.
func Filtered(view *php.Object, devices []string) *php.Object {
	all, _ := view.Get("assignments")
	kept := php.List{}
	for _, one := range all.(php.List) {
		assignment := one.(*php.Object)
		device, _ := assignment.Get("device")
		uuid, _ := device.(*php.Object).Get("uuid")
		if contains(devices, rules.String(uuid)) {
			kept = append(kept, assignment)
		}
	}
	view.Set("assignments", kept)

	return view
}

// DeviceUUIDs are the devices a geofence's assignments watch.
func DeviceUUIDs(ctx context.Context, fence int64) ([]string, error) {
	return db.Select[string](ctx, `select d.uuid::text from public.device_location_bindings b join public.devices d on d.id = b.device_id
		where b.id in (select device_location_binding_id from public.geofence_assignments where geofence_id = ?)`, fence)
}

// stamp is a model's time as it serializes, or null.
func stamp(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return api.Stamp(*at)
}

// RemoveDevice is GeofenceService::removeDevice: a moved device leaves every geofence
// it is assigned to. Each geofence gets an activation that removes its assignments,
// asked of the runtime once the caller's transaction commits.
func RemoveDevice(ctx context.Context, organization, device int64, deviceUUID string, actor *int64) error {
	bindings, err := db.Select[int64](ctx, `select id from public.device_location_bindings where organization_id = ? and device_id = ? order by id limit 1`, organization, device)
	if err != nil || len(bindings) == 0 {
		return err
	}
	assignments, err := db.Select[struct {
		ID         int64
		UUID       string
		GeofenceID int64
	}](ctx, `select id, uuid::text as uuid, geofence_id from public.geofence_assignments
		where device_location_binding_id = ? and status != 'removing' order by id`, bindings[0])
	if err != nil {
		return err
	}
	var fences []int64
	byFence := map[int64][]int{}
	for i, assignment := range assignments {
		if _, seen := byFence[assignment.GeofenceID]; !seen {
			fences = append(fences, assignment.GeofenceID)
		}
		byFence[assignment.GeofenceID] = append(byFence[assignment.GeofenceID], i)
	}
	at := now(ctx)
	for _, fenceID := range fences {
		fence, err := db.SelectOne[struct {
			UUID     string
			Revision int64
		}](ctx, `select uuid::text as uuid, revision from public.geofences where id = ? for update`, fenceID)
		if err != nil {
			return err
		}
		sum := sha256.Sum256([]byte("device-moved:" + deviceUUID + ":" + fence.UUID))
		batch, err := db.SelectOne[int64](ctx, `insert into public.geofence_activation_batches
			(uuid, organization_id, geofence_id, geofence_revision, status, request_hash, created_by, created_at, updated_at)
			values (?, ?, ?, ?, 'pending', ?, ?, ?, ?) returning id`,
			str.UUID(), organization, fenceID, fence.Revision, hex.EncodeToString(sum[:]), actor, at, at)
		if err != nil {
			return err
		}
		for _, i := range byFence[fenceID] {
			assignment := assignments[i]
			if _, err := db.Exec(ctx, `update public.geofence_assignments set status = 'removing', updated_at = ? where id = ?`, at, assignment.ID); err != nil {
				return err
			}
			if err := addItem(ctx, batch, assignment.ID, assignment.UUID, deviceUUID, "inactive", at); err != nil {
				return err
			}
		}
		if err := askLater(ctx, batch); err != nil {
			return err
		}
		if err := db.AfterCommit(ctx, func(ctx context.Context) error { return dispatch(ctx, batch, 0) }); err != nil {
			return err
		}
	}

	return nil
}
