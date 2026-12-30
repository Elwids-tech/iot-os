package assistant

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/administration"
	"app/domain/dashboards"
	"app/domain/help"
	"app/domain/reports"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
)

// The assistant's conversations (AssistantController, AssistantAccess, AssistantRecovery
// and AssistantBudget::finish): the panel's settings, the list, starting one, opening
// one, following its events, stopping a reply and deleting a conversation, for the
// profile, Help, automation and device onboarding assistants (spec 041, Part 12j).

func init() {
	access.Bind(access.Binding{Parameter: "conversation", After: "conversations", Table: "assistant_conversations",
		Class: `App\Domain\Assistant\Models\AssistantConversation`, Key: "id"})
	access.Bind(access.Binding{Parameter: "run", After: "runs", Table: "assistant_runs",
		Class: `App\Domain\Assistant\Models\AssistantRun`, Key: "id"})
}

const (
	profileClass  = `App\Domain\DeviceProfiles\Models\DeviceProfile`
	scopeRule     = "sometimes|in:profile,automation,help,adapter,onboarding"
	kindRule      = "in:general,profile,onboarding,automation,dashboard,report"
	automationOff = "Automations are turned off in this organization."
	// workerStopped is what AssistantRecovery writes on a reply a stopped worker left.
	workerStopped = "The response did not finish. Saved sections are kept; you can send another message."
)

// supportedExtensions are the files the assistant reads.
var supportedExtensions = php.List{"pdf", "png", "jpg", "jpeg", "webp", "txt", "md", "json", "csv"}

// profileKnowledge is ProfileKnowledge::describe: what the profile assistant may change
// and how, from the PHP application's device profile requests.
//
//go:embed profile_knowledge.json
var profileKnowledge []byte

// scopeOf is AssistantScope::fromRequest: `adapter` is `onboarding`, anything unknown
// is `profile`.
func scopeOf(value php.Value) string {
	text, _ := value.(string)
	switch text {
	case "adapter":
		return "onboarding"
	case "profile", "automation", "onboarding", "help":
		return text
	}

	return "profile"
}

// data is conversationData.
func (c *conversation) data() *php.Object {
	return object("adapter_uuid", c.AdapterUUID, "id", c.ID, "title", c.Title, "scope", c.Scope, "workflow_uuid", c.WorkflowUUID,
		"profile_uuid", c.ProfileUUID, "profile_name", c.ProfileName, "updated_at", api.TimeOrNull(c.UpdatedAt))
}

// listed is the conversations' data, in order.
func listed(found []conversation) php.List {
	list := php.List{}
	for i := range found {
		list = append(list, found[i].data())
	}

	return list
}

// respond answers `['data' => ...]`, with PHP's arrays as they are.
func respondData(value php.Value, status int) *web.Response {
	return web.JSON(map[string]phpJSON{"data": {value}}).WithStatus(status)
}

func profileCapabilities(in *access.Context) *php.Object {
	return object("view_any", in.Can("DeviceProfile.view-any"), "view", in.Can("DeviceProfile.view"), "create", in.Can("DeviceProfile.create"),
		"update", in.Can("DeviceProfile.update"), "delete_draft", in.Can("DeviceProfile.delete-draft"), "validate", in.Can("DeviceProfile.validate"),
		"publish", in.Can("DeviceProfile.publish"))
}

// mayUseProfiles is AssistantAccess::organization: the Organization middleware let in
// only members and super administrators; then viewing or creating profiles.
func mayUseProfiles(in *access.Context) *web.Response {
	if !in.Can("DeviceProfile.view") && !in.Can("DeviceProfile.create") {
		return api.Message(http.StatusForbidden, "")
	}

	return nil
}

// mayAutomate is AssistantAccess::automation.
func mayAutomate(ctx context.Context, in *access.Context) (*web.Response, error) {
	if !in.Can("Workflow.manage") {
		return api.Message(http.StatusForbidden, ""), nil
	}
	on, err := db.Select[int](ctx, `select 1 from public.automation_settings where organization_id = ? and enabled = true limit 1`, in.OrganizationID)
	if err != nil {
		return nil, err
	}
	if len(on) == 0 {
		return api.Message(http.StatusForbidden, automationOff), nil
	}

	return nil, nil
}

// mayOnboard is DeviceAuthorization::authorize with Device.manage: a record of another
// organization is not found, then the permission is asked for.
func mayOnboard(in *access.Context, recordOrganization *int64) *web.Response {
	if recordOrganization != nil && *recordOrganization != in.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	if !in.Can("Device.manage") {
		return api.Message(http.StatusForbidden, "")
	}

	return nil
}

