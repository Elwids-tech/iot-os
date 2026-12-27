package feature_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/tests"
)

// Creating, changing and deleting an organization's roles (spec 041, T051), replayed
// against what the PHP application answered. A new role's key is random in both builds;
// the harness compares its shape. Roles the recorder made get the ids it gave them: the
// role sequence is put back before each is made.

func Test_v1_organizations_roles_store_update_and_destroy(t *testing.T) {
	client := tests.New(t)
	// Where the recorded answers stood: Vik leads roles in Acme.
	exec(t, client, `insert into public.roles (organization_id, name, display_name, is_default, guard_name, created_at, updated_at)
		select id, 'custom-role-lead', 'Role Lead', false, 'web', now(), now() from public.organizations where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.role_has_permissions (role_id, permission_id)
		select role.id, permission.id from public.roles role, public.permissions permission
		where role.name = 'custom-role-lead' and permission.guard_name = 'web'
		  and permission.name in ('Organization.view', 'Device.view', 'Role.view-any', 'Role.create', 'Role.update', 'Role.delete')`)
	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select role.id, 'App\Domain\Shared\Models\User', person.id, role.organization_id
		from public.roles role, public.users person where role.name = 'custom-role-lead' and person.email = 'viewer@example.test'`)
	made := func(name string) {
		t.Helper()
		// The application's role may not move a sequence: its owner does, outside the
		// test's transaction (a sequence ignores transactions anyway).
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, tests.AdminURL(t))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, `select setval('public.roles_id_seq', $1)`, recordedRoleID(t, name)-1); err != nil {
			t.Fatal(err)
		}
	}

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, name := range []string{"role.store.guest", "role.update.guest", "role.destroy.guest"} {
		guest.Replay(name)
	}

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("role.login.admin.csrf-cookie")
	admin.Replay("role.login.admin")
	for _, name := range []string{
		"role.store.check.empty", "role.store.check.types", "role.store.check.blank", "role.store.check.long",
		"role.store.unknown-permission", "role.store.platform-permission", "role.store.taken",
	} {
		admin.Replay(name)
	}
	made("role.store")
	admin.Replay("role.store")
	made("role.store.none")
	admin.Replay("role.store.none")
	for _, name := range []string{
		"role.store.other", "role.store.unknown", "role.update", "role.update.same", "role.update.taken", "role.update.check",
		"role.update.administrator", "role.update.foreign", "role.update.unknown-role", "role.update.not-a-number", "role.update.other",
		"role.destroy.default",
	} {
		admin.Replay(name)
	}
	viewers := recordedRoleID(t, "role.store")
	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select ?, 'App\Domain\Shared\Models\User', person.id, organization.id
		from public.users person, public.organizations organization where person.email = 'twostep@example.test' and organization.slug = 'acme-manufacturing'`, viewers)
	admin.Replay("role.destroy.held")
	exec(t, client, `delete from public.model_has_roles where role_id = ?`, viewers)
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, invited_by_user_id, expires_at, grants_super_admin, created_at, updated_at)
		select gen_random_uuid(), organization.id, 'invited@example.test', json_build_array(member.id, ?::bigint), encode(sha256('role-invitation'), 'hex'), person.id,
			'2099-01-01 00:00:00', false, '2026-01-10 09:00:00', '2026-01-10 09:00:00'
		from public.organizations organization join public.roles member on member.organization_id = organization.id and member.name = 'member', public.users person
		where organization.slug = 'acme-manufacturing' and person.email = 'admin@example.test'`, viewers)
	admin.Replay("role.destroy.invited")
	exec(t, client, `update public.organization_invitations set revoked_at = '2026-01-10 09:00:00' where email = 'invited@example.test'`)
	for _, name := range []string{"role.destroy", "role.destroy.again", "role.destroy.foreign"} {
		admin.Replay(name)
	}
	organizationEffects(t, client, "role.admin.effects")

	lead := tests.NewBrowser(t, client.Client)
	lead.Replay("role.login.lead.csrf-cookie")
	lead.Replay("role.login.lead")
	lead.Replay("role.store.lead.escalate")
	made("role.store.lead")
	for _, name := range []string{"role.store.lead", "role.update.lead.above", "role.update.lead.escalate", "role.destroy.lead.above", "role.destroy.lead.empty", "role.destroy.lead"} {
		lead.Replay(name)
	}
	nobody := tests.NewBrowser(t, client.Client)
	nobody.Replay("role.login.nobody.csrf-cookie")
	nobody.Replay("role.login.nobody")
	for _, name := range []string{"role.store.no-role", "role.store.no-role.invalid", "role.destroy.no-role"} {
		nobody.Replay(name)
	}

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("role.login.manager.csrf-cookie")
	manager.Replay("role.login.manager")
	tests.Matches(t, "role.login.manager.two-step", manager.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	made("role.store.manager")
	for _, name := range []string{"role.store.manager", "role.update.manager", "role.destroy.manager"} {
		manager.Replay(name)
	}
	organizationEffects(t, client, "role.effects")
}

// recordedRoleID is the id of the role the PHP application made in the example.
func recordedRoleID(t *testing.T, name string) int64 {
	t.Helper()
	var made struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &made); err != nil {
		t.Fatal(err)
	}

	return made.Data.ID
}

// A member given the role while it is being deleted keeps it: the deletion waits for the
// organization, as every change to its members does, and only then looks who holds it.
func Test_v1_organizations_roles_destroy_WaitsForAMemberBeingGivenTheRole(t *testing.T) {
	deletion := newRoleDeletion(t)
	deletion.meanwhile(`select id from public.organizations where id = 1 for update`)
	deletion.meanwhile(`insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select $1, 'App\Domain\Shared\Models\User', id, 1 from public.users where email = 'viewer@example.test'`, deletion.role)
	answered := deletion.send()
	deletion.commit()
	if res := <-answered; res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, "Remove this role from members before deleting it.") {
		t.Errorf("deleting a role just given to a member answered %d %s", res.Status, res.Body)
	}
	if held := value[int](t, deletion.client, `select count(*) from public.model_has_roles where role_id = ?`, deletion.role); held != 1 {
		t.Error("the member lost the role")
	}
}

// Somebody shares a dashboard with a role while it is deleted. Each holds what the other
// waits for, so PostgreSQL ends the deletion, which starts again.
func Test_v1_organizations_roles_destroy_OutlivesADashboardBeingSharedWithTheRole(t *testing.T) {
	deletion := newRoleDeletion(t)
	deletion.meanwhile(`insert into public.dashboard_shares (dashboard_id, role_id, level, created_at, updated_at)
		select min(id), $1, 'view', now(), now() from public.dashboards where organization_id = 1`, deletion.role)
	answered := deletion.send()
	deletion.meanwhile(`insert into public.activity_log (log_name, description, event, organization_id, properties, created_at, updated_at)
		values ('audit', 'dashboard.shared', 'dashboard.shared', 1, '{}', now(), now())`)
	deletion.commit()
	if res := <-answered; res.Status != http.StatusNoContent {
		t.Errorf("deleting a role a dashboard was just shared with answered %d %s", res.Status, res.Body)
	}
	if left := value[int](t, deletion.client, `select count(*) from public.roles where id = ?`, deletion.role); left != 0 {
		t.Error("the role is still there")
	}
}

// roleDeletion deletes a role while somebody else's transaction is open.
type roleDeletion struct {
	t       *testing.T
	client  *laraveltest.Client
	browser *tests.Browser
	role    int64
	other   pgx.Tx
	watcher *pgx.Conn
}

func newRoleDeletion(t *testing.T) *roleDeletion {
	t.Helper()
	client, owner := tests.NewCommitted(t, nil)
	d := &roleDeletion{t: t, client: client, browser: tests.NewBrowser(t, client.Client)}
	d.role = value[int64](t, client, `insert into public.roles (name, display_name, guard_name, organization_id, created_at, updated_at) values ('night-shift', 'Night shift', 'web', 1, now(), now()) returning id`)
	d.browser.SignIn("admin@example.test")
	connect := func() *pgx.Conn {
		conn, err := pgx.Connect(context.Background(), owner)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(context.Background()) })

		return conn
	}
	d.watcher = connect()
	var err error
	if d.other, err = connect().Begin(context.Background()); err != nil {
		t.Fatal(err)
	}

	return d
}

// meanwhile is a statement of the other transaction.
func (d *roleDeletion) meanwhile(statement string, args ...any) {
	d.t.Helper()
	if _, err := d.other.Exec(context.Background(), statement, args...); err != nil {
		d.t.Fatal(err)
	}
}

func (d *roleDeletion) commit() {
	d.t.Helper()
	if err := d.other.Commit(context.Background()); err != nil {
		d.t.Fatal(err)
	}
}

// send asks for the deletion, and returns once it waits for the other transaction.
func (d *roleDeletion) send() <-chan *webtest.Response {
	d.t.Helper()
	answered := make(chan *webtest.Response, 1)
	go func() {
		answered <- d.browser.Send(http.MethodDelete, acmeManagedPath+"/roles/"+strconv.FormatInt(d.role, 10), nil, nil)
	}()
	for tries, waiting := 0, 0; waiting == 0; tries++ {
		if err := d.watcher.QueryRow(context.Background(), `select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			d.t.Fatal(err)
		}
		if tries == 500 {
			d.t.Fatal("the deletion never waited")
		}
		time.Sleep(10 * time.Millisecond)
	}

	return answered
}
