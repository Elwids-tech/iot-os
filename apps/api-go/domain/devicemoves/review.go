package devicemoves

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/domain/integrations"
	"app/domain/profiles"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The review of a move (MovePreview, spec 031 contract § Review): what moves, what
// blocks it, how each device reports, what ends, which profile versions are copied, in
// sentences. It changes nothing. Its hash is what the confirmation must match, so a
// changed situation is reviewed again (research R10).

// Limit is MovePreview::LIMIT: the most devices one move takes.
const Limit = 100

// The blockers a device can have (MovePreview's constants).
const (
	blockedArchived = "Archived"
	blockedWaiting  = "Waiting for the runtime"
	blockedMoving   = "Already being moved"
	blockedDirect   = "Directly connected devices can’t be moved yet"
)

// errDevicesChanged is a device the request named that the lookup by UUID could not
// key again (PHP's undefined index on `$devices[$uuid]`), which PHP answers 500.
var errDevicesChanged = errors.New("a device of the move is not keyed by the UUID the request sent")

// PreviewRules are MovePreview::rules with CarriedItems::rules, in their order.
var PreviewRules = [][2]string{
	{"target_organization_uuid", "required|uuid"},
	{"device_uuids", "required|array|min:1|max:" + strconv.Itoa(Limit)},
	{"device_uuids.*", "required|uuid|distinct"},
	{"devices", "sometimes|array|max:" + strconv.Itoa(Limit)},
	{"devices.*", "array:uuid,name,code,site_uuid,entity_uuid"},
	{"devices.*.uuid", "required|uuid|distinct"},
	{"devices.*.name", "sometimes|string|max:255"},
	{"devices.*.code", "sometimes|string|max:128|regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/"},
	{"devices.*.site_uuid", "sometimes|nullable|uuid"},
	{"devices.*.entity_uuid", "sometimes|nullable|uuid"},
	{"items", "sometimes|array|max:500"},
	{"items.*", "array:kind,uuid,action"},
	{"items.*.kind", "required|in:dashboard,automation"},
	{"items.*.uuid", "required|uuid"},
	{"items.*.action", "required|in:move,copy,keep,archive"},
	{"include_history", "sometimes|boolean"},
	{"turn_on_automations", "sometimes|boolean"},
}

// Validate checks a review's or a confirmation's fields by rules, with MovePreview's
// messages: the device limit in words.
func Validate(fields *php.Object, written [][2]string) *web.Response {
	invalid := rules.Validate(fields, written)
	if !invalid.Any() {
		return nil
	}
	worded := &api.Invalid{}
	invalid.EachMessage(func(field, message string) {
		if field == "device_uuids" && strings.HasSuffix(message, " must not have more than "+strconv.Itoa(Limit)+" items.") {
			message = "Move at most " + strconv.Itoa(Limit) + " devices at a time."
		}
		worded.Add(field, message)
	})

	return worded.Response()
}

// Request is a validated review request, as `$request->validate()` leaves it.
type Request struct {
	TargetUUID  string
	DeviceUUIDs []string
	Overrides   []Override
	Items       []Choice
	History     bool
	TurnOn      bool
	// Origin is a confirmation's `origin`, or empty.
	Origin       string
	sentOverride bool
	// lock is whether the build locks the devices, for the confirmation.
	lock bool
}

// Override is what a request changes about one successor.
type Override struct {
	UUID                         string
	Name, Code                   *string
	SiteUUID, EntityUUID         *string
	sentSiteUUID, sentEntityUUID bool
}

// Choice is the action a request names for a dashboard or automation.
type Choice struct{ Kind, UUID, Action string }

// RequestOf reads a validated request.
func RequestOf(fields *php.Object) Request {
	request := Request{TargetUUID: rules.String(fields.Values["target_organization_uuid"])}
	if listed, ok := php.ObjectOf(fields.Values["device_uuids"]); ok {
		for _, key := range listed.Keys {
			request.DeviceUUIDs = append(request.DeviceUUIDs, rules.String(listed.Values[key]))
		}
	}
	if listed, ok := php.ObjectOf(fields.Values["devices"]); ok {
		request.sentOverride = true
		for _, key := range listed.Keys {
			entry, _ := php.ObjectOf(listed.Values[key])
			override := Override{UUID: rules.String(entry.Values["uuid"])}
			text := func(field string) *string {
				value, sent := entry.Get(field)
				if !sent || value == nil {
					return nil
				}
				written := rules.String(value)

				return &written
			}
			override.Name, override.Code, override.SiteUUID, override.EntityUUID = text("name"), text("code"), text("site_uuid"), text("entity_uuid")
			request.Overrides = append(request.Overrides, override)
		}
	}
	if listed, ok := php.ObjectOf(fields.Values["items"]); ok {
		for _, key := range listed.Keys {
			entry, _ := php.ObjectOf(listed.Values[key])
			request.Items = append(request.Items, Choice{Kind: rules.String(entry.Values["kind"]), UUID: rules.String(entry.Values["uuid"]), Action: rules.String(entry.Values["action"])})
		}
	}
	request.History = input.Bool(fields.Values["include_history"])
	request.TurnOn = input.Bool(fields.Values["turn_on_automations"])
	if origin := fields.Values["origin"]; origin != nil {
		request.Origin = rules.String(origin)
	}

	return request
}

