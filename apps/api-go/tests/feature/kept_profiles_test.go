package feature_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/domain/profiles"
	"app/tests"
)

// Rules of device profiles the recorded calls do not reach: a version copied into another
// organization is the same definition under its own parameter UUIDs, archiving counts the
// devices that still use a profile, and the gateway health profile belongs to whoever
// edited it.

// fixtureVersion publishes a canonical definition of contracts/definitions as it is
// stored, and answers its artifact and definition.
func fixtureVersion(t *testing.T, client *laraveltest.Client, organization, name string) (artifact int64, definition string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("../../../../contracts/definitions/device-profiles", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, `insert into public.device_profiles (uuid, organization_id, code, name, category, status, revision, draft_revision, created_at, updated_at)
		select (d #>> '{profile,uuid}')::uuid, o.id, d #>> '{profile,code}', d #>> '{profile,name}', d #>> '{profile,category}', 'published', 1, 1, now(), now()
			from public.organizations o, (select ?::jsonb as d) f where o.slug = ? on conflict do nothing`, string(content), organization)
	exec(t, client, `insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition, definition_hash, status, compiled_at)
		select gen_random_uuid(), p.id, (d #>> '{profile,revision}')::int, d, md5(d::text) || md5(d::text), 'active', now()
			from public.device_profiles p, (select ?::jsonb as d) f where p.uuid = (d #>> '{profile,uuid}')::uuid`, string(content))

	return value[int64](t, client, `select max(id) from public.device_profile_artifacts`), string(content)
}

// copyInto copies a version for the organization's administrator.
func copyInto(t *testing.T, client *laraveltest.Client, artifact int64, organization string) *profiles.Copy {
	t.Helper()
	copied, err := profiles.CopyInto(client.Context(), artifact, value[int64](t, client, `select id from public.organizations where slug = ?`, organization),
		value[int64](t, client, `select id from public.users where email = 'admin@example.test'`))
	if err != nil {
		t.Fatal(err)
	}

	return copied
}

func Test_profile_copy_keeps_the_definition_under_its_own_parameters(t *testing.T) {
	for _, name := range []string{"gps-tracker.v1", "rgb-light.v1", "rgb-light.v2", "three-phase-energy-meter.v1", "waveshare-audio.v1"} {
		t.Run(name, func(t *testing.T) {
			client := tests.New(t)
			artifact, definition := fixtureVersion(t, client, "acme-manufacturing", name)
			copied := copyInto(t, client, artifact, "beacon-labs")

			var source struct{ Parameters []struct{ UUID string } }
			if err := json.Unmarshal([]byte(definition), &source); err != nil {
				t.Fatal(err)
			}
			if len(copied.ParameterMap) != len(source.Parameters) {
				t.Fatalf("%d parameters are mapped, not %d", len(copied.ParameterMap), len(source.Parameters))
			}
			for _, parameter := range source.Parameters {
				own := copied.ParameterMap[parameter.UUID]
				if own == "" || copied.ParameterMap[own] != "" {
					t.Errorf("parameter %s is mapped to %q", parameter.UUID, own)
				}
				definition = strings.ReplaceAll(definition, parameter.UUID, own)
			}
			got := canonical(t, value[string](t, client, `select definition::text from public.device_profile_artifacts where id = ?`, copied.TargetArtifactID))
			for part, want := range canonical(t, definition) {
				if !reflect.DeepEqual(got[part], want) {
					t.Errorf("the copy's %s is\n%v\nnot\n%v", part, got[part], want)
				}
			}
			if in := value[string](t, client, `select o.slug from public.organizations o join public.device_profiles p on p.organization_id = o.id
				join public.device_profile_artifacts a on a.device_profile_id = p.id where a.id = ?`, copied.TargetArtifactID); in != "beacon-labs" {
				t.Errorf("the copy is in %s", in)
			}
		})
	}
}

// canonical is a definition without what each profile and version has of its own, and
// without where the fixtures are older than what is published now: their schema version,
// their alarm templates, and no conversion where a parameter has none.
func canonical(t *testing.T, definition string) map[string]any {
	t.Helper()
	var read map[string]any
	if err := json.Unmarshal([]byte(definition), &read); err != nil {
		t.Fatal(err)
	}
	header := object(t, read["profile"])
	delete(header, "uuid")
	delete(header, "revision")
	delete(read, "alarm_templates")
	delete(read, "schema_version")
	for _, each := range list(t, read["parameters"]) {
		if parameter := object(t, each); parameter["ingress_conversion"] == nil {
			delete(parameter, "ingress_conversion")
		}
	}

	return read
}

