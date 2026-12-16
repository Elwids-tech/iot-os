// Package access puts a request inside one organization: the PHP application's
// ResolveOrganizationContext middleware and the authorization its controllers ask for
// (spec 041, FR-009). Everything an operation reads after it is scoped by the
// organization found here, and by nothing the client sent.
package access

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/branding"
	"app/support/api"
	"app/support/php"
)

// Context is the organization a request is in, and the person in it.
type Context struct {
	OrganizationID   int64
	OrganizationUUID string
	OrganizationName string
	User             *authentication.User
	// Device is the device the path names, wherever it belongs, or nil when the path
	// names none (Laravel binds it before it looks at the organization).
	Device *Device
	// Dashboard is the dashboard the path names, wherever it belongs, or nil.
	Dashboard *Dashboard
	// Command is the device command the path names, of whichever device, or nil.
	Command *Command
	// Alert is the path's alert, if it names one.
	Alert *Alert
	// Workflow is the path's automation, of whichever organization, if it names one.
	Workflow *Workflow
	// Application is the path's integration application, of whichever organization.
	Application *IntegrationApplication
	// Ticket is the path's support ticket, of whichever organization, if it names one;
	// Attachment is its attachment, of whichever ticket.
	Ticket     *Ticket
	Attachment *Attachment
	// Person is the person the path names (`{user}`), wherever they belong.
	Person *int64
	// bound are the other rows the path names, by parameter (pathModels).
	bound map[string]*Bound
	held  map[string]bool
}

// Ticket is a support ticket a path names.
type Ticket struct {
	ID             int64
	OrganizationID *int64
}

// Attachment is a ticket's attachment a path names.
type Attachment struct {
	ID       int64
	TicketID int64
}

// Bound is a row a path names by its UUID, of whichever organization.
type Bound struct {
	ID             int64
	OrganizationID int64
}

// pathModel is a path parameter Laravel binds to a model by its UUID: a missing row is
// a 404 naming the model, before anyone's membership is looked at.
type pathModel struct {
	param, table, class string
	// after is the path's segment just before the parameter, or "" for any: routes of
	// other domains may give the same parameter to another model
	// (`agent-connections/{connection}`, `adapter-connections/{connection}`).
	after string
	// organization is the row's organization column, or "" when it has none.
	organization string
	// scope narrows the rows, as a model's global scope does.
	scope string
	// key is the column the path's value names, `uuid` unless the record's own key is
	// its UUID (`id`).
	key string
	// under is a segment the path must hold before the parameter, or "" for any: a
	// device's `parameters/{parameter}` is a parameter UUID, not a profile's parameter.
	under string
}

// pathModels are bound in this order, which is each route's parameter order.
var pathModels = []pathModel{
	{"geofence", "geofences", `App\Domain\Geospatial\Models\Geofence`, "", "organization_id", "", "", ""},
	{"batch", "geofence_activation_batches", `App\Domain\Geospatial\Models\GeofenceActivationBatch`, "", "organization_id", "", "", ""},
	{"type", "entity_types", `App\Domain\Entities\Models\EntityType`, "", "organization_id", "", "", ""},
	{"entity", "entities", `App\Domain\Entities\Models\Entity`, "", "organization_id", "", "", ""},
	{"site", "entities", `App\Domain\Devices\Models\Site`, "", "organization_id", `archived_at is null and entity_type_id in (select id from public.entity_types where key = 'site')`, "", ""},
}

// Binding is a path model another domain binds: a domain registers its own from an init
// function, the outer record of a path first (`adapter` before `candidate`).
type Binding struct {
	// Parameter is the path's parameter, without braces.
	Parameter string
	// After is the path's segment just before the parameter.
	After string
	// Table is the record's table, in schema public; it has `id` and `uuid`.
	Table string
	// Class is the PHP model's class, as the 404 names it.
	Class string
	// Organization is the record's organization column, or "" when it has none.
	Organization string
	// Key is the column the path names it by: "" for `uuid`, or `id` for a record whose
	// key is a UUID (`HasUuids`); such a record's Bound.ID is 0.
	Key string
	// Scope narrows the rows, as a model's global scope does (`deleted_at is null` for
	// a soft-deleting model), or is "".
	Scope string
	// Under is a segment the path must hold before the parameter (`device-profiles`), or
	// "" for any.
	Under string
}