// allowed is AssistantAccess::conversation: whether the person may use what the
// conversation's subject is about.
func allowed(r context.Context, in *access.Context, c *conversation) (*web.Response, error) {
	if refused := c.owned(in); refused != nil {
		return refused, nil
	}
	switch c.Scope {
	case "onboarding":
		if !settings.From(r).Adapters {
			return api.Message(http.StatusNotFound, ""), nil
		}
		if refused := mayOnboard(in, c.AdapterOrganization); refused != nil {
			return refused, nil
		}
		if c.DeviceAdapterID != nil && c.AdapterUUID == nil {
			return api.Message(http.StatusGone, "The adapter for this conversation was removed."), nil
		}
		if c.DeviceProfileID != nil && (c.ProfileOrganization == nil || *c.ProfileOrganization != in.OrganizationID) {
			return api.Message(http.StatusNotFound, ""), nil
		}

		return nil, nil
	case "help":
		if c.DeviceProfileID != nil || c.AutomationWorkflowID != nil {
			return api.Message(http.StatusUnprocessableEntity, ""), nil
		}

		return nil, nil
	case "automation":
		if refused, err := mayAutomate(r, in); refused != nil || err != nil {
			return refused, err
		}
		if c.AutomationWorkflowID != nil && (c.WorkflowOrganization == nil || *c.WorkflowOrganization != in.OrganizationID) {
			return api.Message(http.StatusNotFound, ""), nil
		}

		return nil, nil
	case "dashboard":
		if c.DashboardUUID == nil {
			return nil, nil
		}
		board, err := dashboards.Find(r, in, *c.DashboardUUID)
		if err != nil {
			return nil, err
		}
		if board == nil || !board.CanView {
			return api.Message(http.StatusForbidden, ""), nil
		}

		return nil, nil
	case "report":
		if c.ReportUUID == nil {
			return nil, nil
		}
		report, err := reports.Openable(r, in, *c.ReportUUID)
		if err != nil {
			return nil, err
		}
		if report == nil {
			return api.Message(http.StatusForbidden, ""), nil
		}

		return nil, nil
	case "profile":
	default:
		return api.Message(http.StatusUnprocessableEntity, "Unknown assistant scope."), nil
	}
	if refused := mayUseProfiles(in); refused != nil {
		return refused, nil
	}
	if c.DeviceProfileID != nil {
		if c.ProfileOrganization == nil || *c.ProfileOrganization != in.OrganizationID {
			return api.Message(http.StatusNotFound, ""), nil
		}
		if !in.Can("DeviceProfile.view") {
			return api.Message(http.StatusForbidden, ""), nil
		}
	}

	return nil, nil
}

// pathConversation is the path's conversation, once the person may use the subject it last
// worked on.
func pathConversation(r *web.Request) (*access.Context, *conversation, *web.Response) {
	in, c, refused := ownConversation(r)
	if refused != nil {
		return nil, nil, refused
	}
	refused, err := allowed(r, in, c)
	if err != nil {
		return nil, nil, failed(r, err)
	}
	if refused != nil {
		return nil, nil, refused
	}

	return in, c, nil
}

// ownConversation is the path's conversation, once it is the person's. Reading, renaming
// and deleting one asks for no more: what was said stays theirs when a permission goes.
func ownConversation(r *web.Request) (*access.Context, *conversation, *web.Response) {
	in := access.In(r.Context())
	c, err := conversationByID(r, r.PathValue("conversation"))
	if err != nil {
		return nil, nil, failed(r, err)
	}
	if c == nil {
		return nil, nil, api.Message(http.StatusNotFound, "No query results for model ["+conversationClass+"] "+r.PathValue("conversation"))
	}
	if refused := c.owned(in); refused != nil {
		return nil, nil, refused
	}

	return in, c, nil
}

const conversationClass = `App\Domain\Assistant\Models\AssistantConversation`

func failed(r *web.Request, err error) *web.Response {
	if res := input.AnswerOf(err); res != nil {
		return res
	}
	r.Report(err)

	return api.ServerError()
}

