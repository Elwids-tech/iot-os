package feature_test

import (
	"testing"

	"app/domain/audit"
	"app/support/php"
	"app/tests"
)

// The activity log writer (spec 041, T048). Each row is what the PHP application's
// ActivityLog::record wrote for the same call, read from a scratch copy of the
// template database on 2026-12-06 (ids and times aside).
func TestTheActivityLogIsWrittenAsThePHPApplicationWritesIt(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	one, organization, stranger := int64(1), int64(1), int64(99999)
	impersonator := int64(2)

	entries := []audit.Entry{
		{Action: "person.recovery_code_used", Actor: &one,
			Subject: &audit.Subject{Type: php.User, ID: 1, Name: "  Asha Admin\n"}, Details: map[string]any{"remaining": 7}},
		{Action: "probe.empty"},
		{Action: "probe.org", Organization: &organization, Actor: &stranger,
			SubjectUUID: "11111111-2222-3333-4444-555555555555",
			Details:     map[string]any{"a": map[string]any{"token": "x", "b": 1.5, "c": nil}, "client_secret": "y", "list": []any{1, "two"}},
			Changed:     map[string]any{"name": "n"}, Old: map[string]any{"name": "m"}},
		// Impersonation adds who was acting; never for the server.
		{Action: "probe.impersonated", Actor: &one, ImpersonatedBy: &impersonator},
		{Action: "probe.server", ImpersonatedBy: &impersonator},
	}
	want := []string{
		`{"log_name":"audit","description":"person.recovery_code_used","subject_type":"App\\Domain\\Shared\\Models\\User","subject_id":1,"subject_uuid":null,"subject_name":"Asha Admin","event":"person.recovery_code_used","causer_type":"App\\Domain\\Shared\\Models\\User","causer_id":1,"organization_id":null,"attribute_changes":null,"properties":{"remaining": 7}}`,
		`{"log_name":"audit","description":"probe.empty","subject_type":null,"subject_id":null,"subject_uuid":null,"subject_name":null,"event":"probe.empty","causer_type":null,"causer_id":null,"organization_id":null,"attribute_changes":null,"properties":[]}`,
		`{"log_name":"audit","description":"probe.org","subject_type":null,"subject_id":null,"subject_uuid":"11111111-2222-3333-4444-555555555555","subject_name":null,"event":"probe.org","causer_type":"App\\Domain\\Shared\\Models\\User","causer_id":99999,"organization_id":1,"attribute_changes":{"old": {"name": "m"}, "attributes": {"name": "n"}},"properties":{"a": {"b": 1.5, "c": null}, "list": [1, "two"]}}`,
		`{"log_name":"audit","description":"probe.impersonated","subject_type":null,"subject_id":null,"subject_uuid":null,"subject_name":null,"event":"probe.impersonated","causer_type":"App\\Domain\\Shared\\Models\\User","causer_id":1,"organization_id":null,"attribute_changes":null,"properties":{"impersonated_by": 2}}`,
		`{"log_name":"audit","description":"probe.server","subject_type":null,"subject_id":null,"subject_uuid":null,"subject_name":null,"event":"probe.server","causer_type":null,"causer_id":null,"organization_id":null,"attribute_changes":null,"properties":[]}`,
	}

	for i, entry := range entries {
		if err := audit.Record(ctx, entry); err != nil {
			t.Fatal(err)
		}
		same := value[bool](t, client, `select (to_jsonb(a) - 'id' - 'created_at' - 'updated_at') = ?::jsonb
			and a.created_at = a.updated_at and a.created_at = date_trunc('second', a.created_at)
			from public.activity_log a where event = ? order by id desc limit 1`, want[i], entry.Action)
		if !same {
			got := value[string](t, client, `select (to_jsonb(a) - 'id')::text from public.activity_log a where event = ? order by id desc limit 1`, entry.Action)
			t.Errorf("%s is written as\n%s\nnot\n%s", entry.Action, got, want[i])
		}
	}
}