// Preview answers `POST .../device-moves/preview`: what a move would do. It changes
// nothing.
func Preview(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := access.Authorize(ctx, authorization.DeviceMove); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if refused := Validate(fields, PreviewRules); refused != nil {
		return refused
	}
	request := RequestOf(fields)
	mover, err := personOf(ctx, in.User)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	target, refused, err := Target(ctx, in, mover, request.TargetUUID)
	if err == nil && refused == nil {
		var built *Built
		if built, refused, err = Build(ctx, in, mover, target, request); err == nil && refused == nil {
			return runtime.JSON(built.Review)
		}
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return refused
}

// Target is MovePreview::target: the target, when the person may move devices into it:
// another organization of the source's billing account where they are a member (else
// 404) holding `Device.move` (else 403).
func Target(ctx context.Context, in *access.Context, mover *person, uuid string) (*organizationRow, *web.Response, error) {
	found, err := db.Select[organizationRow](ctx, `select `+organizationColumns+` from public.organizations where uuid = ? and deleted_at is null limit 1`, uuid)
	if err != nil {
		return nil, nil, err
	}
	if len(found) == 0 || found[0].ID == in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, ""), nil
	}
	target := found[0]
	same, err := devices.SameBillingAccount(ctx, in.OrganizationID, target.ID)
	if err != nil {
		return nil, nil, err
	}
	if !same || !mover.member(target.ID) {
		return nil, api.Message(http.StatusNotFound, ""), nil
	}
	if !mover.can(target.ID, authorization.DeviceMove) {
		return nil, api.Message(http.StatusForbidden, ""), nil
	}

	return &target, nil, nil
}

// deviceRow is a device of the move, with its last applied configuration's definition.
type deviceRow struct {
	ID                           int64
	UUID                         string
	Code                         string
	Name                         string
	Lifecycle                    string
	DeploymentStatus             string
	DeploymentGeneration         int64
	DraftRevision                int64
	AppliedConfigurationUUID     *string
	LastAppliedConfigurationUUID *string
	Draft                        *string
	Definition                   *string
}

// artifactRow is a profile version a device of the move runs, of a profile of the source.
type artifactRow struct {
	ID          int64
	UUID        string
	Revision    int64
	Definition  string
	ProfileID   int64
	ProfileName string
	ProfileCode string
}

// Row is one device of a built review, with what the confirmation acts on.
type Row struct {
	DeviceID int64
	// Base is the configuration the successor starts from, or nil (MovePreview::baseDraft).
	Base *php.Object
	// ArtifactID is the source profile version it runs, or 0.
	ArtifactID int64
	// EntityID is where the successor goes in the target's hierarchy, or 0.
	EntityID  int64
	Pipe      *devices.MovePipe
	WasActive bool
	// Stops is whether the device runs a configuration the move must stop first.
	Stops bool
	// DraftRevision is the device's draft revision as the build read it.
	DraftRevision int64
	View          *php.Object
}

// Built is MovePreview::build: the review with its hash, and what the confirmation acts on.
type Built struct {
	Review *php.Object
	Rows   []Row
	Items  []CarriedRow
}