// queryFields are the query's values as the validator reads them.
func queryFields(r *web.Request, names ...string) *php.Object {
	query, fields := api.Query(r), php.NewObject()
	for _, name := range names {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// provided is the provider replies come from, so the portal can say where content goes.
func provided(r *web.Request) (*php.Object, bool, error) {
	resolved, err := Resolve(r)
	if err != nil {
		return nil, false, err
	}

	return object("id", resolved.Provider(), "label", label(resolved.Provider())), resolved.Configured(), nil
}

// maxFileBytes is `assistant.max_file_kib` in bytes.
const maxFileBytes = php.Int(10240 * 1024)

// Panel is `assistant.settings`: whether the assistant answers, and what it may do.
func Panel(r *web.Request) *web.Response {
	if api.Query(r)["scope"] == "all" {
		return panelOfAll(r)
	}

	return panelOrList(r, true)
}

// panelOfAll says whether the assistant answers here, and which kinds of work it may do for
// this person (spec 045).
func panelOfAll(r *web.Request) *web.Response {
	provider, configured, err := provided(r)
	if err != nil {
		return failed(r, err)
	}
	in := access.In(r.Context())
	kinds := object("general", platformsettings.Effective(r).AssistantHelp)
	for _, kind := range []string{"onboarding", "profile", "automation"} {
		_, _, refused, err := opening(r, in, kind, nil)
		if err != nil {
			return failed(r, err)
		}
		kinds.Set(kind, refused == nil)
	}

	readings, err := readingsShown(r, in)
	if err != nil {
		return failed(r, err)
	}

	return respondData(object("enabled", configured, "provider", provider, "kinds", kinds, "readings", readings,
		"supported_extensions", supportedExtensions, "max_file_bytes", maxFileBytes), http.StatusOK)
}

// Index is `assistant.index`: the person's conversations, latest first. `scope=all` is
// every one of them, whatever it covers, with search and pages (spec 045); another scope,
// or none, is the ones today's portal lists for one of its assistants.
func Index(r *web.Request) *web.Response {
	if api.Query(r)["scope"] == "all" {
		return listAll(r)
	}

	return panelOrList(r, false)
}

// conversationsPerPage is a page of listAll's.
const conversationsPerPage = 50

// after is where a page of conversations starts: past the last one of the page before.
type after struct {
	At string `json:"at"`
	ID string `json:"id"`
}

// untitled is what a conversation is called until something is asked in it.
const untitled = "New conversation"

// listAll is one list of the person's conversations: `query` searches their titles and
// messages, `subject_kind` and `subject_uuid` find the ones about a thing.
func listAll(r *web.Request) *web.Response {
	fields := queryFields(r, "query", "subject_kind", "subject_uuid", "cursor")
	invalid := rules.Validate(fields, [][2]string{{"query", "nullable|string|max:200"}, {"subject_kind", "required_with:subject_uuid|" + kindRule},
		{"subject_uuid", "sometimes|uuid"}, {"cursor", "nullable|string|max:512"}})
	if invalid.Any() {
		return invalid.Response()
	}
	in := access.In(r.Context())
	if err := adoptAll(r, in.OrganizationID, in.User.ID); err != nil {
		return failed(r, err)
	}
	const at = `coalesce(c.updated_at, c.created_at, 'epoch')`
	where, args := `where c.organization_id = ? and c.user_id = ? and s.id = `+latestSubject, []any{in.OrganizationID, in.User.ID}
	if words, _ := fields.Values["query"].(string); strings.TrimSpace(words) != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(words)) + "%"
		where += ` and (c.title ilike ? or exists (select 1 from public.assistant_runs m where m.conversation_id = c.id and (m.prompt ilike ? or m.answer ilike ?)))`
		args = append(args, like, like, like)
	}
	if kind, _ := fields.Values["subject_kind"].(string); kind != "" {
		about := ``
		args = append(args, kind)
		if named, _ := fields.Values["subject_uuid"].(string); named != "" {
			about = ` and ?::uuid in ((select uuid from public.device_profiles where id = a.device_profile_id), (select uuid from public.device_adapters where id = a.device_adapter_id),
				(select uuid from public.automation_workflows where id = a.automation_workflow_id), (select uuid from public.dashboards where id = a.dashboard_id))`
			args = append(args, named)
		}
		where += ` and exists (select 1 from public.assistant_subjects a where a.conversation_id = c.id and a.kind = ?` + about + `)`
	}
	if sent, _ := fields.Values["cursor"].(string); sent != "" {
		var from after
		text, err := base64.RawURLEncoding.DecodeString(sent)
		if err == nil {
			err = json.Unmarshal(text, &from)
		}
		if _, bad := time.Parse(time.DateTime, from.At); err != nil || bad != nil || !api.IsUUID(from.ID) {
			refusal := &api.Invalid{}
			refusal.Add("cursor", "The cursor is not one this list gave.")

			return refusal.Response()
		}
		where += ` and (` + at + `, c.id) < (?::timestamp, ?::uuid)`
		args = append(args, from.At, from.ID)
	}
	found, err := conversations(r, where+` order by `+at+` desc, c.id desc limit ?`, append(args, conversationsPerPage+1)...)
	if err != nil {
		return failed(r, err)
	}
	var next php.Value
	if len(found) > conversationsPerPage {
		found = found[:conversationsPerPage]
		last := found[len(found)-1]
		place, err := db.SelectOne[string](r, `select to_char(`+at+`, 'YYYY-MM-DD HH24:MI:SS') from public.assistant_conversations c where c.id = ?::uuid`, last.ID)
		if err != nil {
			return failed(r, err)
		}
		encoded, err := json.Marshal(after{At: place, ID: last.ID})
		if err != nil {
			return failed(r, err)
		}
		next = base64.RawURLEncoding.EncodeToString(encoded)
	}
	list := php.List{}
	for i := range found {
		data := found[i].data()
		if !in.Can("DeviceProfile.view") {
			data.Set("profile_name", nil)
		}
		list = append(list, data)
	}

	return web.JSON(map[string]phpJSON{"data": {list}, "meta": {object("per_page", php.Int(conversationsPerPage), "next_cursor", next)}})
}

// listOne is the person's conversations with a subject of one scope, through that
// subject: a hundred at most.
func listOne(r *web.Request, in *access.Context, scope, more string, args ...any) *web.Response {
	if err := adoptAll(r, in.OrganizationID, in.User.ID); err != nil {
		return failed(r, err)
	}
	found, err := conversations(r, `where c.organization_id = ? and c.user_id = ? and s.id = (select l.id from public.assistant_subjects l where l.conversation_id = c.id
		and l.kind = ? order by l.last_used_at desc, l.created_at desc, l.id desc limit 1)`+more+` order by c.updated_at desc limit 100`,
		append([]any{in.OrganizationID, in.User.ID, kindOf(scope)}, args...)...)
	if err != nil {
		return failed(r, err)
	}

	return respondData(listed(found), http.StatusOK)
}