// Bind registers a binding. It is meant for init functions.
func Bind(binding Binding) {
	pathModels = append(pathModels, pathModel{binding.Parameter, binding.Table, binding.Class, binding.After, binding.Organization, binding.Scope, binding.Key, binding.Under})
}

func (c *Context) BoundAt(param string) *Bound { return c.bound[param] }

// IntegrationApplication is an integration application a path names.
type IntegrationApplication struct {
	ID             int64
	OrganizationID int64
}

// Device is a device a path names.
type Device struct {
	ID             int64
	UUID           string
	OrganizationID int64
}

// Command is a device command a path names.
type Command struct {
	ID        int64
	DeviceID  int64
	CreatedBy *int64
}

// Dashboard is a dashboard a path names.
type Dashboard struct {
	ID             int64
	OrganizationID int64
}

// Alert is an automation alert the path names.
type Alert struct {
	ID             int64
	OrganizationID int64
}

// Workflow is an automation the path names.
type Workflow struct {
	ID             int64
	OrganizationID int64
}

// InThisOrganization answers 404, as DeviceAuthorization does, when the path's device
// belongs to another organization. Nil means go on.
func (c *Context) InThisOrganization() *web.Response {
	if c.Device == nil || c.Device.OrganizationID != c.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}

	return nil
}

// Can reports whether the person holds a permission in the organization. A super
// administrator holds every one.
func (c *Context) Can(permission string) bool {
	return c.User.IsSuperAdmin || c.held[permission]
}

type key struct{}