// Build is MovePreview::build for the request's devices. A refusal is the answer PHP
// gives: 404 for a device not in the source, 422 for an override that can't apply.
func Build(ctx context.Context, in *access.Context, mover *person, target *organizationRow, request Request) (*Built, *web.Response, error) {
	uuids := request.DeviceUUIDs
	found, err := db.Select[deviceRow](ctx, `select d.id, d.uuid::text as uuid, d.code, d.name, d.lifecycle, d.deployment_status, d.deployment_generation,
		d.draft_revision, d.applied_configuration_uuid::text as applied_configuration_uuid,
		d.last_applied_configuration_uuid::text as last_applied_configuration_uuid, d.draft::text as draft, c.definition::text as definition
		from public.devices d left join public.device_configurations c on c.uuid = d.last_applied_configuration_uuid
		where d.organization_id = ? and d.uuid in (?) order by d.id`+locking(request.lock), in.OrganizationID, db.In(uuids))
	if err != nil {
		return nil, nil, err
	}
	if len(found) != len(uuids) {
		return nil, api.Message(http.StatusNotFound, ""), nil
	}
	byUUID := map[string]deviceRow{}
	moving := []movingDevice{}
	var ids []int64
	for _, device := range found {
		byUUID[device.UUID] = device
		ids = append(ids, device.ID)
		moving = append(moving, movingDevice{ID: device.ID, UUID: device.UUID, Name: device.Name, Lifecycle: device.Lifecycle})
	}
	for _, uuid := range uuids {
		if _, ok := byUUID[uuid]; !ok {
			return nil, nil, errDevicesChanged
		}
	}
	overrides, refused, err := resolveOverrides(ctx, request.Overrides, uuids, target)
	if err != nil || refused != nil {
		return nil, refused, err
	}

	pending, err := db.Select[int64](ctx, `select distinct device_id from public.device_operations where device_id in (?) and status = 'pending'`, db.In(ids))
	if err != nil {
		return nil, nil, err
	}
	outstanding, err := db.Select[int64](ctx, `select outstanding_key from public.device_move_devices where outstanding_key in (?)`, db.In(ids))
	if err != nil {
		return nil, nil, err
	}
	canActivate := mover.can(target.ID, authorization.DeviceActivate)
	var wanted []string
	for _, uuid := range uuids {
		if override, ok := overrides[uuid]; ok && override.Code != nil {
			wanted = append(wanted, *override.Code)
		} else {
			wanted = append(wanted, byUUID[uuid].Code)
		}
	}
	takenCodes, err := db.Select[string](ctx, `select code from public.devices where organization_id = ? and code in (?)`, target.ID, db.In(wanted))
	if err != nil {
		return nil, nil, err
	}
	taken := map[string]bool{}
	for _, code := range takenCodes {
		taken[code] = true
	}
	sources, err := devices.MoveSources(ctx, in.OrganizationID, in.OrganizationName, ids)
	if err != nil {
		return nil, nil, err
	}

	var rows []Row
	codes := map[string]bool{}
	var artifacts []artifactRow
	for _, uuid := range uuids {
		device := byUUID[uuid]
		override := overrides[uuid]
		source := sources[device.ID]
		var blockers php.List = php.List{}
		switch {
		case device.Lifecycle == "archived":
			blockers = append(blockers, blockedArchived)
		case device.DeploymentStatus == "pending" || slices.Contains(pending, device.ID):
			blockers = append(blockers, blockedWaiting)
		}
		if slices.Contains(outstanding, device.ID) {
			blockers = append(blockers, blockedMoving)
		}
		if source.Direct != nil {
			blockers = append(blockers, blockedDirect)
		}
		var code string
		if override.Code != nil {
			code = *override.Code
			if taken[code] {
				blockers = append(blockers, "Code already used in "+target.Name)
			} else if codes[strings.ToLower(code)] {
				blockers = append(blockers, "Code already used by another device in this move")
			}
		} else {
			if code, err = freeCode(ctx, device.Code, target.ID, taken, codes); err != nil {
				return nil, nil, err
			}
		}
		codes[strings.ToLower(code)] = true

		base, err := baseDraft(device)
		if err != nil {
			return nil, nil, err
		}
		row := Row{DeviceID: device.ID, Base: base, EntityID: override.entityID, Pipe: source.Pipe, WasActive: device.Lifecycle == "active",
			Stops: device.AppliedConfigurationUUID != nil, DraftRevision: device.DraftRevision}
		if base != nil {
			artifactUUID, _ := base.Get("artifact_uuid")
			artifact, err := db.Select[artifactRow](ctx, `select a.id, a.uuid::text as uuid, a.revision, a.definition::text as definition,
				profile.id as profile_id, profile.name as profile_name, profile.code as profile_code
				from public.device_profile_artifacts a
				join public.device_profiles profile on profile.id = a.device_profile_id and profile.deleted_at is null and profile.organization_id = ?
				where a.uuid = ? limit 1`, in.OrganizationID, artifactUUID)
			if err != nil {
				return nil, nil, err
			}
			if len(artifact) > 0 {
				row.ArtifactID = artifact[0].ID
				if !slices.ContainsFunc(artifacts, func(kept artifactRow) bool { return kept.ID == artifact[0].ID }) {
					artifacts = append(artifacts, artifact[0])
				}
			}
		}

		successor := php.NewObject()
		if override.Name != nil {
			successor.Set("name", *override.Name)
		} else {
			successor.Set("name", device.Name)
		}
		successor.Set("code", code)
		successor.Set("site_uuid", textOrNull(override.siteOf))
		var reports php.Value
		switch {
		case source.Pipe != nil:
			through := php.NewObject()
			through.Set("kind", source.Pipe.Kind)
			through.Set("name", source.Pipe.Name)
			through.Set("owner_organization_name", source.Pipe.OwnerOrganizationName)
			through.Set("outcome", "stays")
			reports = through
		case source.Direct != nil:
			through := php.NewObject()
			through.Set("kind", "direct")
			through.Set("name", *source.Direct)
			through.Set("owner_organization_name", in.OrganizationName)
			through.Set("outcome", "moves")
			reports = through
		}
		returns, err := devices.ReturnsTo(ctx, device.ID, target.ID)
		if err != nil {
			return nil, nil, err
		}
		view := php.NewObject()
		view.Set("uuid", device.UUID)
		view.Set("name", device.Name)
		view.Set("code", device.Code)
		view.Set("successor", successor)
		view.Set("reports_through", reports)
		view.Set("arrives_active", row.WasActive && canActivate)
		// Moved back, its successor reconnects to the readings recorded there (ADR-040).
		view.Set("returns", returns)
		view.Set("blockers", blockers)
		row.View = view
		rows = append(rows, row)
	}

	// Panels and bindings name the source's parameters; the copies map each one (research R5).
	parameters := map[string]string{}
	for _, artifact := range artifacts {
		definition, _ := php.Decode([]byte(artifact.Definition))
		for _, uuid := range column(lookup(definition, "parameters"), "uuid") {
			if text, ok := uuid.(string); ok {
				parameters[text] = text
			} else {
				parameters[rules.String(uuid)] = rules.String(uuid)
			}
		}
	}
	arriving := map[string]bool{}
	for _, row := range rows {
		arriving[rules.String(row.View.Values["uuid"])] = row.View.Values["arrives_active"] == true
	}
	carried, err := review(ctx, in, mover, target, moving, arriving, parameters, request.Items, request.TurnOn)
	if err != nil {
		return nil, nil, err
	}
	items := php.List{}
	for _, item := range carried.Rows {
		items = append(items, item.View)
	}

	type copied struct {
		profile  string
		revision int64
		view     *php.Object
	}
	var copies []copied
	for _, artifact := range artifacts {
		definition, _ := php.Decode([]byte(artifact.Definition))
		var definitionCode *string
		if code := lookup(lookup(definition, "profile"), "code"); code != nil {
			text := rules.String(code)
			definitionCode = &text
		}
		code, err := profiles.CopyCode(ctx, profiles.CopySource{ArtifactID: artifact.ID, ProfileID: artifact.ProfileID, DefinitionCode: definitionCode, ProfileCode: artifact.ProfileCode}, target.ID)
		if err != nil {
			return nil, nil, err
		}
		reused, err := profiles.Copied(ctx, artifact.ID, target.ID)
		if err != nil {
			return nil, nil, err
		}
		view := php.NewObject()
		view.Set("profile", artifact.ProfileName)
		view.Set("revision", php.Int(artifact.Revision))
		view.Set("code", code)
		view.Set("reused", reused)
		copies = append(copies, copied{artifact.ProfileName, artifact.Revision, view})
	}
	sort.SliceStable(copies, func(i, j int) bool {
		if copies[i].profile != copies[j].profile {
			return copies[i].profile < copies[j].profile
		}

		return copies[i].revision < copies[j].revision
	})
	copyViews := php.List{}
	for _, one := range copies {
		copyViews = append(copyViews, one.view)
	}

	ended, err := ends(ctx, in.OrganizationID, ids)
	if err != nil {
		return nil, nil, err
	}
	views := php.List{}
	confirmable := true
	piped := false
	returning := 0
	for _, row := range rows {
		views = append(views, row.View)
		if blockers, _ := row.View.Values["blockers"].(php.List); len(blockers) > 0 {
			confirmable = false
		}
		piped = piped || row.Pipe != nil
		if row.View.Values["returns"] == true {
			returning++
		}
	}
	history := php.NewObject()
	history.Set("offered", true)
	history.Set("include", request.History)
	automations := php.NewObject()
	automations.Set("enabled", carried.Automations.Enabled)
	automations.Set("offered", carried.Automations.Offered)
	automations.Set("turn_on", carried.Automations.TurnOn)
	archives := php.List{}
	for _, item := range carried.Rows {
		if item.View.Values["action"] == "archive" {
			archived := php.NewObject()
			archived.Set("kind", item.View.Values["kind"])
			archived.Set("uuid", item.View.Values["uuid"])
			archived.Set("name", item.View.Values["name"])
			archives = append(archives, archived)
		}
	}

	sentences := summary(in.OrganizationName, target.Name, rows, ended, len(copies), carried)
	if request.History {
		sentences = append(sentences, target.Name+" can read the readings from before the move. They stay stored in "+in.OrganizationName+", for as long as "+in.OrganizationName+" keeps readings.")
		// What the devices' histories already hold from their earlier moves comes along too (ADR-041).
		earlier := 0
		for _, device := range found {
			reaches, err := devices.ReachesEarlier(ctx, devices.ReadingDevice{ID: device.ID, OrganizationID: in.OrganizationID, UUID: device.UUID})
			if err != nil {
				return nil, nil, err
			}
			if reaches {
				earlier++
			}
		}
		switch {
		case earlier == 1:
			sentences = append(sentences, "1 device also brings the readings from before its earlier moves, which stay stored where they were recorded.")
		case earlier > 1:
			sentences = append(sentences, strconv.Itoa(earlier)+" devices also bring the readings from before their earlier moves, which stay stored where they were recorded.")
		}
	}
	switch {
	case returning == 1:
		sentences = append(sentences, "1 device returns to "+target.Name+" and reconnects to the readings it recorded there before.")
	case returning > 1:
		sentences = append(sentences, strconv.Itoa(returning)+" devices return to "+target.Name+" and reconnect to the readings they recorded there before.")
	}

	reviewed := php.NewObject()
	reviewed.Set("can_confirm", confirmable)
	reviewed.Set("devices", views)
	reviewed.Set("items", items)
	reviewed.Set("ends", ended)
	reviewed.Set("profile_copies", copyViews)
	reviewed.Set("pipe_owner_sees_raw_messages", piped)
	reviewed.Set("history", history)
	// Automations in the target, for the automations that move there (FR-039).
	reviewed.Set("automations", automations)
	reviewed.Set("summary", texts2List(sentences))
	reviewed.Set("archives", archives)

	// The hash also covers what the review does not show but the cutover copies.
	state := php.NewObject()
	for _, device := range sortedByUUID(found) {
		state.Set(device.UUID, php.List{php.Int(device.DeploymentGeneration), textOrNull(device.LastAppliedConfigurationUUID), php.Int(device.DraftRevision)})
	}
	hashed := php.NewObject()
	hashed.Set("review", reviewed)
	hashed.Set("state", state)
	hashed.Set("items", carried.State)
	hashed.Set("target", target.UUID)
	sum := sha256.Sum256([]byte(php.EncodeCanonical(hashed)))
	answer := php.NewObject()
	answer.Set("preview_hash", hex.EncodeToString(sum[:]))
	for _, key := range reviewed.Keys {
		answer.Set(key, reviewed.Values[key])
	}

	return &Built{Review: answer, Rows: rows, Items: carried.Rows}, nil, nil
}