func panelOrList(r *web.Request, panel bool) *web.Response {
	fields := queryFields(r, "scope", "adapter_uuid")
	if invalid := rules.Validate(fields, [][2]string{{"scope", scopeRule}}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(r.Context())
	scope := scopeOf(fields.Values["scope"])
	provider, configured, err := provided(r)
	if err != nil {
		return failed(r, err)
	}
	switch {
	case scope == "help":
		if panel {
			return respondData(object("enabled", configured && platformsettings.Effective(r).AssistantHelp, "provider", provider), http.StatusOK)
		}

		return listOne(r, in, "help", ``)
	case scope == "onboarding":
		if !settings.From(r).Adapters {
			return api.Message(http.StatusNotFound, "")
		}
		if refused := mayOnboard(in, nil); refused != nil {
			return refused
		}
		if invalid := rules.Validate(fields, [][2]string{{"adapter_uuid", "sometimes|string|max:64"}}); invalid.Any() {
			return invalid.Response()
		}
		if panel {
			return respondData(object("enabled", configured, "provider", provider, "supported_extensions", supportedExtensions, "max_file_bytes", maxFileBytes), http.StatusOK)
		}
		if adapter, filtered := fields.Values["adapter_uuid"].(string); filtered && adapter != "" {
			return listOne(r, in, "onboarding", ` and d.uuid::text = ?`, adapter)
		}

		return listOne(r, in, "onboarding", ``)
	case api.Query(r)["scope"] == "automation":
		refused, err := mayAutomate(r, in)
		if err != nil {
			return failed(r, err)
		}
		if refused != nil {
			return refused
		}
		if panel {
			return respondData(object("enabled", configured, "provider", provider), http.StatusOK)
		}

		return listOne(r, in, "automation", ``)
	}
	if refused := mayUseProfiles(in); refused != nil {
		return refused
	}
	if panel {
		schema, _ := php.Decode(profileKnowledge)

		return respondData(object("enabled", configured, "provider", provider, "capabilities", profileCapabilities(in), "schema", schema,
			"supported_extensions", supportedExtensions, "max_file_bytes", maxFileBytes), http.StatusOK)
	}

	return listOne(r, in, "profile", ``)
}

// startsWith reads what a conversation starts with (spec 045) as the fields today's portal
// sends, so both start one under the same rules.
func startsWith(fields *php.Object) *web.Response {
	invalid := rules.Validate(fields, [][2]string{{"starts_with", "array"}, {"starts_with.kind", "required|in:general,profile,onboarding,automation"},
		{"starts_with.uuid", "nullable|uuid"}, {"title", "nullable|string|max:120"}, {"scope", "prohibited"}, {"profile_uuid", "prohibited"},
		{"workflow_uuid", "prohibited"}, {"adapter_uuid", "prohibited"}})
	kind, _ := lookup(fields.Values["starts_with"], "kind").(string)
	about := lookup(fields.Values["starts_with"], "uuid")
	if !invalid.Any() && kind == "general" && about != nil {
		invalid = rules.Validate(fields, [][2]string{{"starts_with.uuid", "prohibited"}})
	}
	if invalid.Any() {
		return invalid.Response()
	}
	named := map[string]string{"profile": "profile_uuid", "onboarding": "adapter_uuid", "automation": "workflow_uuid"}[kind]
	if kind == "general" {
		kind = "help"
		if fields.Values["title"] == nil {
			fields.Set("title", untitled)
		}
	}
	fields.Set("scope", kind)
	if named != "" && about != nil {
		fields.Set(named, about)
	}

	return nil
}

// Store is `assistant.store`: a new conversation, with the subject it starts with.
func Store(r *web.Request) *web.Response {
	fields := input.JSON(r)
	for name, value := range api.Query(r) {
		if _, sent := fields.Get(name); !sent {
			fields.Set(name, rules.From(value))
		}
	}
	if _, sent := fields.Get("starts_with"); sent {
		if refused := startsWith(fields); refused != nil {
			return refused
		}
	}
	if invalid := rules.Validate(fields, [][2]string{{"scope", scopeRule}}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(r.Context())
	scope := scopeOf(fields.Values["scope"])
	made := conversation{OrganizationID: in.OrganizationID, UserID: in.User.ID, Scope: scope}
	title := func(fallback string) string {
		if text, given := fields.Values["title"].(string); given {
			return text
		}

		return fallback
	}
	start := func(field, fallback string) *web.Response {
		var named *string
		if uuid, given := fields.Values[field].(string); given {
			named = &uuid
		}
		target, name, refused, err := opening(r, in, made.Scope, named)
		if err != nil {
			return failed(r, err)
		}
		if refused != nil {
			return refused
		}
		if target != nil {
			fallback = name
		}
		made.aim(target)
		made.Title = title(fallback)

		return nil
	}
	switch {
	case scope == "help":
		if invalid := rules.Validate(fields, [][2]string{{"title", "nullable|string|max:255"}, {"profile_uuid", "prohibited"}, {"workflow_uuid", "prohibited"}}); invalid.Any() {
			return invalid.Response()
		}
		made.Title = title("Help conversation")
	case scope == "onboarding":
		if !settings.From(r).Adapters {
			return api.Message(http.StatusNotFound, "")
		}
		if invalid := rules.Validate(fields, [][2]string{{"adapter_uuid", "nullable|uuid"}, {"title", "nullable|string|max:255"}}); invalid.Any() {
			return invalid.Response()
		}
		if refused := start("adapter_uuid", "Device onboarding"); refused != nil {
			return refused
		}
	case fields.Values["scope"] == "automation":
		refused, err := mayAutomate(r, in)
		if err != nil {
			return failed(r, err)
		}
		if refused != nil {
			return refused
		}
		if invalid := rules.Validate(fields, [][2]string{{"workflow_uuid", "nullable|uuid"}, {"title", "nullable|string|max:255"}}); invalid.Any() {
			return invalid.Response()
		}
		if refused := start("workflow_uuid", "New automation conversation"); refused != nil {
			return refused
		}
	default:
		made.Scope = "profile"
		if refused := mayUseProfiles(in); refused != nil {
			return refused
		}
		if invalid := rules.Validate(fields, [][2]string{{"profile_uuid", "nullable|uuid"}, {"title", "nullable|string|max:255"}}); invalid.Any() {
			return invalid.Response()
		}
		if refused := start("profile_uuid", "New profile conversation"); refused != nil {
			return refused
		}
	}

	id, err := uuid.NewV7()
	if err != nil {
		return failed(r, err)
	}
	now := date.Now(r.Context()).UTC().Truncate(time.Second)
	made.ID = id.String()
	err = db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `insert into public.assistant_conversations (id, organization_id, user_id, title, scope, created_at, updated_at)
			values (?::uuid, ?, ?, ?, ?, ?, ?)`, made.ID, made.OrganizationID, made.UserID, made.Title, made.Scope, now, now); err != nil {
			return err
		}
		if err := begin(ctx, &made, true); err != nil {
			return err
		}

		return made.mirror(ctx, false)
	})
	if err != nil {
		return failed(r, err)
	}
	created, err := conversationByID(r, id.String())
	if err != nil {
		return failed(r, err)
	}

	return respondData(created.data(), http.StatusCreated)
}