// The readings of a moved device are found through the parameter map, so a version is
// copied once and later versions keep the parameters of the first.
func Test_profile_copies_of_later_versions_keep_the_parameters(t *testing.T) {
	client := tests.New(t)
	first, _ := fixtureVersion(t, client, "acme-manufacturing", "rgb-light.v1")
	copied := copyInto(t, client, first, "beacon-labs")
	if again := copyInto(t, client, first, "beacon-labs"); !reflect.DeepEqual(again, copied) {
		t.Errorf("copied again: %+v, not %+v", again, copied)
	}

	second, _ := fixtureVersion(t, client, "acme-manufacturing", "rgb-light.v2")
	later := copyInto(t, client, second, "beacon-labs")
	for source, own := range later.ParameterMap {
		if before, known := copied.ParameterMap[source]; known && before != own {
			t.Errorf("parameter %s is now %s, it was %s", source, own, before)
		}
	}
	left := value[string](t, client, `select count(distinct p.id) || ' ' || string_agg(a.revision::text, ',' order by a.revision) from public.device_profiles p
		join public.device_profile_artifacts a on a.device_profile_id = p.id join public.organizations o on o.id = p.organization_id
		where o.slug = 'beacon-labs' and p.code = 'rgb-light'`)
	if left != "1 1,2" {
		t.Errorf("profiles and versions in the target: %s", left)
	}
}

func Test_profile_copy_takes_a_free_code_and_leaves_other_organizations_alone(t *testing.T) {
	client := tests.New(t)
	artifact, _ := fixtureVersion(t, client, "acme-manufacturing", "gps-tracker.v1")
	exec(t, client, `insert into public.device_profiles (uuid, organization_id, code, name, status, revision, draft_revision, created_at, updated_at)
		select gen_random_uuid(), id, 'gps-tracker', 'Their tracker', 'published', 1, 1, now(), now() from public.organizations where slug in ('beacon-labs', 'vault-works')`)
	copyInto(t, client, artifact, "beacon-labs")
	copyInto(t, client, artifact, "zenith-depot")
	codes := value[string](t, client, `select string_agg(o.slug || ' ' || p.code || ' ' || p.name, ', ' order by o.slug, p.code) from public.device_profiles p
		join public.organizations o on o.id = p.organization_id where p.code like 'gps-tracker%'`)
	if codes != "acme-manufacturing gps-tracker GPS Tracker, beacon-labs gps-tracker Their tracker, beacon-labs gps-tracker-2 GPS Tracker, vault-works gps-tracker Their tracker, zenith-depot gps-tracker GPS Tracker" {
		t.Errorf("the trackers are: %s", codes)
	}
}

// Only devices still in use hold a profile: an archived one does not, a draft on the
// profile does.
func Test_profile_archive_counts_the_devices_in_use(t *testing.T) {
	const (
		profile    = "/device-profiles/00000000-0000-4000-8000-0000000bc003/archive"
		configured = "00000000-0000-4000-8000-0000000bc081"
		drafted    = "00000000-0000-4000-8000-0000000bc082"
	)
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-writes.setup"))
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	url := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + profile
	archive := func(want int, message string) {
		t.Helper()
		if res := asha.Send(http.MethodPost, url, map[string]any{"draft_revision": 1}, nil); res.Status != want || !strings.Contains(res.Body, message) {
			t.Errorf("archiving: %d %s", res.Status, res.Body)
		}
	}
	exec(t, client, `update public.devices set lifecycle = 'archived' where uuid = '`+configured+`'`)
	archive(http.StatusUnprocessableEntity, "This profile is still used by 1 device.")
	exec(t, client, `update public.devices set lifecycle = 'active' where uuid = '`+configured+`'`)
	exec(t, client, `update public.devices set lifecycle = 'archived' where uuid = '`+drafted+`'`)
	archive(http.StatusUnprocessableEntity, "This profile is still used by 1 device.")
	exec(t, client, `update public.devices set lifecycle = 'archived' where uuid = '`+configured+`'`)
	archive(http.StatusOK, `"status":"archived"`)
}

// gatewayHealth asks for an organization's gateway health profile.
func gatewayHealth(t *testing.T, client *laraveltest.Client, browser *tests.Browser, organization string, want int) (answer struct {
	ProfileUUID  string  `json:"profile_uuid"`
	ArtifactUUID *string `json:"artifact_uuid"`
	Created      bool
}) {
	t.Helper()
	res := browser.Send(http.MethodPost, "/api/v1/organizations/"+value[string](t, client, `select uuid::text from public.organizations where slug = ?`, organization)+"/device-profiles/gateway-health", nil, nil)
	if res.Status != want {
		t.Fatalf("the gateway health profile: %d %s", res.Status, res.Body)
	}
	var body struct{ Data json.RawMessage }
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if want < 300 {
		if err := json.Unmarshal(body.Data, &answer); err != nil {
			t.Fatal(err)
		}
	}

	return answer
}

