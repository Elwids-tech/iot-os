package signup

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/branding"
	"app/domain/organizations"
	"app/support/php"
)

// defaultRoles are OrganizationRoleName's cases, in order: the roles every organization
// starts with. The administrator holds the organization's whole ceiling; the others
// what they list of it.
var defaultRoles = []struct {
	name, displayName string
	permissions       []string
}{
	{name: "organization-admin", displayName: "Organization Admin"},
	{name: "moderator", displayName: "Moderator", permissions: []string{
		"Device.view", "Entity.view", "Dashboard.view", "Dashboard.create", "Workflow.view", "Organization.view",
		"User.view-any", "User.view", "DeviceProfile.view-any", "DeviceProfile.view", "DeviceProfile.validate",
	}},
	{name: "member", displayName: "Member", permissions: []string{
		"Device.view", "Entity.view", "Dashboard.view", "Workflow.view", "Organization.view",
		"DeviceProfile.view-any", "DeviceProfile.view",
	}},
}

// complete is SignUps::complete, inside the confirming transaction: the person's
// account, their billing account with them as its owner, and the organization they named
// with them as its administrator (OwnerOrganizations::create, source `sign_up`). It gives
// the welcome to send once the transaction commits. assignedBy is whoever the confirming
// browser is signed in as, if anyone (the assignment's `assigned_by` is `auth()->id()`).
func complete(ctx context.Context, signUp *pendingRow, assignedBy *int64) (*welcomeMail, error) {
	// Laravel writes `now()` to the second.
	now := date.Now(ctx).UTC().Truncate(time.Second)

	user, err := db.SelectOne[int64](ctx, `insert into public.users (name, email, password, email_verified_at, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?) returning id`, signUp.Name, signUp.Email, signUp.Password, now, now, now)
	if err != nil {
		return nil, err
	}

	account, err := db.SelectOne[struct {
		ID   int64
		UUID string
	}](ctx, `insert into public.billing_accounts (uuid, name, contact_email, created_at, updated_at)
		values (?, ?, ?, ?, ?) returning id, uuid::text as uuid`, str.UUID(), signUp.OrganizationName, signUp.Email, now, now)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "billing_account.created", Actor: &user, SubjectUUID: account.UUID,
		Details: map[string]any{"name": signUp.OrganizationName}}); err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `insert into public.billing_account_owners (billing_account_id, user_id, added_by, created_at) values (?, ?, ?, ?)`,
		account.ID, user, user, now); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "billing_account.owner_added", Actor: &user, SubjectUUID: account.UUID,
		Details: map[string]any{"user_id": user, "user_name": signUp.Name}}); err != nil {
		return nil, err
	}

	// A new account has no organization, override or plan, so the deployment's default
	// organization allowance (one) leaves room for this one.
	slug, err := freeSlug(ctx, signUp.OrganizationName)
	if err != nil {
		return nil, err
	}
	organization, err := db.SelectOne[organizations.Organization](ctx, `insert into public.organizations (uuid, name, slug, billing_account_id, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid, name, slug, billing_account_id`,
		str.UUID(), signUp.OrganizationName, slug, account.ID, now, now)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `insert into public.billing_account_assignments
		(billing_account_id, organization_id, organization_uuid, organization_name, started_at, assigned_by)
		values (?, ?, ?, ?, ?, ?)`, account.ID, organization.ID, organization.UUID, organization.Name, now, assignedBy); err != nil {
		return nil, err
	}

	administrator, err := ensureDefaultRoles(ctx, organization, now)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `insert into public.organization_user (organization_id, user_id) values (?, ?)`, organization.ID, user); err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id) values (?, ?, ?, ?)`,
		administrator, php.User, user, organization.ID); err != nil {
		return nil, err
	}
	subject := &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name}
	if err := audit.Record(ctx, audit.Entry{Action: "organization.created", Organization: &organization.ID, Actor: &user, Subject: subject,
		Details: map[string]any{
			"slug":            organization.Slug,
			"billing_account": map[string]any{"uuid": account.UUID, "name": signUp.OrganizationName},
			"source":          "sign_up",
		}}); err != nil {
		return nil, err
	}

	if _, err := db.Exec(ctx, `update public.sign_ups set state = 'completed', password = null, confirmed_at = ?, completed_at = ?,
		user_id = ?, organization_id = ?, billing_account_id = ?, updated_at = ? where id = ?`,
		now, now, user, organization.ID, account.ID, now, signUp.ID); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "sign_up.completed", Organization: &organization.ID, Actor: &user, Subject: subject,
		Details: map[string]any{"sign_up_uuid": signUp.UUID, "billing_account_uuid": account.UUID}}); err != nil {
		return nil, err
	}
	signUp.State, signUp.Password, signUp.CompletedAt = Completed, nil, &now
	signUp.UserID, signUp.OrganizationID = &user, &organization.ID

	// The welcome reads the settings when it is sent, as the queued PHP mail does.
	current, err := currentSettings(ctx)
	if err != nil {
		return nil, err
	}
	portal := platformLink(ctx, "")
	if main, err := branding.MainURL(ctx, &account.ID); err != nil {
		return nil, err
	} else if main != nil {
		portal = strings.TrimRight(*main, "/")
	}
	welcome := WelcomeMail(portal, appOf(ctx), signUp.Name, organization.Name, organization.UUID, current.FreeBeta)

	return &welcome, nil
}

// ensureDefaultRoles is OrganizationDefaultRoles::ensure for a new organization: it
// creates the default roles with their permissions and gives the administrator role.
func ensureDefaultRoles(ctx context.Context, organization organizations.Organization, now time.Time) (int64, error) {
	ceiling, err := administration.Ceiling(ctx, organization)
	if err != nil {
		return 0, err
	}
	var administrator int64
	for _, role := range defaultRoles {
		id, err := db.SelectOne[int64](ctx, `insert into public.roles (organization_id, name, display_name, is_default, guard_name, created_at, updated_at)
			values (?, ?, ?, true, 'web', ?, ?) returning id`, organization.ID, role.name, role.displayName, now, now)
		if err != nil {
			return 0, err
		}
		if administrator == 0 {
			administrator = id
		}
		for _, permission := range ceiling {
			if role.permissions != nil && !slices.Contains(role.permissions, permission.Name) {
				continue
			}
			if _, err := db.Exec(ctx, `insert into public.role_has_permissions (permission_id, role_id) values (?, ?)`, permission.ID, id); err != nil {
				return 0, err
			}
		}
	}

	return administrator, nil
}

// freeSlug is OwnerOrganizations::freeSlug: the name's slug, or the first free `-2`,
// `-3`... after it. Trashed organizations count, because the unique index does.
func freeSlug(ctx context.Context, name string) (string, error) {
	base := laravelSlug(name)
	if base == "" {
		base = "organization"
	}
	for suffix := 1; ; suffix++ {
		slug := base
		if suffix > 1 {
			slug = base + "-" + strconv.Itoa(suffix)
		}
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organizations where slug = ?)`, slug)
		if err != nil || !taken {
			return slug, err
		}
	}
}

var (
	slugUnderscores = regexp.MustCompile(`_+`)
	slugOther       = regexp.MustCompile(`[^-\pL\pN\s]+`)
	slugSeparators  = regexp.MustCompile(`[-\s]+`)
)

// laravelSlug is Str::slug with its defaults: ASCII, `_` and `@` spelled out, then
// lowercase words joined by `-`.
func laravelSlug(title string) string {
	title = str.ASCII(title)
	title = slugUnderscores.ReplaceAllString(title, "-")
	title = strings.ReplaceAll(title, "@", "-at-")
	title = slugOther.ReplaceAllString(strings.ToLower(title), "")
	title = slugSeparators.ReplaceAllString(title, "-")

	return strings.Trim(title, "-")
}