// run is one row of `assistant_runs`.
type run struct {
	ID               string
	ConversationID   string
	RequestID        string
	Status           string
	Prompt           *string
	SourceIDs        *string `db:"source_ids"`
	Answer           *string
	Usage            *string
	CostUSD          float64
	ReservedUSD      float64
	ErrorCode        *string
	ErrorMessage     *string
	StartedAt        *time.Time
	CreatedAt        *time.Time
	ExecutionContext *string
	HelpContext      *string
	HelpAnswer       *string
	PageContext      *string
	Evidence         *string
	Used             *string
	Unconfirmed      *string
	FeatureRequest   *string
	Tour             *string
	SubjectID        *string
	SubjectKind      *string
	// Agent is the name of the person's own agent whose call this was, nil for a reply.
	Agent *string
}

const runColumns = `id::text as id, conversation_id::text as conversation_id, request_id::text as request_id, status, prompt, source_ids::text as source_ids,
	answer, usage::text as usage, cost_usd::float8 as cost_usd, reserved_usd::float8 as reserved_usd, error_code, error_message, started_at, created_at,
	execution_context::text as execution_context, help_context::text as help_context, help_answer::text as help_answer,
	page_context::text as page_context, evidence::text as evidence, used::text as used, unconfirmed::text as unconfirmed, feature_request::text as feature_request, tour, agent, subject_id::text as subject_id, (select kind from public.assistant_subjects where id = subject_id) as subject_kind from public.assistant_runs`

// decoded is an `array` cast: the column's JSON as PHP arrays, or null.
func decoded(column *string) php.Value {
	if column == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*column))

	return value
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// runData is AssistantController::runData.
func runData(r *web.Request, c *conversation, x *run) (*php.Object, error) {
	data := object("id", x.ID, "request_id", x.RequestID, "status", x.Status, "prompt", textOrNull(x.Prompt), "answer", textOrNull(x.Answer),
		"source_ids", decoded(x.SourceIDs), "usage", decoded(x.Usage), "cost_usd", php.Float(x.CostUSD), "error_code", textOrNull(x.ErrorCode),
		"error_message", textOrNull(x.ErrorMessage), "created_at", stampOrNull(x.CreatedAt), "execution", references(decoded(x.ExecutionContext)))
	if x.Agent != nil {
		data.Set("agent", *x.Agent)

		return data, nil
	}
	if x.PageContext != nil {
		data.Set("subject_id", textOrNull(x.SubjectID))
		data.Set("subject_kind", textOrNull(x.SubjectKind))
		data.Set("page_context", decoded(x.PageContext))
		used := values(decoded(x.Used))
		if used == nil {
			used = php.List{}
		}
		data.Set("used", used)
		unconfirmed := values(decoded(x.Unconfirmed))
		if unconfirmed == nil {
			unconfirmed = php.List{}
		}
		data.Set("unconfirmed", unconfirmed)
		data.Set("feature_request", decoded(x.FeatureRequest))
		// The tour as the guides have it now, for what the person may do now.
		var tour php.Value
		if x.Tour != nil {
			readable, err := help.ReadableTour(r, *x.Tour)
			if err != nil {
				return nil, err
			}
			if readable != nil {
				tour = readable
			}
		}
		data.Set("tour", tour)
	}
	if x.SubjectKind != nil && *x.SubjectKind != "general" || x.SubjectKind == nil && c.Scope != "help" {
		return data, nil
	}
	// HelpAnswers::visible: an answer whose page or guides the person may no longer
	// read, at the revisions it cited, is withheld.
	helpContext, _ := php.ObjectOf(decoded(x.HelpContext))
	helpAnswer := decoded(x.HelpAnswer)
	key, _ := helpContext.Values["key"].(string)
	var citations []help.Citation
	if answer, isArray := php.ObjectOf(helpAnswer); isArray {
		cited, _ := answer.Values["citations"].(php.List)
		for _, entry := range cited {
			if citation, isArray := php.ObjectOf(entry); isArray {
				slug, _ := citation.Values["slug"].(string)
				citations = append(citations, help.Citation{Slug: slug, Revision: citation.Values["revision"]})
			}
		}
	}
	readable, err := help.Readable(r, key, citations)
	if err != nil {
		return nil, err
	}
	if readable {
		data.Set("help_context", decoded(x.HelpContext))
		data.Set("help_answer", helpAnswer)
		data.Set("answer", textOrNull(x.Answer))
	} else {
		data.Set("help_context", object("key", "getting-started", "title", "Unavailable section"))
		data.Set("help_answer", nil)
		data.Set("answer", "This answer is unavailable because guide access or the guide revision changed. Ask again using the current guides.")
	}

	return data, nil
}

func stampOrNull(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return api.Stamp(*at)
}

// references is ExecutionEvidence::references: which execution a reply read, without
// the evidence itself.
func references(context php.Value) php.Value {
	captured, isArray := php.ObjectOf(context)
	if !isArray {
		return nil
	}
	entry, _ := php.ObjectOf(captured.Values["evaluation"])
	if entry == nil {
		entry = php.NewObject()
	}
	steps := php.List{}
	trace, _ := entry.Values["trace"].(php.List)
	for _, step := range trace {
		s, _ := php.ObjectOf(step)
		if s == nil {
			s = php.NewObject()
		}
		steps = append(steps, object("node_id", s.Values["node_id"], "node_type", s.Values["node_type"]))
	}
	actions := php.List{}
	taken, _ := entry.Values["actions"].(php.List)
	for _, action := range taken {
		a, _ := php.ObjectOf(action)
		if a == nil {
			a = php.NewObject()
		}
		actions = append(actions, object("id", a.Values["id"], "node_id", a.Values["node_id"]))
	}

	return object("workflow_uuid", captured.Values["workflow_uuid"], "evaluation_id", entry.Values["id"], "captured_at", captured.Values["captured_at"],
		"at", entry.Values["at"], "generation", entry.Values["generation"], "draft_revision", entry.Values["draft_revision"],
		"trace_truncated", entry.Values["trace_truncated"], "steps", steps, "actions", actions)
}

