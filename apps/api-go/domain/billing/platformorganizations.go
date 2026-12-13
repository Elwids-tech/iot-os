package billing

import (
	"context"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// CreatedOrganization is OrganizationResource as the platform's create answers it:
// with its billing account.
type CreatedOrganization struct {
	UUID            string                           `json:"uuid"`
	Name            string                           `json:"name"`
	Slug            string                           `json:"slug"`
	Logo            *branding.Image                  `json:"logo"`
	LogoDark        *branding.Image                  `json:"logo_dark"`
	Brand           organizations.Brand              `json:"brand"`
	TwoStepRequired bool                             `json:"two_step_required"`
	BillingAccount  administration.BillingAccountRef `json:"billing_account"`
	Capabilities    organizations.Capabilities       `json:"capabilities"`
}

// newOrganization is StoreOrganizationRequest once it passes.
type newOrganization struct {
	name, slug   string
	account      *accountRow
	accountName  *string
	accountEmail *string
	plan         *planRow
	trialPlan    *planRow
	trialEndsAt  *time.Time
	trial        bool
}

// onlyKeys is the OnlyKeys rule: an array may hold only the keys named.
func onlyKeys(value php.Value, keys ...string) bool {
	object, isObject := value.(*php.Object)
	if !isObject {
		return true
	}
	for _, key := range object.Keys {
		if !slices.Contains(keys, key) {
			return false
		}
	}

	return true
}

// readNewOrganization checks StoreOrganizationRequest's rules, in their order.
func readNewOrganization(ctx context.Context, fields *php.Object) (*newOrganization, *api.Invalid, error) {
	invalid := &api.Invalid{}
	found := &newOrganization{}
	if err := administration.NameAndSlug(ctx, fields.Values["name"], fields.Values["slug"], nil, invalid); err != nil {
		return nil, nil, err
	}
	found.name, _ = fields.Values["name"].(string)
	found.slug, _ = fields.Values["slug"].(string)

	// billing_account_uuid: nullable, uuid, an account not deleted, not with a new one.
	if value := fields.Values["billing_account_uuid"]; value != nil {
		text, isText := value.(string)
		if !isText || !api.IsUUID(text) {
			invalid.Add("billing_account_uuid", "The billing account uuid field must be a valid UUID.")
		} else {
			account, err := accountByUUID(ctx, text)
			if err != nil {
				return nil, nil, err
			}
			if account == nil {
				invalid.Add("billing_account_uuid", "That billing account no longer exists.")
			}
			found.account = account
		}
		if other, _ := fields.Get("new_billing_account"); rules.Required(value) && rules.Required(other) {
			invalid.Add("billing_account_uuid", "Choose an existing billing account or a new one, not both.")
		}
	}

	// new_billing_account: nullable, an array of name and contact_email.
	if value := fields.Values["new_billing_account"]; value != nil {
		if !rules.IsArray(value) {
			invalid.Add("new_billing_account", "The new billing account field must be an array.")
		} else if !onlyKeys(value, "name", "contact_email") {
			invalid.Add("new_billing_account", "The new billing account may only set name, contact_email.")
		}
	}
	invalid.Merge(rules.Validate(fields, [][2]string{{"new_billing_account.name", "required_with:new_billing_account|string|max:255"}}))
	if account, isObject := fields.Values["new_billing_account"].(*php.Object); isObject {
		found.accountName = nullableText(account.Values["name"])
		if value, given := account.Values["contact_email"]; given && value != nil {
			if text, isText := value.(string); !isText || !authentication.ValidEmail(text) {
				invalid.Add("new_billing_account.contact_email", "The new billing account.contact email field must be a valid email address.")
			}
			invalid.Merge(rules.Validate(fields, [][2]string{{"new_billing_account.contact_email", "nullable|max:255"}}))
			found.accountEmail = nullableText(value)
		}
	}

	// plan_uuid: nullable, uuid, a plan not archived, only for a new account.
	if value := fields.Values["plan_uuid"]; value != nil {
		plan, err := livePlan(ctx, invalid, "plan_uuid", value)
		if err != nil {
			return nil, nil, err
		}
		found.plan = plan
		if other, _ := fields.Get("billing_account_uuid"); rules.Required(value) && rules.Required(other) {
			invalid.Add("plan_uuid", "An existing billing account keeps its plan; choose a plan only for a new account.")
		}
	}

	// trial: nullable, an array of plan_uuid and ends_at, only on a new account without a plan.
	if value := fields.Values["trial"]; value != nil {
		found.trial = true
		if !rules.IsArray(value) {
			invalid.Add("trial", "The trial field must be an array.")
		} else if !onlyKeys(value, "plan_uuid", "ends_at") {
			invalid.Add("trial", "The trial may only set plan_uuid, ends_at.")
		}
		if rules.Required(value) {
			for _, other := range []string{"billing_account_uuid", "plan_uuid"} {
				if there, _ := fields.Get(other); rules.Required(there) {
					invalid.Add("trial", "Start a trial only on a new billing account, instead of choosing its plan.")

					break
				}
			}
		}
	}
	trial, _ := fields.Values["trial"].(*php.Object)
	trialPlan := php.Value(nil)
	if trial != nil {
		trialPlan = trial.Values["plan_uuid"]
	}
	if required := rules.Validate(fields, [][2]string{{"trial.plan_uuid", "required_with:trial"}}); required.Any() {
		invalid.Merge(required)
	} else if trialPlan != nil {
		plan, err := livePlan(ctx, invalid, "trial.plan_uuid", trialPlan)
		if err != nil {
			return nil, nil, err
		}
		found.trialPlan = plan
	}
	ends := rules.ValidateAt(date.Now(ctx), fields, [][2]string{{"trial.ends_at", "nullable|date|after:now"}})
	for i, message := range ends.Messages("trial.ends_at") {
		if message == "The trial.ends at field must be a date after now." {
			ends.Messages("trial.ends_at")[i] = "Choose an end date in the future."
		}
	}
	invalid.Merge(ends)
	if trial != nil {
		if text, isText := trial.Values["ends_at"].(string); isText {
			at, _ := rules.ParseTime(text)
			at = at.UTC()
			found.trialEndsAt = &at
		}
	}

	return found, invalid, nil
}

// livePlan is `uuid` and Rule::exists('billing_plans')->whereNull('archived_at') with
// the request's own message.
func livePlan(ctx context.Context, invalid *api.Invalid, field string, value php.Value) (*planRow, error) {
	text, isText := value.(string)
	if !isText || !api.IsUUID(text) {
		invalid.Add(field, "The "+fieldName(field)+" field must be a valid UUID.")

		return nil, nil
	}
	plan, err := planByUUID(ctx, text, false)
	if err != nil {
		return nil, err
	}
	if plan == nil || plan.ArchivedAt != nil {
		invalid.Add(field, "Choose a plan that exists and is not archived.")

		return nil, nil
	}

	return plan, nil
}

func fieldName(field string) string {
	if field == "plan_uuid" {
		return "plan uuid"
	}

	return "trial.plan uuid"
}

// StorePlatformOrganization creates an organization for the platform
// (`v1.admin.organizations.store`): on an existing billing account, or a new one made
// with it, which may start on a plan or a trial.
func StorePlatformOrganization(r *web.Request) *web.Response {
	user, member, refused := administration.PlatformStaff(r)
	if refused != nil {
		return refused
	}
	found, invalid, err := readNewOrganization(r, input.JSON(r))
	if err != nil {
		return web.Fail(err)
	}
	if invalid.Any() {
		return invalid.Response()
	}

	committed := &afterCommit{}
	var created organizations.Organization
	var account *accountRow
	err = db.Transaction(r, func(ctx context.Context) error {
		ctx = committed.collect(ctx)
		now := stampNow(ctx)
		account = found.account
		if account == nil {
			name := found.name
			if found.accountName != nil {
				name = *found.accountName
			}
			row, err := db.SelectOne[accountRow](ctx, `insert into public.billing_accounts as account (uuid, name, contact_email, created_at, updated_at)
				values (gen_random_uuid(), ?, ?, ?, ?) returning `+accountColumns, name, found.accountEmail, now, now)
			if err != nil {
				return err
			}
			account = &row
			if err := audit.Record(ctx, audit.Entry{Action: "billing_account.created", Actor: &user.ID, SubjectUUID: row.UUID,
				Details: map[string]any{"name": row.Name}}); err != nil {
				return err
			}
		}
		if found.plan != nil {
			if _, err := db.Exec(ctx, `insert into public.billing_plan_assignments (uuid, billing_account_id, billing_plan_id, kind, started_at, assigned_by)
				values (gen_random_uuid(), ?, ?, 'paid', ?, ?)`, account.ID, found.plan.ID, now, user.ID); err != nil {
				return err
			}
			if err := recheckDeviceLimit(ctx, account.ID); err != nil {
				return err
			}
			if err := audit.Record(ctx, audit.Entry{Action: "billing_account.plan_assigned", Actor: &user.ID, Subject: account.subject(),
				Details: map[string]any{"from": nil, "to": map[string]any{"uuid": found.plan.UUID, "name": found.plan.Name}, "kind": "paid"}}); err != nil {
				return err
			}
		}
		if found.trial {
			if _, err := replaceAssignment(ctx, nil, account.ID, found.trialPlan, "trial", &user.ID, "changed", found.trialEndsAt, now); err != nil {
				return err
			}
			if err := audit.Record(ctx, audit.Entry{Action: "billing_account.trial_started", Actor: &user.ID, Subject: account.subject(),
				Details: map[string]any{"plan": map[string]any{"uuid": found.trialPlan.UUID, "name": found.trialPlan.Name},
					"ends_at": timeText(found.trialEndsAt), "from": nil}}); err != nil {
				return err
			}
		}
		organization, err := db.SelectOne[organizations.Organization](ctx, `insert into public.organizations (uuid, name, slug, billing_account_id, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid, name, slug, billing_account_id`, str.UUID(), found.name, found.slug, account.ID, now, now)
		if err != nil {
			return err
		}
		created = organization
		if _, err := db.Exec(ctx, `insert into public.billing_account_assignments
			(billing_account_id, organization_id, organization_uuid, organization_name, started_at, assigned_by)
			values (?, ?, ?, ?, ?, ?)`, account.ID, organization.ID, organization.UUID, organization.Name, now, user.ID); err != nil {
			return err
		}
		if err := administration.EnsureDefaultRoles(ctx, organization); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "organization.created", Organization: &organization.ID, Actor: &user.ID,
			Subject: &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name},
			Details: map[string]any{"slug": organization.Slug, "billing_account": map[string]any{"uuid": account.UUID, "name": account.Name}}})
	})
	if err != nil {
		return web.Fail(err)
	}
	if err := committed.run(r); err != nil {
		return web.Fail(err)
	}
	fresh, err := organizations.ByID(r, created.ID)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := organizations.Resources(r, r.Root(), []organizations.Organization{*fresh}, member)
	if err != nil {
		return web.Fail(err)
	}
	resource := resources[0]

	return web.JSON(map[string]any{"data": CreatedOrganization{UUID: resource.UUID, Name: resource.Name, Slug: resource.Slug, Logo: resource.Logo,
		LogoDark: resource.LogoDark, Brand: resource.Brand, TwoStepRequired: resource.TwoStepRequired,
		BillingAccount: administration.BillingAccountRef{UUID: account.UUID, Name: account.Name}, Capabilities: resource.Capabilities}}).
		WithStatus(http.StatusCreated)
}
