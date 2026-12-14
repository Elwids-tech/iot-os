package devicemoves

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/adapters"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/api"
	"app/support/conformance"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Confirming a move (MoveRequests, spec 031 research R1 and R10). The request is
// idempotent by `operation_uuid`; the review is rebuilt under both organizations' locks
// and must match the hash the person confirmed. Each active device then gets an
// ordinary deactivation that keeps its device-limit place, and the cutover runs once
// the runtime has stopped them all: here at once when none was active, else from
// ContinueDeviceMove. Each dashboard and automation to be archived must be confirmed
// on its own (FR-006).

// ConfirmRules are MoveRequests::rules: the review's, then the confirmation's own.
var ConfirmRules = append(append([][2]string{}, PreviewRules...),
	[2]string{"operation_uuid", "required|uuid"},
	[2]string{"preview_hash", "required|string|size:64"},
	[2]string{"origin", "sometimes|in:devices,device"},
	// Assistant cards confirm from PR 031-10.
	[2]string{"proposal_uuid", "sometimes|nullable|prohibited"},
	[2]string{"confirmed_archives", "sometimes|array|max:500"},
	[2]string{"confirmed_archives.*", "array:kind,uuid"},
	[2]string{"confirmed_archives.*.kind", "required|in:dashboard,automation"},
	[2]string{"confirmed_archives.*.uuid", "required|uuid"},
)

// AdapterMoves names what this build does not do yet: moving a device an OPC UA
// adapter feeds, whose cutover redeploys that adapter (OPC UA data source deployments
// are not in this build).
const AdapterMoves = "device moves through an OPC UA adapter"

// usedMessage refuses an operation UUID another move already used.
const usedMessage = "This move request was already used for a different move. Review the move and confirm it again."

// Store answers `POST .../device-moves`: the confirmation. A new move answers 202, the
// same request again 200 with the same move.
func Store(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := access.Authorize(ctx, authorization.DeviceMove); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if refused := Validate(fields, ConfirmRules); refused != nil {
		return refused
	}
	request := RequestOf(fields)
	request.lock = true
	operation := rules.String(fields.Values["operation_uuid"])
	confirmed := rules.String(fields.Values["preview_hash"])
	hash := requestHash(fields)
	answer, refused, err := confirm(ctx, in, request, operation, confirmed, hash, archivesOf(fields))
	if err != nil {
		if refused := input.AnswerOf(err); refused != nil {
			return refused
		}
		r.Report(err)

		return api.ServerError()
	}
	if refused != nil {
		return refused
	}

	return answer
}

// requestHash is the hash a move keeps of its request: sha256 of the canonical JSON of
// what the rules validated, without the operation UUID and with `origin` defaulting to
// `devices`.
func requestHash(fields *php.Object) string {
	body := php.NewObject()
	for _, rule := range ConfirmRules {
		name := rule[0]
		if strings.Contains(name, ".") || name == "operation_uuid" {
			continue
		}
		if value, sent := fields.Get(name); sent {
			body.Set(name, value)
		}
	}
	if origin, _ := body.Get("origin"); origin == nil {
		body.Set("origin", "devices")
	}
	sum := sha256.Sum256([]byte(php.EncodeCanonical(body)))

	return hex.EncodeToString(sum[:])
}

// archivesOf is what the request confirms archiving, as sorted, distinct `kind:uuid`.
func archivesOf(fields *php.Object) []string {
	listed, _ := php.ObjectOf(fields.Values["confirmed_archives"])
	seen := map[string]bool{}
	confirmed := []string{}
	if listed == nil {
		return confirmed
	}
	for _, key := range listed.Keys {
		item, _ := php.ObjectOf(listed.Values[key])
		if item == nil {
			continue
		}
		text := rules.String(item.Values["kind"]) + ":" + rules.String(item.Values["uuid"])
		if !seen[text] {
			seen[text] = true
			confirmed = append(confirmed, text)
		}
	}
	sort.Strings(confirmed)

	return confirmed
}