func runsOf(ctx context.Context, conversation string) ([]run, error) {
	return db.Select[run](ctx, `select `+runColumns+` where conversation_id = ?::uuid order by created_at, id`, conversation)
}

// Show is `assistant.show`: a conversation with its subjects, replies, files and
// proposals. Of a subject the person may no longer use, what was said stays, and its
// state and what its proposals would change are held back.
func Show(r *web.Request) *web.Response {
	in, c, refused := ownConversation(r)
	if refused != nil {
		return refused
	}
	views, err := throughEach(r, c.ID)
	if err != nil {
		return failed(r, err)
	}
	subjects, may, onboards := php.List{}, map[string]bool{}, false
	for i := range views {
		refused, err := allowed(r, in, &views[i])
		if err != nil {
			return failed(r, err)
		}
		may[views[i].SubjectID] = refused == nil
		onboards = onboards || views[i].Scope == "onboarding"
		subjects = append(subjects, views[i].subjectData(refused == nil))
	}
	held := func(subject *string) bool {
		if subject == nil {
			subject = &c.SubjectID
		}

		return !may[*subject]
	}
	// A proposal an older release made has no subject of its own: it is the conversation's.
	subjectOr := func(subject *string) string {
		if subject == nil {
			return c.SubjectID
		}

		return *subject
	}
	runs, err := runsOf(r, c.ID)
	if err != nil {
		return failed(r, err)
	}
	shown, err := viewsOf(r, in, c.ID)
	if err != nil {
		return failed(r, err)
	}
	runList := php.List{}
	for i := range runs {
		data, err := runData(r, c, &runs[i])
		if err != nil {
			return failed(r, err)
		}
		runList = append(runList, data)
	}
	sources, err := db.Select[struct {
		ID    string
		Name  string
		Mime  string
		Size  int64
		Pages *int64
	}](r, `select id::text as id, name, mime, size, pages from public.assistant_sources where conversation_id = ?::uuid order by created_at, id`, c.ID)
	if err != nil {
		return failed(r, err)
	}
	sourceList := php.List{}
	for _, s := range sources {
		sourceList = append(sourceList, object("id", s.ID, "name", s.Name, "mime", s.Mime, "size", s.Size, "pages", s.Pages))
	}
	proposals, err := db.Select[struct {
		ID            string
		Section       string
		Summary       string
		Status        string
		DraftRevision *int64
		ContentHash   string
		Changes       *string
		Before        *string
		Evidence      *string
		Diagnostics   *string
		Result        *string
		CreatedAt     *time.Time
		SubjectID     *string
	}](r, `select id::text as id, section, summary, status, draft_revision, content_hash, changes::text as changes, before::text as before,
		evidence::text as evidence, diagnostics::text as diagnostics, result::text as result, created_at,
		subject_id::text as subject_id from public.assistant_proposals where conversation_id = ?::uuid order by created_at, id`, c.ID)
	if err != nil {
		return failed(r, err)
	}
	proposalList := php.List{}
	for _, p := range proposals {
		if held(p.SubjectID) {
			empty := "[]"
			p.Changes, p.Before, p.Evidence, p.Diagnostics, p.Result = &empty, nil, &empty, &empty, nil
		}
		changes := decoded(p.Changes)
		if document, isObject := php.ObjectOf(changes); isObject && p.Status != "pending" && (p.Section == changeSection || p.Section == panelsSection || p.Section == reportSection) {
			// Only a draft that waits is shown as the dashboard or report it would be.
			document.Delete("document")
			changes = document
		}
		proposalList = append(proposalList, object("id", p.ID, "section", p.Section, "summary", p.Summary, "status", p.Status,
			"draft_revision", p.DraftRevision, "content_hash", p.ContentHash, "changes", changes, "before", decoded(p.Before),
			"evidence", decoded(p.Evidence), "diagnostics", decoded(p.Diagnostics), "result", decoded(p.Result), "created_at", stampOrNull(p.CreatedAt),
			"subject_id", subjectOr(p.SubjectID)))
	}
	data := c.data()
	if held(nil) {
		for _, name := range []string{"adapter_uuid", "workflow_uuid", "profile_uuid", "profile_name"} {
			data.Set(name, nil)
		}
		c.OnboardingState = nil
	}
	data.Set("share_page", c.SharePage)
	data.Set("subjects", subjects)
	data.Set("runs", runList)
	data.Set("views", shown)
	data.Set("sources", sourceList)
	data.Set("proposals", proposalList)
	data.Set("onboarding_state", decoded(c.OnboardingState))
	if onboards {
		list, err := adapterProposals(r, c, held, subjectOr)
		if err != nil {
			return failed(r, err)
		}
		data.Set("adapter_proposals", list)
	}
	cursor, err := db.Select[int64](r, `select coalesce(max(id), 0) from public.assistant_events where conversation_id = ?::uuid`, c.ID)
	if err != nil {
		return failed(r, err)
	}
	data.Set("cursor", php.Int(cursor[0]))

	return respondData(data, http.StatusOK)
}

