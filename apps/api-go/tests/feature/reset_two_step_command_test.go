package feature_test

import (
	"strings"
	"testing"

	"app/tests"
)

// auth:reset-two-step refuses as the PHP command does: no reason or too long a one is
// invalid (2), an address nobody has fails (1), and nothing changes.
func Test_auth_reset_two_step_refuses_as_PHP_does(t *testing.T) {
	client := tests.New(t)
	for _, refused := range []struct {
		line, said string
		code       int
	}{
		{"auth:reset-two-step admin@example.test", `Give a reason with --reason="…", for example how you checked their identity.`, 2},
		{`auth:reset-two-step admin@example.test --reason="   "`, `Give a reason with --reason="…", for example how you checked their identity.`, 2},
		{"auth:reset-two-step admin@example.test --reason=" + strings.Repeat("é", 501), "The reason can be at most 500 characters.", 2},
		{`auth:reset-two-step absent@example.test --reason="Checked"`, "No person has the email address absent@example.test.", 1},
	} {
		result := client.Command(refused.line).AssertExitCode(refused.code)
		if !strings.Contains(result.Stdout+result.Stderr, refused.said) {
			t.Errorf("%s: said %s%s", refused.line, result.Stdout, result.Stderr)
		}
	}
	if logged := value[int64](t, client, `select count(*) from public.activity_log where event = 'person.two_step_reset'`); logged != 0 {
		t.Errorf("%d resets logged", logged)
	}
}

// The operator's reset also ends the person's sessions on this build, which PHP's
// command cannot see.
func Test_auth_reset_two_step_ends_this_builds_sessions(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into api_go.sessions (id, user_id, payload, last_activity)
		select 'go-' || u.id, u.id, 'e30=', now() from public.users u where email in ('admin@example.test', 'viewer@example.test')`)
	client.Command(`auth:reset-two-step admin@example.test --reason="Checked by phone"`).AssertSuccessful()
	if left := value[string](t, client, `select string_agg(u.email, ',') from api_go.sessions s join public.users u on u.id = s.user_id`); left != "viewer@example.test" {
		t.Errorf("sessions left for %q", left)
	}
}