// locking is the lock a confirmation's build takes on the devices it reads.
func locking(lock bool) string {
	if lock {
		return ` for update of d`
	}

	return ""
}

// sortedByUUID is the devices in `sortKeys()` order of their UUIDs.
func sortedByUUID(found []deviceRow) []deviceRow {
	sorted := slices.Clone(found)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].UUID < sorted[j].UUID })

	return sorted
}

// baseDraft is MovePreview::baseDraft: the configuration the successor starts from, the
// predecessor's last applied one as a draft, else its draft; nil without a profile
// version.
func baseDraft(device deviceRow) (*php.Object, error) {
	if device.Definition != nil {
		definition, _ := php.Decode([]byte(*device.Definition))
		if rules.Truthy(definition) {
			stored, ok := php.ObjectOf(definition)
			if !ok {
				return nil, errDevicesChanged
			}
			artifact, found := stored.Get("profile_artifact_uuid")
			if !found {
				// PHP reads a missing key: a warning Laravel turns into a failure.
				return nil, errors.New("a last applied configuration names no profile version")
			}
			base := php.NewObject()
			base.Set("artifact_uuid", artifact)
			base.Set("candidate_uuid", lookup(lookup(definition, "source"), "candidate_uuid"))
			base.Set("birth_revision", lookup(definition, "birth_revision"))
			mappings := php.List{}
			if listed, ok := php.ObjectOf(lookup(definition, "mappings")); ok {
				for _, key := range listed.Keys {
					mapping := listed.Values[key]
					mode := lookup(mapping, "conversion_mode")
					if mode == nil {
						mode = "profile"
					}
					converted := php.NewObject()
					converted.Set("parameter_uuid", lookup(mapping, "parameter_uuid"))
					converted.Set("metric", lookup(mapping, "metric"))
					converted.Set("conversion_mode", mode)
					if mode == "custom" {
						converted.Set("ingress_conversion", lookup(mapping, "ingress_conversion"))
					} else {
						converted.Set("ingress_conversion", nil)
					}
					converted.Set("command_metric", lookup(mapping, "command_metric"))
					mappings = append(mappings, converted)
				}
			}
			base.Set("mappings", mappings)

			return base, nil
		}
	}
	var draft php.Value
	if device.Draft != nil {
		draft, _ = php.Decode([]byte(*device.Draft))
	}
	if !rules.Truthy(lookup(draft, "artifact_uuid")) {
		return nil, nil
	}
	base := php.NewObject()
	base.Set("artifact_uuid", lookup(draft, "artifact_uuid"))
	base.Set("candidate_uuid", lookup(draft, "candidate_uuid"))
	base.Set("birth_revision", lookup(draft, "birth_revision"))
	mappings := lookup(draft, "mappings")
	if mappings == nil {
		mappings = php.List{}
	}
	base.Set("mappings", mappings)

	return base, nil
}