// adapterProposals is OnboardingProposals::list: the person's adapter proposals in the
// conversation, oldest first, fifty at most.
func adapterProposals(ctx context.Context, c *conversation, held func(*string) bool, subjectOr func(*string) string) (php.List, error) {
	found, err := db.Select[struct {
		UUID            string
		Kind            string
		Name            *string
		ArtifactUUID    *string
		Code            *string
		Source          *string
		Fixtures        *string
		RemovedFixtures *string
		Summary         string
		Evidence        *string
		ContentHash     string
		DraftRevision   *int64
		Status          string
		AdapterUUID     *string
		AdapterName     *string
		CreatedAt       *time.Time
		SubjectID       *string
	}](ctx, `select p.uuid::text as uuid, p.kind, p.name, p.artifact_uuid::text as artifact_uuid, p.code, p.source::text as source,
		p.fixtures::text as fixtures, p.removed_fixtures::text as removed_fixtures, p.summary, p.evidence::text as evidence, p.content_hash,
		p.draft_revision, p.status, d.uuid::text as adapter_uuid, d.name as adapter_name, p.created_at,
		p.subject_id::text as subject_id
		from public.device_adapter_proposals p left join public.device_adapters d on d.id = p.device_adapter_id
		where p.conversation_id = ?::uuid and p.user_id = ? order by p.created_at, p.id limit 50`, c.ID, c.UserID)
	if err != nil {
		return nil, err
	}
	list := php.List{}
	for _, p := range found {
		if held(p.SubjectID) {
			p.Code, p.Source, p.Fixtures, p.RemovedFixtures, p.Evidence, p.AdapterName = nil, nil, nil, nil, nil, nil
		}
		list = append(list, object("uuid", p.UUID, "kind", p.Kind, "name", p.Name, "artifact_uuid", p.ArtifactUUID, "code", p.Code,
			"source", decoded(p.Source), "fixtures", decoded(p.Fixtures), "removed_fixtures", decoded(p.RemovedFixtures), "summary", p.Summary,
			"evidence", decoded(p.Evidence), "content_hash", p.ContentHash, "draft_revision", p.DraftRevision, "status", p.Status,
			"adapter_uuid", p.AdapterUUID, "adapter_name", p.AdapterName, "created_at", api.TimeOrNull(p.CreatedAt),
			"subject_id", subjectOr(p.SubjectID)))
	}

	return list, nil
}

// Events is `assistant.events`: what happened in the conversation after a cursor.
func Events(r *web.Request) *web.Response {
	_, c, refused := ownConversation(r)
	if refused != nil {
		return refused
	}
	if err := recover_(r, c.ID); err != nil {
		return failed(r, err)
	}
	fields := queryFields(r, "after")
	if invalid := rules.Validate(fields, [][2]string{{"after", "sometimes|integer|min:0"}}); invalid.Any() {
		return invalid.Response()
	}
	after := int64(0)
	if value, sent := fields.Values["after"]; sent {
		number, _ := rules.Numeric(value)
		after = int64(number)
	}
	events, err := db.Select[struct {
		ID      int64
		RunID   *string
		Type    string
		Payload string
	}](r, `select id, run_id::text as run_id, type, payload::text as payload from public.assistant_events
		where conversation_id = ?::uuid and id > ? order by id limit 250`, c.ID, after)
	if err != nil {
		return failed(r, err)
	}
	list := php.List{}
	for _, e := range events {
		payload, _ := php.Decode([]byte(e.Payload))
		list = append(list, object("id", e.ID, "run_id", e.RunID, "type", e.Type, "payload", payload))
	}
	active, err := db.Select[int](r, `select 1 from public.assistant_runs where conversation_id = ?::uuid and status in ('queued', 'running') limit 1`, c.ID)
	if err != nil {
		return failed(r, err)
	}

	return respondData(object("events", list, "active", len(active) > 0), http.StatusOK)
}

// recover_ is AssistantRecovery::recover for one conversation: a reply that still
// holds part of the allowance five minutes after it was asked for was left by a worker
// that stopped; it fails (or stays cancelled), and gives back what it did not spend.
func recover_(ctx context.Context, conversation string) error {
	return recoverWhere(ctx, `and conversation_id = ?::uuid`, conversation)
}

// recoverAll is AssistantRecovery::recover with no conversation: every reply a stopped
// worker left.
func recoverAll(ctx context.Context) error { return recoverWhere(ctx, ``) }

// Recover is `assistant:recover`, every minute: the replies stopped workers left
// release their reservations and close.
func Recover(ctx context.Context) error {
	if err := dropStoppedCalls(ctx); err != nil {
		return err
	}

	return recoverAll(ctx)
}

// A deletion check recovers an organization's replies first
// (OrganizationDeletion::reservedAssistantRuns).
func init() {
	administration.RecoverAssistant = func(ctx context.Context, organization int64) error {
		return recoverWhere(ctx, `and conversation_id in (select id from public.assistant_conversations where organization_id = ?)`, organization)
	}
}

func recoverWhere(ctx context.Context, where string, args ...any) error {
	stale, err := db.Select[string](ctx, `select id::text from public.assistant_runs where reserved_usd > 0 `+where+`
		and created_at < ? order by id`, append(args, date.Now(ctx).UTC().Add(-5*time.Minute))...)
	if err != nil {
		return err
	}
	for _, id := range stale {
		err := db.Transaction(ctx, func(ctx context.Context) error {
			locked, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid for update`, id)
			if err != nil || len(locked) == 0 || locked[0].ReservedUSD <= 0 {
				return err
			}
			x := locked[0]
			cost := 0.0
			if x.StartedAt != nil {
				cost = x.ReservedUSD
			}
			status := "failed"
			if x.Status == "cancelled" {
				status = "cancelled"
			}
			now := date.Now(ctx).UTC().Truncate(time.Second)
			if _, err := db.Exec(ctx, `update public.assistant_runs set status = ?, error_code = 'assistant.worker_stopped', error_message = ?,
				finished_at = ?, updated_at = ? where id = ?::uuid`, status, workerStopped, now, now, id); err != nil {
				return err
			}
			if err := finish(ctx, id, cost); err != nil {
				return err
			}

			return emit(ctx, x.ConversationID, &id, "status", object("status", status, "message", workerStopped))
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// finish is AssistantBudget::finish: the reply's reservation goes back to its day, and
// what it cost is spent.
func finish(ctx context.Context, id string, cost float64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[struct {
			ReservedUSD float64
			Day         string
		}](ctx, `select reserved_usd::float8 as reserved_usd, to_char(created_at, 'YYYY-MM-DD') as day from public.assistant_runs where id = ?::uuid for update`, id)
		if err != nil || len(locked) == 0 || locked[0].ReservedUSD <= 0 {
			return err
		}
		day := locked[0].Day
		if _, err := db.Exec(ctx, `select 1 from public.assistant_budgets where day = ?::date for update`, day); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.assistant_budgets set reserved_usd = reserved_usd - (select reserved_usd from public.assistant_runs where id = ?::uuid) where day = ?::date`, id, day); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.assistant_budgets set spent_usd = spent_usd + ? where day = ?::date`, cost, day); err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update public.assistant_runs set reserved_usd = 0, cost_usd = ?, updated_at = ? where id = ?::uuid`,
			cost, date.Now(ctx).UTC().Truncate(time.Second), id)

		return err
	})
}