// confirm is MoveRequests::confirm and the controller's answer.
func confirm(ctx context.Context, in *access.Context, request Request, operation, confirmed, hash string, archives []string) (*web.Response, *web.Response, error) {
	if move, refused, err := existingMove(ctx, in, operation, hash); err != nil || refused != nil {
		return nil, refused, err
	} else if move != nil {
		return moveAnswer(ctx, *move, in.User, http.StatusOK)
	}
	mover, err := personOf(ctx, in.User)
	if err != nil {
		return nil, nil, err
	}
	target, refused, err := Target(ctx, in, mover, request.TargetUUID)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	var move *moveRow
	status := http.StatusAccepted
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockOrganizations(ctx, in.OrganizationID, target.ID); err != nil {
			return err
		}
		existing, refused, err := existingMove(ctx, in, operation, hash)
		if err != nil {
			return err
		}
		if refused != nil {
			return input.Refuse(refused)
		}
		if existing != nil {
			move, status = existing, http.StatusOK

			return nil
		}
		// Re-checked under the locks: the same account, and Device.move in both.
		mover, err := personOf(ctx, in.User)
		if err != nil {
			return err
		}
		source, err := db.SelectOne[organizationRow](ctx, `select `+organizationColumns+` from public.organizations where id = ?`, in.OrganizationID)
		if err != nil {
			return err
		}
		if !mover.can(source.ID, authorization.DeviceMove) {
			return input.Refuse(api.Message(http.StatusForbidden, ""))
		}
		target, refused, err := Target(ctx, in, mover, target.UUID)
		if err != nil {
			return err
		}
		if refused != nil {
			return input.Refuse(refused)
		}
		built, refused, err := Build(ctx, in, mover, target, request)
		if err != nil {
			return err
		}
		if refused != nil {
			return input.Refuse(refused)
		}
		review := built.Review
		if rules.String(review.Values["preview_hash"]) != confirmed {
			changed := php.NewObject()
			changed.Set("message", "The move changed since you reviewed it. Review it again before confirming.")
			changed.Set("review", review)

			return input.Refuse(runtime.JSON(changed).WithStatus(http.StatusConflict))
		}
		if review.Values["can_confirm"] != true {
			invalid := &api.Invalid{}
			for i, row := range built.Rows {
				blockers, _ := row.View.Values["blockers"].(php.List)
				if len(blockers) > 0 {
					invalid.Add("devices."+strconv.Itoa(i), rules.String(row.View.Values["name"])+": "+strings.Join(strs(blockers), "; ")+".")
				}
			}

			return input.Refuse(invalid.Response())
		}
		listed := listOf(review.Values["archives"])
		var expected, names []string
		for _, item := range listed {
			archived, _ := php.ObjectOf(item)
			expected = append(expected, rules.String(archived.Values["kind"])+":"+rules.String(archived.Values["uuid"]))
			names = append(names, rules.String(archived.Values["name"]))
		}
		sort.Strings(expected)
		if strings.Join(expected, "\n") != strings.Join(archives, "\n") || len(expected) != len(archives) {
			invalid := &api.Invalid{}
			if len(expected) == 0 {
				invalid.Add("confirmed_archives", "Nothing is archived in this move.")
			} else {
				invalid.Add("confirmed_archives", "Confirm archiving "+strings.Join(names, ", ")+" on its own.")
			}

			return input.Refuse(invalid.Response())
		}
		var ids []int64
		for _, row := range built.Rows {
			ids = append(ids, row.DeviceID)
		}
		fed, err := db.Select[int64](ctx, `select distinct c.device_adapter_id from public.device_installations i
			join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id where i.device_id in (?) and i.ended_at is null order by 1`, db.In(ids))
		if err != nil {
			return err
		}
		for _, adapter := range fed {
			opcua, err := adapters.RedeploysOPCUA(ctx, adapter)
			if err != nil {
				return err
			}
			if opcua {
				return input.Refuse(conformance.Refuse(AdapterMoves, conformance.NotPorted))
			}
		}

		created, err := createMove(ctx, in, source, target, built, operation, hash, request)
		if err != nil {
			return err
		}
		move = created

		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if status == http.StatusAccepted {
		fresh, err := moveByID(ctx, move.ID)
		if err != nil {
			return nil, nil, err
		}
		move = fresh
	}

	return moveAnswer(ctx, *move, in.User, status)
}