// resolved is an override with its place resolved in the target.
type resolved struct {
	Override
	entityID int64
	// siteOf is the site the successor lands in, or nil.
	siteOf *string
}

// resolveOverrides is MovePreview::overrides: the overrides by device UUID, with each
// site or place resolved in the target; 422 for one the move can't apply.
func resolveOverrides(ctx context.Context, overrides []Override, uuids []string, target *organizationRow) (map[string]resolved, *web.Response, error) {
	result := map[string]resolved{}
	if len(overrides) == 0 {
		return result, nil, nil
	}
	var siteUUIDs, entityUUIDs []string
	for _, override := range overrides {
		if override.SiteUUID != nil {
			siteUUIDs = append(siteUUIDs, *override.SiteUUID)
		}
		if override.EntityUUID != nil {
			entityUUIDs = append(entityUUIDs, *override.EntityUUID)
		}
	}
	type place struct {
		ID             int64
		UUID           string
		AcceptsDevices bool
	}
	sites := map[string]place{}
	if len(siteUUIDs) > 0 {
		found, err := db.Select[place](ctx, `select entity.id, entity.uuid::text as uuid, true as accepts_devices from public.entities entity
			where entity.organization_id = ? and entity.uuid in (?) and entity.archived_at is null
			  and entity.entity_type_id in (select id from public.entity_types where key = 'site')`, target.ID, db.In(siteUUIDs))
		if err != nil {
			return nil, nil, err
		}
		for _, site := range found {
			sites[site.UUID] = site
		}
	}
	entities := map[string]place{}
	if len(entityUUIDs) > 0 {
		found, err := db.Select[place](ctx, `select entity.id, entity.uuid::text as uuid, type.accepts_devices from public.entities entity
			join public.entity_types type on type.id = entity.entity_type_id
			where entity.organization_id = ? and entity.archived_at is null and entity.uuid in (?)`, target.ID, db.In(entityUUIDs))
		if err != nil {
			return nil, nil, err
		}
		for _, entity := range found {
			entities[entity.UUID] = entity
		}
	}
	invalid := &api.Invalid{}
	for i, override := range overrides {
		at := "devices." + strconv.Itoa(i) + "."
		if !slices.Contains(uuids, override.UUID) {
			invalid.Add(at+"uuid", "This device is not part of the move.")

			continue
		}
		if override.SiteUUID != nil && override.EntityUUID != nil {
			invalid.Add(at+"entity_uuid", "Choose a site or a place, not both.")

			continue
		}
		kept := resolved{Override: override}
		if override.SiteUUID != nil {
			site, found := sites[*override.SiteUUID]
			if !found {
				invalid.Add(at+"site_uuid", "Choose a site of "+target.Name+".")
			} else {
				uuid := site.UUID
				kept.entityID, kept.siteOf = site.ID, &uuid
			}
		}
		if override.EntityUUID != nil {
			entity, found := entities[*override.EntityUUID]
			if !found || !entity.AcceptsDevices {
				invalid.Add(at+"entity_uuid", "Choose a place in "+target.Name+" that accepts devices.")
			}
			if found {
				kept.entityID = entity.ID
				// DeviceAnchors::siteOf: the nearest Site entity at or above it.
				sites, err := db.Select[string](ctx, `select site.uuid::text from public.entity_closure closure
					join public.entities site on site.id = closure.ancestor_id
					join public.entity_types type on type.id = site.entity_type_id
					where closure.descendant_id = ? and type.key = 'site' order by closure.depth limit 1`, entity.ID)
				if err != nil {
					return nil, nil, err
				}
				if len(sites) > 0 {
					kept.siteOf = &sites[0]
				}
			}
		}
		result[override.UUID] = kept
	}
	if invalid.Any() {
		return nil, invalid.Response(), nil
	}

	return result, nil, nil
}