// emit is AssistantEvents::emit.
func emit(ctx context.Context, conversation string, runID *string, kind string, payload php.Value) error {
	_, err := db.Exec(ctx, `insert into public.assistant_events (conversation_id, run_id, type, payload, created_at) values (?::uuid, ?::uuid, ?, ?::json, ?)`,
		conversation, runID, kind, string(php.Encode(payload)), date.Now(ctx).UTC().Truncate(time.Second))

	return err
}

// Cancel is `assistant.cancel`: stop a reply that is queued or running.
func Cancel(r *web.Request) *web.Response {
	_, c, refused := ownConversation(r)
	if refused != nil {
		return refused
	}
	found, err := db.Select[run](r, `select `+runColumns+` where id = ?::uuid`, r.PathValue("run"))
	if err != nil {
		return failed(r, err)
	}
	if len(found) == 0 || found[0].ConversationID != c.ID {
		return api.Message(http.StatusNotFound, "")
	}
	err = db.Transaction(r, func(ctx context.Context) error {
		locked, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid for update`, found[0].ID)
		if err != nil || len(locked) == 0 {
			return err
		}
		if locked[0].Status != "queued" && locked[0].Status != "running" {
			return nil
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.assistant_runs set status = 'cancelled', finished_at = ?, updated_at = ? where id = ?::uuid`, now, now, found[0].ID); err != nil {
			return err
		}
		if locked[0].Status == "queued" {
			return finish(ctx, found[0].ID, 0)
		}

		return nil
	})
	if err != nil {
		return failed(r, err)
	}
	refreshed, err := db.Select[run](r, `select `+runColumns+` where id = ?::uuid`, found[0].ID)
	if err != nil || len(refreshed) == 0 {
		return failed(r, cmpErr(err))
	}
	data, err := runData(r, c, &refreshed[0])
	if err != nil {
		return failed(r, err)
	}

	return respondData(data, http.StatusOK)
}

func cmpErr(err error) error {
	if err == nil {
		return errors.New("the reply was not found again")
	}

	return err
}

// Update is `assistant.update`: the person names a conversation, or chooses whether the
// assistant is told of the page they are on. A name they gave is never replaced.
func Update(r *web.Request) *web.Response {
	_, c, refused := ownConversation(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"title", "required_without:share_page|string|min:1|max:120"}, {"share_page", "sometimes|required|boolean"}}); invalid.Any() {
		return invalid.Response()
	}
	if title, sent := fields.Values["title"].(string); sent {
		if _, err := db.Exec(r, `update public.assistant_conversations set title = ?, titled_by_person = true where id = ?::uuid`, title, c.ID); err != nil {
			return failed(r, err)
		}
	}
	if share, sent := fields.Get("share_page"); sent {
		if _, err := db.Exec(r, `update public.assistant_conversations set share_page = ? where id = ?::uuid`, rules.Truthy(share), c.ID); err != nil {
			return failed(r, err)
		}
	}
	fresh, err := c.again(r)
	if err != nil || fresh == nil {
		return failed(r, cmpErr(err))
	}
	data := fresh.data()
	data.Set("share_page", fresh.SharePage)

	return respondData(data, http.StatusOK)
}

// Destroy is `assistant.destroy`: a conversation, its replies, files and the SDK's
// record of it go, once no reply holds part of the allowance.
func Destroy(r *web.Request) *web.Response {
	_, c, refused := ownConversation(r)
	if refused != nil {
		return refused
	}
	if err := recover_(r, c.ID); err != nil {
		return failed(r, err)
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		// No message is queued while the conversation is locked.
		if err := lockConversation(ctx, c.ID); err != nil {
			return err
		}
		busy, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.assistant_runs where conversation_id = ?::uuid and reserved_usd > 0)`, c.ID)
		if err != nil {
			return err
		}
		if busy {
			return refuse(api.Message(http.StatusConflict, "Wait until the worker has stopped before deleting this conversation."))
		}
		remembered, err := db.Select[string](ctx, `select distinct sdk_conversation_id::text from public.assistant_subjects where conversation_id = ?::uuid and sdk_conversation_id is not null`, c.ID)
		if err != nil {
			return err
		}
		for _, id := range remembered {
			if _, err := db.Exec(ctx, `delete from public.agent_conversation_messages where conversation_id = ?`, id); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `delete from public.agent_conversations where id = ?`, id); err != nil {
				return err
			}
		}
		_, err = db.Exec(ctx, `delete from public.assistant_conversations where id = ?::uuid`, c.ID)

		return err
	})
	if err != nil {
		return answered(r, err)
	}
	if err := storage.Use("local").DeleteDirectory(r, "assistant/"+c.ID); err != nil {
		return failed(r, err)
	}

	return web.NoContent()
}