// createMove writes the move, its devices and items, stops the devices that run, and
// runs the cutover at once when none had to stop.
func createMove(ctx context.Context, in *access.Context, source organizationRow, target *organizationRow, built *Built, operation, hash string, request Request) (*moveRow, error) {
	review := built.Review
	now := date.Now(ctx).UTC().Truncate(time.Second)
	origin := "devices"
	moverID := in.User.ID
	history, _ := php.ObjectOf(review.Values["history"])
	automations, _ := php.ObjectOf(review.Values["automations"])
	account := source.BillingAccountID
	id, err := db.SelectOne[int64](ctx, `insert into public.device_moves (uuid, operation_uuid, request_hash, source_organization_id, target_organization_id,
		billing_account_id, mover_id, origin, include_history, turns_on_automations, status, review, confirmed_at, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'stopping', ?::jsonb, ?, ?, ?) returning id`,
		uuid.NewString(), operation, hash, source.ID, target.ID, account, moverID, request.origin(origin),
		history.Values["include"] == true, automations.Values["turn_on"] == true, php.EncodeStored(review, false), now, now, now)
	if err != nil {
		return nil, err
	}
	stopping := false
	reviewed := listOf(review.Values["devices"])
	for i, row := range built.Rows {
		var stop *string
		if row.Stops {
			stopped, err := devices.StopForMove(ctx, row.DeviceID, row.DraftRevision, moverID)
			if err != nil {
				return nil, err
			}
			stop = &stopped
			stopping = true
		}
		view, _ := php.ObjectOf(reviewed[i])
		successor, _ := php.ObjectOf(view.Values["successor"])
		var entity *int64
		if row.EntityID != 0 {
			entity = &row.EntityID
		}
		state := "waiting"
		if stop != nil {
			state = "stopping"
		}
		if _, err := db.Exec(ctx, `insert into public.device_move_devices (device_move_id, predecessor_device_id, name, code, target_entity_id, was_active,
			arrives_active, stop_operation_uuid, state, outstanding_key, created_at, updated_at) values (?, ?, ?, ?, ?, ?, ?, ?::uuid, ?, ?, ?, ?)`,
			id, row.DeviceID, rules.String(successor.Values["name"]), rules.String(successor.Values["code"]), entity, row.WasActive,
			view.Values["arrives_active"] == true, stop, state, row.DeviceID, now, now); err != nil {
			return nil, err
		}
	}
	for _, item := range built.Items {
		if _, err := db.Exec(ctx, `insert into public.device_move_items (device_move_id, kind, source_item_id, uses_only_moving, action, omitted, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?::jsonb, ?, ?)`, id, item.Kind, item.ID, item.View.Values["uses_only_moving"] == true,
			rules.String(item.View.Values["action"]), php.EncodeStored(item.View.Values["omitted"], false), now, now); err != nil {
			return nil, err
		}
	}
	move, err := moveByID(ctx, id)
	if err != nil {
		return nil, err
	}
	var names, successors []string
	for _, item := range reviewed {
		view, _ := php.ObjectOf(item)
		successor, _ := php.ObjectOf(view.Values["successor"])
		names = append(names, rules.String(view.Values["name"]))
		successors = append(successors, rules.String(successor.Values["name"]))
	}
	subject := moveSubject(move)
	if err := audit.Record(ctx, audit.Entry{Action: "device_move.started", Organization: &source.ID, Actor: &moverID, Subject: subject,
		Details: map[string]any{"target": target.Name, "devices": names}}); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "device_move.started", Organization: &target.ID, Actor: &moverID, Subject: subject,
		Details: map[string]any{"source": source.Name, "devices": successors}}); err != nil {
		return nil, err
	}
	if !stopping {
		if err := runCutover(ctx, id); err != nil {
			return nil, err
		}
	}

	return move, nil
}

// origin is the request's `origin`, or the default.
func (r Request) origin(otherwise string) string {
	if r.Origin != "" {
		return r.Origin
	}

	return otherwise
}

// existingMove is MoveRequests::existing: the move made under the operation UUID, if
// it is this person's same request from this organization; another request's is
// refused.
func existingMove(ctx context.Context, in *access.Context, operation, hash string) (*moveRow, *web.Response, error) {
	found, err := db.Select[struct {
		ID                   int64
		SourceOrganizationID int64
		MoverID              int64
		RequestHash          string
	}](ctx, `select id, source_organization_id, mover_id, request_hash from public.device_moves where operation_uuid = ? limit 1`, operation)
	if err != nil || len(found) == 0 {
		return nil, nil, err
	}
	move := found[0]
	if move.SourceOrganizationID != in.OrganizationID || move.MoverID != in.User.ID || move.RequestHash != hash {
		return nil, api.Message(http.StatusConflict, usedMessage), nil
	}
	row, err := moveByID(ctx, move.ID)

	return row, nil, err
}

// moveByID reads a move as its view reads it.
func moveByID(ctx context.Context, id int64) (*moveRow, error) {
	move, err := db.SelectOne[moveRow](ctx, `select id, uuid::text as uuid, source_organization_id, target_organization_id, mover_id, status,
		failure_reason, confirmed_at, cutover_at from public.device_moves where id = ?`, id)
	if err != nil {
		return nil, err
	}

	return &move, nil
}

// moveAnswer is the controller's `['data' => MoveView::for($move, $user)]`.
func moveAnswer(ctx context.Context, move moveRow, user *authentication.User, status int) (*web.Response, *web.Response, error) {
	view, err := moveView(ctx, move, user)
	if err != nil {
		return nil, nil, err
	}
	answer := php.NewObject()
	answer.Set("data", view)

	return runtime.JSON(answer).WithStatus(status), nil, nil
}

// moveSubject is the move as the activity log names it: it has no name.
func moveSubject(move *moveRow) *audit.Subject {
	return &audit.Subject{Type: moveClass, ID: move.ID, UUID: move.UUID}
}

// lockOrganizations locks both organizations of a move, in id order.
func lockOrganizations(ctx context.Context, a, b int64) error {
	_, err := db.Exec(ctx, `select id from public.organizations where id in (?, ?) order by id for update`, a, b)

	return err
}

// listOf is an array's values in order.
func listOf(value php.Value) []php.Value {
	object, isArray := php.ObjectOf(value)
	if !isArray {
		return nil
	}
	values := make([]php.Value, 0, len(object.Keys))
	for _, key := range object.Keys {
		values = append(values, object.Values[key])
	}

	return values
}

// strs is a list's values as text.
func strs(list php.List) []string {
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, rules.String(item))
	}

	return out
}