// freeCode is MovePreview::freeCode: the device's code when the target has no device
// with it, else the first free `<code>-2`, `-3`… The target keeps archived devices'
// codes, so a device moved back gets a new one.
func freeCode(ctx context.Context, code string, target int64, taken, codes map[string]bool) (string, error) {
	candidate := code
	for suffix := 2; ; suffix++ {
		busy := taken[candidate] || codes[strings.ToLower(candidate)]
		if !busy && candidate != code {
			used, err := db.Select[int](ctx, `select 1 from public.devices where organization_id = ? and code = ? limit 1`, target, candidate)
			if err != nil {
				return "", err
			}
			busy = len(used) > 0
		}
		if !busy {
			return candidate, nil
		}
		candidate = limited(code, 120) + "-" + strconv.Itoa(suffix)
	}
}

// limited is `Str::limit($text, $width, ”)`: the text cut to its first characters,
// trailing spaces dropped, when it is longer.
func limited(text string, width int) string {
	if utf8.RuneCountInString(text) <= width {
		return text
	}

	return strings.TrimRight(string([]rune(text)[:width]), " ")
}

// ends is MovePreview::ends: what ends for the predecessors: open alerts, geofence
// assignments, and the integration applications that keep reading their history but
// never the successors.
func ends(ctx context.Context, organization int64, ids []int64) (*php.Object, error) {
	// Alert::endingWithMoved: theirs, or listing them, except a gateway alert that still
	// lists a device staying behind the gateway.
	alerts, err := db.SelectOne[int64](ctx, `select count(*) from public.automation_alerts alert
		where alert.organization_id = ? and alert.cleared_at is null
		  and (alert.subject_device_id in (?) or (
		      exists (select 1 from public.automation_alert_devices listed where listed.automation_alert_id = alert.id and listed.device_id in (?))
		      and (alert.kind <> 'gateway_offline' or not exists (select 1 from public.automation_alert_devices listed
		           where listed.automation_alert_id = alert.id and listed.device_id not in (?)))))`,
		organization, db.In(ids), db.In(ids), db.In(ids))
	if err != nil {
		return nil, err
	}
	geofences, err := db.SelectOne[int64](ctx, `select count(*) from public.geofence_assignments
		where device_location_binding_id in (select id from public.device_location_bindings where organization_id = ? and device_id in (?))`,
		organization, db.In(ids))
	if err != nil {
		return nil, err
	}
	applications, err := db.Select[struct {
		Name        string
		DeviceUUIDs *string
		EntityUUIDs *string
	}](ctx, `select name, device_uuids::text as device_uuids, entity_uuids::text as entity_uuids from public.integration_applications
		where organization_id = ? and revoked_at is null order by name`, organization)
	if err != nil {
		return nil, err
	}
	grants := php.List{}
	for _, application := range applications {
		granted, args := integrations.GrantedDevices(organization, texts(application.DeviceUUIDs), texts(application.EntityUUIDs))
		count, err := db.SelectOne[int64](ctx, `select count(*) from public.devices d where `+granted+` and d.id in (?)`, append(args, db.In(ids))...)
		if err != nil {
			return nil, err
		}
		if count > 0 {
			grant := php.NewObject()
			grant.Set("name", application.Name)
			grant.Set("devices", php.Int(count))
			grants = append(grants, grant)
		}
	}
	ended := php.NewObject()
	ended.Set("alerts", php.Int(alerts))
	ended.Set("geofence_assignments", php.Int(geofences))
	ended.Set("application_grants", grants)

	return ended, nil
}

