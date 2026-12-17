package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"

	laravel "go.laravel.com"

	"app/domain/administration"
	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/php"
	"app/support/settings"
)

// The deployment commands the release tooling runs (tooling/release/manage.py and
// verify_local.py, spec 041 T083). Their options, lines, exit codes and the files they
// write are the PHP application's; like PHP's `$this->info` and `$this->error`, every
// line goes to standard output, and a refusal exits 1.

// refuse writes a refusal line and exits 1, as a PHP command returning FAILURE.
func refuse(c *console.Console, line string) error {
	c.Line(line)

	return console.Exit(1)
}

// newPrivateFile opens path for a credential file as PHP's `fopen($path, 'x')` under
// `umask(0077)`: it must not exist yet, and only its owner may read it.
func newPrivateFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// inPrivateDirectory is the commands' check of --output: an absolute path whose
// directory exists.
func inPrivateDirectory(path string) bool {
	if !strings.HasPrefix(path, "/") {
		return false
	}
	info, err := os.Stat(filepath.Dir(path))

	return err == nil && info.IsDir()
}

// phpJSON is json_encode: `/` escaped, `<`, `>` and `&` not; with pretty, as
// JSON_PRETTY_PRINT writes it (four spaces). A `/` appears only inside strings.
func phpJSON(value any, pretty bool) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if pretty {
		encoder.SetIndent("", "    ")
	}
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}

	return bytes.ReplaceAll(bytes.TrimSuffix(out.Bytes(), []byte("\n")), []byte("/"), []byte(`\/`)), nil
}

// QuarantineRestore is `deployment:quarantine-restore`: on a database restored from a
// backup, it cancels the work that would reach the outside world before the copy is
// resumed: queued jobs (PHP's and this build's), commands in flight, pending mail and
// pushes, and webhooks.
type QuarantineRestore struct{}

func (*QuarantineRestore) Name() string { return "deployment:quarantine-restore" }
func (*QuarantineRestore) Description() string {
	return "Cancel restored external side effects before an isolated recovery is resumed"
}

func (*QuarantineRestore) Run(ctx context.Context, c *console.Console) error {
	if !settings.From(ctx).RecoveryMode {
		return refuse(c, "This command requires explicit IOT_RECOVERY_MODE=true on the isolated restore job.")
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		// This build's own queue, delayed and reserved jobs included. The command runs on
		// databases no Go build has migrated (PHP's does it the same way), where the
		// schema api_go is empty.
		ours, err := db.SelectOne[bool](ctx, `select to_regclass('api_go.jobs') is not null`)
		if err != nil {
			return err
		}
		if ours {
			if _, err := db.Exec(ctx, `delete from api_go.jobs`); err != nil {
				return err
			}
		}
		for _, step := range []struct {
			sql  string
			args []any
		}{
			{`delete from public.jobs`, nil},
			{`update public.device_commands set status = 'uncertain', outstanding_key = null, completed_at = ?, expires_at = ?,
				diagnostic = 'Cancelled by isolated backup recovery; never replay automatically.'
				where outstanding_key is not null`, []any{now, now}},
			{`update public.device_outbox set published_at = ? where type = 'device.command.v1' and published_at is null`, []any{now}},
			{`update public.automation_alert_deliveries set status = 'failed', diagnostic = 'Suppressed by isolated backup recovery.'
				where status = 'pending'`, nil},
			// A restored copy must never push to real phones (spec 033).
			{`update public.push_summaries set status = 'failed', diagnostic = 'Suppressed by isolated backup recovery.'
				where status = 'pending'`, nil},
			{`delete from public.push_devices`, nil},
			{`update public.integration_webhooks set enabled = false`, nil},
			{`update public.integration_webhook_deliveries set status = 'cancelled', diagnostic = 'Suppressed by isolated backup recovery.'
				where status = 'pending'`, nil},
			// The job runs as the postgres recovery role, not the API's.
			{`update device_runtime.commands set status = 'uncertain', expires_at = ?, diagnostic = 'Suppressed by backup recovery.'
				where status in ('dispatching', 'sent')`, []any{now}},
		} {
			if _, err := db.Exec(ctx, step.sql, step.args...); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return err
	}
	c.Line("Restored commands and queued notifications suppressed; webhooks disabled. Review before resuming.")

	return nil
}

// Administrator is `deployment:administrator {email}`: the platform's first super
// administrator, with a generated password written to a new private file, and no demo
// data. It refuses once any super administrator exists.
type Administrator struct{ output string }

func (*Administrator) Name() string { return "deployment:administrator" }
func (*Administrator) Description() string {
	return "Bootstrap the first administrator without demo data or password resets"
}

func (*Administrator) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "email", Description: "The administrator's address", Required: true}}
}