// For is the context of a person acting in an organization without a session: a
// partner application acting for them (ADR-033). Their permissions are read here.
func For(ctx context.Context, user *authentication.User, organization int64, uuid, name string) (*Context, error) {
	held, err := authorization.HeldBy(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	return &Context{OrganizationID: organization, OrganizationUUID: uuid, OrganizationName: name, User: user, held: held[organization]}, nil
}

// With puts the context on a request's context, as the Organization middleware does.
func With(ctx context.Context, in *Context) context.Context { return context.WithValue(ctx, key{}, in) }

// In returns the request's organization context; the Organization middleware set it.
func In(ctx context.Context) *Context {
	found, _ := ctx.Value(key{}).(*Context)

	return found
}

// Authorize answers 403, as `abort_unless(..., 403)` does, unless the person holds the
// permission in the request's organization. Nil means go on.
func Authorize(ctx context.Context, permission string) *web.Response {
	if !In(ctx).Can(permission) {
		return api.Message(http.StatusForbidden, "")
	}

	return nil
}

// Organization finds the organization the path names and lets in its members and
// super administrators. It runs after the sign-in check.
type Organization struct{}

func (Organization) Handle(r *web.Request, next web.Next) *web.Response {
	user := authentication.Current(r)
	named := r.PathValue("organization")

	found, err := db.Select[struct {
		ID               int64
		UUID             string
		Name             string
		BillingAccountID *int64
	}](r.Context(), `select id, uuid::text as uuid, name, billing_account_id from public.organizations where uuid = ? and deleted_at is null limit 1`, named)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if len(found) == 0 {
		return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Organization+"] "+named))
	}
	organization := found[0]

	// The device or dashboard is bound with the organization, before anyone's membership is looked at.
	var device *Device
	if named := r.PathValue("device"); named != "" {
		devices, err := db.Select[Device](r.Context(),
			`select id, uuid::text as uuid, organization_id from public.devices where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(devices) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"] "+named))
		}
		device = &devices[0]
	}

	// Reconciling a command takes it as a plain string, as the PHP route does: the
	// command is looked up inside, with its own 404.
	var command *Command
	if named := r.PathValue("command"); named != "" && !strings.HasSuffix(r.URL.Path, "/reconcile") {
		commands, err := db.Select[Command](r.Context(),
			`select id, device_id, created_by from public.device_commands where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(commands) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.DeviceCommand+"] "+named))
		}
		command = &commands[0]
	}

	var alert *Alert
	if named := r.PathValue("alert"); named != "" {
		alerts, err := db.Select[Alert](r.Context(),
			`select id, organization_id from public.automation_alerts where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(alerts) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Alert+"] "+named))
		}
		alert = &alerts[0]
	}

	var workflow *Workflow
	if named := r.PathValue("workflow"); named != "" {
		workflows, err := db.Select[Workflow](r.Context(),
			`select id, organization_id from public.automation_workflows where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(workflows) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Workflow+"] "+named))
		}
		workflow = &workflows[0]
	}

	var dashboard *Dashboard
	if named := r.PathValue("dashboard"); named != "" {
		dashboards, err := db.Select[Dashboard](r.Context(),
			`select id, organization_id from public.dashboards where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(dashboards) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Dashboard+"] "+named))
		}
		dashboard = &dashboards[0]
	}

	var application *IntegrationApplication
	if named := r.PathValue("application"); named != "" {
		applications, err := db.Select[IntegrationApplication](r.Context(),
			`select id, organization_id from public.integration_applications where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(applications) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.IntegrationApplication+"] "+named))
		}
		application = &applications[0]
	}

	bound := map[string]*Bound{}
	for _, model := range pathModels {
		named := r.PathValue(model.param)
		if named == "" || (model.after != "" && !strings.Contains(r.URL.Path+"/", "/"+model.after+"/"+named+"/")) ||
			(model.under != "" && !strings.Contains(r.URL.Path, "/"+model.under+"/")) {
			continue
		}
		organizationColumn := "0"
		if model.organization != "" {
			organizationColumn = "coalesce(" + model.organization + ", 0)"
		}
		key, id := "uuid", "id"
		if model.key == "id" {
			key, id = "id", "0"
		}
		rows, err := db.Select[Bound](r.Context(), `select `+id+` as id, `+organizationColumn+` as organization_id from public.`+model.table+` where `+key+` = ?`+scoped(model.scope)+` limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(rows) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+model.class+"] "+named))
		}
		bound[model.param] = &rows[0]
	}

	// A ticket, its attachment and the person a ticket's path names are bound in the
	// order the PHP route lists them.
	var ticket *Ticket
	if named := r.PathValue("ticket"); named != "" {
		tickets, err := db.Select[Ticket](r.Context(), `select id, organization_id from public.support_tickets where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(tickets) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Ticket+"] "+named))
		}
		ticket = &tickets[0]
	}
	var attachment *Attachment
	if named := r.PathValue("attachment"); named != "" {
		attachments, err := db.Select[Attachment](r.Context(), `select id, ticket_id from public.support_ticket_attachments where uuid = ? limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(attachments) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.TicketAttachment+"] "+named))
		}
		attachment = &attachments[0]
	}
	var person *int64
	if named := r.PathValue("user"); named != "" && ticket != nil {
		people, err := db.Select[int64](r.Context(), `select id from public.users where id = ?::bigint limit 1`, named)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(people) == 0 {
			return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.User+"] "+named))
		}
		person = &people[0]
	}

	// On a billing account's address only its organizations exist (spec 036, FR-021),
	// for members of others and for super administrators alike.
	if !branding.Reaches(r.Context(), organization.BillingAccountID) {
		return branding.Refusal(http.StatusNotFound, branding.NotAvailableHere, "This organization is not available at this address.", "")
	}

	if !user.IsSuperAdmin {
		member, err := db.Select[int](r.Context(),
			`select 1 from public.organization_user where user_id = ? and organization_id = ? limit 1`, user.ID, organization.ID)
		if err != nil {
			r.Report(err)

			return api.ServerError()
		}
		if len(member) == 0 {
			return api.Message(http.StatusForbidden, "You do not belong to this organization.")
		}
	}

	held, err := authorization.HeldBy(r.Context(), user.ID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return next(r.WithContext(context.WithValue(r.Context(), key{}, &Context{
		OrganizationID:   organization.ID,
		OrganizationUUID: organization.UUID,
		OrganizationName: organization.Name,
		User:             user,
		Device:           device,
		Dashboard:        dashboard,
		Command:          command,
		Alert:            alert,
		Workflow:         workflow,
		Application:      application,
		Ticket:           ticket,
		Attachment:       attachment,
		Person:           person,
		bound:            bound,
		held:             held[organization.ID],
	})))
}

func scoped(scope string) string {
	if scope == "" {
		return ""
	}

	return ` and ` + scope
}