// texts is a stored JSON list of text, as `array_values($column ?? [])` reads it.
func texts(stored *string) []string {
	if stored == nil {
		return nil
	}
	decoded, _ := php.Decode([]byte(*stored))
	listed, ok := php.ObjectOf(decoded)
	if !ok {
		return nil
	}
	var values []string
	for _, key := range listed.Keys {
		values = append(values, rules.String(listed.Values[key]))
	}

	return values
}

// summary is MovePreview::summary: what the move does, in sentences.
func summary(source, target string, rows []Row, ended *php.Object, copies int, carried *Carried) []string {
	count := func(n int, one string, many ...string) string {
		word := one + "s"
		if len(many) > 0 {
			word = many[0]
		}
		if n == 1 {
			word = one
		}

		return strconv.Itoa(n) + " " + word
	}
	chosen := func(kind, action string) []*php.Object {
		var found []*php.Object
		for _, item := range carried.Rows {
			if item.View.Values["kind"] == kind && item.View.Values["action"] == action {
				found = append(found, item.View)
			}
		}

		return found
	}
	moving := []string{count(len(rows), "device")}
	if n := len(chosen("dashboard", "move")); n > 0 {
		moving = append(moving, count(n, "dashboard"))
	}
	if n := len(chosen("automation", "move")); n > 0 {
		moving = append(moving, count(n, "automation"))
	}
	verb := "moves"
	if len(rows) > 1 || len(moving) > 1 {
		verb = "move"
	}
	sentences := []string{joinAnd(moving) + " " + verb + " to " + target + "."}

	// Devices reporting through the same pipe, in the order their pipes first come.
	var keys []string
	grouped := map[string][]*devices.MovePipe{}
	for _, row := range rows {
		if row.Pipe == nil {
			continue
		}
		if _, seen := grouped[row.Pipe.Key]; !seen {
			keys = append(keys, row.Pipe.Key)
		}
		grouped[row.Pipe.Key] = append(grouped[row.Pipe.Key], row.Pipe)
	}
	for _, key := range keys {
		pipes := grouped[key]
		keeps := "keep"
		if len(pipes) == 1 {
			keeps = "keeps"
		}
		sentences = append(sentences, count(len(pipes), "device")+" "+keeps+" reporting through the "+pipes[0].Kind+" "+pipes[0].Name+", which stays with "+pipes[0].OwnerOrganizationName+".")
	}
	inactive := 0
	for _, row := range rows {
		if row.WasActive && row.View.Values["arrives_active"] != true {
			inactive++
		}
	}
	if inactive > 0 {
		sentences = append(sentences, count(inactive, "active device")+" "+pick(inactive, "arrives", "arrive")+" inactive, because you can’t activate devices in "+target+".")
	}
	if copied := len(chosen("dashboard", "copy")); copied > 0 {
		sentences = append(sentences, count(copied, "dashboard")+" "+pick(copied, "is", "are")+" copied to "+target+" with only the moving devices’ panels.")
	}
	off := 0
	for _, item := range chosen("automation", "move") {
		if item.Values["running"] == true && item.Values["arrives_running"] != true {
			off++
		}
	}
	if off > 0 {
		sentences = append(sentences, count(off, "running automation")+" "+pick(off, "arrives", "arrive")+" off in "+target+".")
	}
	if moved := len(chosen("automation", "move")); carried.Automations.TurnOn {
		sentences = append(sentences, "Automations are turned on in "+target+".")
	} else if !carried.Automations.Enabled && moved > 0 {
		which := "the " + strconv.Itoa(moved) + " automations that move"
		if moved == 1 {
			which = "the automation that moves"
		}
		sentences = append(sentences, "Automations are turned off in "+target+". Until someone turns them on there, "+which+" can’t be changed or turned on.")
	}
	archivedDashboards, archivedAutomations := len(chosen("dashboard", "archive")), len(chosen("automation", "archive"))
	var archived []string
	if archivedDashboards > 0 {
		archived = append(archived, count(archivedDashboards, "dashboard"))
	}
	if archivedAutomations > 0 {
		archived = append(archived, count(archivedAutomations, "automation"))
	}
	if len(archived) > 0 {
		sentences = append(sentences, strings.Join(archived, " and ")+" "+pick(archivedDashboards+archivedAutomations, "is", "are")+" archived in "+source+".")
	}
	if kept := len(chosen("dashboard", "keep")); kept > 0 {
		sentences = append(sentences, count(kept, "dashboard")+" "+pick(kept, "stays", "stay")+" in "+source+", showing the moved devices up to the move.")
	}
	if kept := len(chosen("automation", "keep")); kept > 0 {
		sentences = append(sentences, count(kept, "automation")+" "+pick(kept, "stays", "stay")+" in "+source+" and can’t run until the moved devices are removed from "+pick(kept, "it", "them")+".")
	}
	if copies > 0 {
		sentences = append(sentences, count(copies, "device profile version")+" "+pick(copies, "is", "are")+" copied to "+target+".")
	}
	if alerts, _ := ended.Values["alerts"].(php.Int); alerts > 0 {
		sentences = append(sentences, count(int(alerts), "open alert")+" "+pick(int(alerts), "ends", "end")+".")
	}
	if assignments, _ := ended.Values["geofence_assignments"].(php.Int); assignments > 0 {
		sentences = append(sentences, count(int(assignments), "geofence assignment")+" "+pick(int(assignments), "ends", "end")+".")
	}

	return sentences
}

// pick is the word for one, else for many.
func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

// joinAnd is a list in words: `a, b and c`.
func joinAnd(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}

	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// lookup is `$array[$key] ?? null` of a decoded value.
func lookup(value php.Value, key string) php.Value {
	object, ok := value.(*php.Object)
	if !ok {
		if list, isList := value.(php.List); isList {
			object, _ = php.ObjectOf(list)
		}
	}
	if object == nil {
		return nil
	}

	return object.Values[key]
}

// column is `array_column($rows, $key)`: the key's value of each row that has it.
func column(rows php.Value, key string) []php.Value {
	listed, ok := php.ObjectOf(rows)
	if !ok {
		return nil
	}
	var values []php.Value
	for _, at := range listed.Keys {
		if row, isRow := php.ObjectOf(listed.Values[at]); isRow {
			if value, found := row.Get(key); found {
				values = append(values, value)
			}
		}
	}

	return values
}