func Test_profile_gateway_health_is_left_as_edited(t *testing.T) {
	client := tests.New(t)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	first := gatewayHealth(t, client, asha, "acme-manufacturing", http.StatusCreated)
	exec(t, client, `update public.device_profiles set name = 'Our gateway health', status = 'draft', draft_revision = 2 where uuid = ?`, first.ProfileUUID)
	exec(t, client, `update public.profile_parameters set label = 'Broker reconnects' where key = 'reconnects' and device_profile_id = (select id from public.device_profiles where uuid = ?)`, first.ProfileUUID)

	second := gatewayHealth(t, client, asha, "acme-manufacturing", http.StatusOK)
	if second.Created || second.ProfileUUID != first.ProfileUUID || second.ArtifactUUID == nil || *second.ArtifactUUID != *first.ArtifactUUID {
		t.Errorf("answered %+v, first %+v", second, first)
	}
	if left := value[string](t, client, `select p.name || ', ' || q.label || ', ' || (select count(*) from public.device_profiles where code = 'gateway-health')
		from public.device_profiles p join public.profile_parameters q on q.device_profile_id = p.id and q.key = 'reconnects' where p.uuid = ?`, first.ProfileUUID); left != "Our gateway health, Broker reconnects, 1" {
		t.Errorf("the profile is left: %s", left)
	}
}

func Test_profile_gateway_health_of_an_unpublished_draft_has_no_version(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "profile-gateway.setup"))
	exec(t, client, `update public.device_profiles set deleted_at = null where id = 986001`)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	if got := gatewayHealth(t, client, asha, "acme-manufacturing", http.StatusOK); got.Created || got.ArtifactUUID != nil || got.ProfileUUID != "00000000-0000-4000-8000-0000000b9001" {
		t.Errorf("answered %+v", got)
	}
}

// Making it publishes a version, so creating profiles is not enough; and each
// organization has its own.
func Test_profile_gateway_health_needs_publish_and_is_each_organizations_own(t *testing.T) {
	client := tests.New(t)
	grant := func(role, organization, permission string) {
		exec(t, client, `insert into public.role_has_permissions (permission_id, role_id)
			select p.id, r.id from public.permissions p, public.roles r join public.organizations o on o.id = r.organization_id
			where p.name = ? and p.guard_name = r.guard_name and r.name = ? and o.slug = ? on conflict do nothing`, permission, role, organization)
	}
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	acme := gatewayHealth(t, client, asha, "acme-manufacturing", http.StatusCreated)

	// Asha moderates Harbour Shop.
	grant("moderator", "harbour-shop", "DeviceProfile.create")
	gatewayHealth(t, client, asha, "harbour-shop", http.StatusForbidden)
	if made := value[int64](t, client, `select count(*) from public.device_profiles where code = 'gateway-health'`); made != 1 {
		t.Errorf("%d profiles", made)
	}
	grant("moderator", "harbour-shop", "DeviceProfile.publish")
	if harbour := gatewayHealth(t, client, asha, "harbour-shop", http.StatusCreated); harbour.ProfileUUID == acme.ProfileUUID {
		t.Error("Harbour Shop was given Acme's profile")
	}
}

// Gateways report under the names of the SDK's header.
func Test_profile_gateway_health_has_the_sdks_names(t *testing.T) {
	client := tests.New(t)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	made := gatewayHealth(t, client, asha, "acme-manufacturing", http.StatusCreated)
	header, err := os.ReadFile("../../../../firmware/sdk/include/iotos/iotos_health.h")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, found := range regexp.MustCompile(`(?m)^#define IOTOS_HEALTH_[A-Z_]+ "([a-z_]+)"`).FindAllStringSubmatch(string(header), -1) {
		names = append(names, found[1])
	}
	keys := value[string](t, client, `select string_agg(q.key, ',' order by q.sort_order, q.id) from public.profile_parameters q join public.device_profiles p on p.id = q.device_profile_id where p.uuid = ?`, made.ProfileUUID)
	if len(names) != 8 || keys != strings.Join(names, ",") {
		t.Errorf("the profile has %s, the SDK %v", keys, names)
	}
}