func (a *Administrator) Flags(flags *flag.FlagSet) {
	flags.StringVar(&a.output, "output", "", "New private credential file")
}

func (a *Administrator) Run(ctx context.Context, c *console.Console) error {
	email := ""
	if len(c.Args) > 0 {
		email = c.Args[0]
	}
	if !validEmail(email) {
		return refuse(c, "A valid administrator email is required.")
	}
	taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.users where is_super_admin) or exists (select 1 from public.users where email = ?)`, email)
	if err != nil {
		return err
	}
	if taken {
		return refuse(c, "Administrator already exists, or email belongs to an existing account. No changes made.")
	}
	if !inPrivateDirectory(a.output) {
		return refuse(c, "Provide an absolute --output path in an existing private directory.")
	}
	file, err := newPrivateFile(a.output)
	if err != nil {
		return refuse(c, "Credential file must not already exist.")
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		password, err := authentication.RandomString(32)
		if err != nil {
			return err
		}
		if _, err := createUser(ctx, "Platform administrator", email, password, true); err != nil {
			return err
		}
		data, err := phpJSON(struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}{email, password}, false)
		if err != nil {
			return err
		}

		return writeAll(file, data, "Unable to persist administrator credentials.")
	})
	if err != nil {
		file.Close()
		os.Remove(a.output)

		return err
	}
	file.Close()
	c.Line("Administrator created. Credentials written to the private output file.")

	return nil
}

// validEmail is PHP's FILTER_VALIDATE_EMAIL, as far as an administrator's address
// goes: one address, no display name.
func validEmail(email string) bool {
	parsed, err := mail.ParseAddress(email)

	return err == nil && parsed.Address == email && parsed.Name == "" && strings.Contains(email[strings.LastIndex(email, "@"):], ".")
}

// writeAll writes data and syncs it, or fails with the PHP command's message.
func writeAll(file *os.File, data []byte, failure string) error {
	if n, err := file.Write(data); err != nil || n != len(data) || file.Sync() != nil {
		return errors.New(failure)
	}

	return nil
}

// createUser is `User::forceCreate`: a verified account with the password hashed.
func createUser(ctx context.Context, name, email, password string, super bool) (int64, error) {
	hashed, err := authentication.HashPassword(ctx, password)
	if err != nil {
		return 0, err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)

	return db.SelectOne[int64](ctx, `insert into public.users (name, email, password, is_super_admin, email_verified_at, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?) returning id`, name, email, hashed, super, now, now, now)
}

// demoAllowed is DemoEnvironment::allowed: a local or testing deployment, or staging with
// IOT_STAGING_DEMO_ENABLED.
func demoAllowed(ctx context.Context) bool {
	deployment := settings.From(ctx)

	return deployment.AppEnv == "local" || deployment.AppEnv == "testing" || deployment.AppEnv == "staging" && deployment.StagingDemo
}

// stagingAllowed: staging with IOT_STAGING_DEMO_ENABLED, and nothing else.
func stagingAllowed(ctx context.Context) bool {
	deployment := settings.From(ctx)

	return deployment.AppEnv == "staging" && deployment.StagingDemo
}

// Staging is `deployment:staging`: the staging deployment's accounts, made once and
// never again. A super administrator, and two organizations each with an operator, a
// moderator and a member; only the passwords made by this run go into the new private
// file. A deleted organization or person is not made again, nor a membership a tester
// took away.
type Staging struct{ output string }

func (*Staging) Name() string { return "deployment:staging" }
func (*Staging) Description() string {
	return "Create additive staging accounts without replacing tester changes"
}

func (s *Staging) Flags(flags *flag.FlagSet) {
	flags.StringVar(&s.output, "output", "", "New private credential file")
}

// stagingOrganizations are the organizations staging starts with, in the order made.
var stagingOrganizations = []struct{ slug, name string }{
	{"acme-manufacturing", "Acme Manufacturing"},
	{"northstar-utilities", "Northstar Utilities"},
}

func (s *Staging) Run(ctx context.Context, c *console.Console) error {
	if !stagingAllowed(ctx) {
		return refuse(c, "Requires staging and IOT_STAGING_DEMO_ENABLED=true.")
	}
	if !inPrivateDirectory(s.output) {
		return refuse(c, "Provide --output in an existing private directory.")
	}
	// PHP's command seeds the permissions first (PermissionSeeder). This build holds no
	// permission catalogue: the release seeds them with PHP's migrate image just before
	// (manage.py, verify_local.py), so here they must already be there.
	seeded, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.permissions where guard_name = 'web')`)
	if err != nil {
		return err
	}
	if !seeded {
		return refuse(c, "Seed the permissions first: php artisan db:seed --class=PermissionSeeder --force")
	}
	file, err := newPrivateFile(s.output)
	if err != nil {
		return refuse(c, "Output must be a new private file.")
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		type credential struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		credentials := []credential{}
		person := func(email, name string, super bool) (int64, error) {
			existing, err := db.Select[int64](ctx, `select id from public.users where email = ? limit 1`, email)
			if err != nil || len(existing) > 0 {
				if err != nil {
					return 0, err
				}

				return existing[0], nil
			}
			password, err := authentication.RandomString(32)
			if err != nil {
				return 0, err
			}
			id, err := createUser(ctx, name, email, password, super)
			credentials = append(credentials, credential{email, password})

			return id, err
		}
		admin, err := person("staging-admin@example.test", "Staging administrator", true)
		if err != nil {
			return err
		}
		for _, made := range stagingOrganizations {
			// A repeat run never makes again an organization, membership or role a tester removed.
			exists, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organizations where slug = ?)`, made.slug)
			if err != nil {
				return err
			}
			if exists {
				continue
			}
			organization, err := createOrganization(ctx, made.slug, made.name)
			if err != nil {
				return err
			}
			if err := administration.EnsureDefaultRoles(ctx, organization); err != nil {
				return err
			}
			for _, member := range []struct{ label, role string }{
				{"operator", "organization-admin"}, {"moderator", "moderator"}, {"member", "member"},
			} {
				id, err := person(made.slug+"."+member.label+"@example.test", made.name+" "+member.label, false)
				if err != nil {
					return err
				}
				if _, err := db.Exec(ctx, `insert into public.organization_user (organization_id, user_id) values (?, ?) on conflict do nothing`,
					organization.ID, id); err != nil {
					return err
				}
				if _, err := db.Exec(ctx, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
					select id, ?, ?, organization_id from public.roles where organization_id = ? and name = ? and guard_name = 'web'
					on conflict do nothing`, php.User, id, organization.ID, member.role); err != nil {
					return err
				}
			}
			days := 7
			if err := administration.UpdateRetention(ctx, &organization, &days, 0, true, admin); err != nil {
				return err
			}
		}
		data, err := phpJSON(credentials, true)
		if err != nil {
			return err
		}

		return writeAll(file, data, "Unable to persist generated credentials.")
	})
	if err != nil {
		file.Close()
		os.Remove(s.output)

		return err
	}
	file.Close()
	c.Line("Staging accounts prepared. Only newly created passwords are in the private output file.")

	return nil
}

// createOrganization is `Organization::create` with nothing but a slug and a name: the
// model makes it a billing account of its own name and assigns it there.
func createOrganization(ctx context.Context, slug, name string) (organizations.Organization, error) {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	account, err := db.SelectOne[int64](ctx, `insert into public.billing_accounts (uuid, name, created_at, updated_at)
		values (?, ?, ?, ?) returning id`, str.UUID(), name, now, now)
	if err != nil {
		return organizations.Organization{}, err
	}
	organization, err := db.SelectOne[organizations.Organization](ctx, `insert into public.organizations (uuid, name, slug, billing_account_id, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid, name, slug, billing_account_id`, str.UUID(), name, slug, account, now, now)
	if err != nil {
		return organizations.Organization{}, err
	}
	_, err = db.Exec(ctx, `insert into public.billing_account_assignments
		(billing_account_id, organization_id, organization_uuid, organization_name, started_at, assigned_by)
		values (?, ?, ?, ?, ?, null)`, account, organization.ID, organization.UUID, organization.Name, now)

	return organization, err
}
