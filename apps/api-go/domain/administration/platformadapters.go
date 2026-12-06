package administration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/conformance"
	"app/support/php"
	"app/support/settings"
)

// BuildingWritesRedeploy names what this build does not do yet: redeploying an
// organization's connections when its building writes switch changes (spec 041).
const BuildingWritesRedeploy = "building writes redeploy"

// buildingWritesAnswer is the switch as the platform's page shows it.
func buildingWritesAnswer(r *web.Request, enabled bool) *web.Response {
	return web.JSON(map[string]any{"data": map[string]bool{"enabled": enabled, "deployment_enabled": settings.From(r).BuildingWrites}})
}

// PlatformBuildingWrites is whether an organization may write to its buildings' servers
// (`v1.admin.organizations.building-writes.show`).
func PlatformBuildingWrites(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	enabled, err := db.SelectOne[bool](r, `select coalesce(building_writes_enabled, false) from public.organizations where id = ?`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}

	return buildingWritesAnswer(r, enabled)
}

// UpdatePlatformBuildingWrites turns an organization's building writes on or off
// (`v1.admin.organizations.building-writes.update`). A change that would redeploy the
// organization's connections with a write sign-in is refused by name, untouched.
func UpdatePlatformBuildingWrites(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user, _, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	value := authentication.Fields(r)["enabled"]
	enabled, isBoolean := phpBoolean(value)
	switch {
	case !authentication.Filled(value):
		return api.Refused("enabled", "The enabled field is required.")
	case !isBoolean:
		return api.Refused("enabled", "The enabled field must be true or false.")
	}
	current, err := db.SelectOne[bool](r, `select coalesce(building_writes_enabled, false) from public.organizations where id = ?`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	if current != enabled {
		writers, err := db.SelectOne[bool](r, `select exists (select 1 from public.adapter_connections
			where organization_id = ? and write_identity is not null)`, organization.ID)
		if err != nil {
			return web.Fail(err)
		}
		if writers {
			return conformance.Refuse(BuildingWritesRedeploy, conformance.NotPorted)
		}
		action := "organization.building_writes_turned_off"
		if enabled {
			action = "organization.building_writes_turned_on"
		}
		err = db.Transaction(r, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, `update public.organizations set building_writes_enabled = ?, updated_at = ? where id = ?`,
				enabled, date.Now(ctx).UTC().Truncate(time.Second), organization.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{
				Action: action, Organization: &organization.ID, Actor: &user.ID,
				Subject: &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name},
			})
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return buildingWritesAnswer(r, enabled)
}

// PlatformPrivateRanges are the private address ranges an organization's adapters may
// reach (`v1.admin.organizations.adapter-private-ranges.show`).
func PlatformPrivateRanges(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	stored, err := db.Select[*string](r, `select private_ranges::text from public.device_adapter_tenants where organization_id = ? order by id limit 1`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	ranges := json.RawMessage(`[]`)
	if len(stored) > 0 && stored[0] != nil && *stored[0] != "null" {
		ranges = json.RawMessage(*stored[0])
	}

	return web.JSON(map[string]any{"data": map[string]any{"private_ranges": ranges}})
}

// StreamSession is an integration application's open stream, as the platform sees it.
type StreamSession struct {
	ID           int64             `json:"id"`
	Application  BillingAccountRef `json:"application"`
	OpenedAt     string            `json:"opened_at"`
	LastSeenAt   string            `json:"last_seen_at"`
	DeviceCount  int               `json:"device_count"`
	LastPosition *string           `json:"last_position"`
}

// streamOpenWindow is StreamSessions::OPEN_WINDOW_SECONDS: a stream not heard from for
// longer is no longer open.
const streamOpenWindow = 90 * time.Second

// PlatformIntegrationStreams lists an organization's open integration streams, oldest
// first (`v1.admin.organizations.integration-streams.index`).
func PlatformIntegrationStreams(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	rows, err := db.Select[struct {
		ID              int64
		ApplicationUUID string
		ApplicationName string
		OpenedAt        time.Time
		LastSeenAt      time.Time
		DeviceCount     int
		LastPosition    *string
	}](r, `select stream.id, application.uuid::text as application_uuid, application.name as application_name,
			stream.opened_at, stream.last_seen_at, stream.device_count, stream.last_position
		from public.integration_stream_sessions stream
		join public.integration_applications application on application.id = stream.integration_application_id
		where stream.organization_id = ? and stream.closed_at is null and stream.last_seen_at > ?
		order by stream.opened_at, stream.id`, organization.ID, date.Now(r).UTC().Add(-streamOpenWindow))
	if err != nil {
		return web.Fail(err)
	}
	sessions := make([]StreamSession, len(rows))
	for i, row := range rows {
		sessions[i] = StreamSession{ID: row.ID, Application: BillingAccountRef{UUID: row.ApplicationUUID, Name: row.ApplicationName},
			OpenedAt: row.OpenedAt.UTC().Format("2006-01-02T15:04:05.000000Z"), LastSeenAt: row.LastSeenAt.UTC().Format("2006-01-02T15:04:05.000000Z"),
			DeviceCount: row.DeviceCount, LastPosition: row.LastPosition}
	}

	return web.JSON(map[string]any{"data": sessions})
}

// neverReachable is Connections::NEVER: addresses no organization's connections may
// reach, whatever the platform's own networks are. IPv4-mapped addresses are among
// them, so a range is written in its own family.
var neverReachable = []string{"0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "100.100.100.200/32", "224.0.0.0/3",
	"::/128", "::1/128", "::ffff:0:0/96", "fe80::/10", "fd00:ec2::254/128", "ff00::/8"}

// UpdatePlatformPrivateRanges sets the private address ranges an organization's OPC UA
// connections may reach (`v1.admin.organizations.adapter-private-ranges.update`). The
// organization's adapter tenant is made for the first ranges it gets.
func UpdatePlatformPrivateRanges(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user, _, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	asked, invalid := privateRangesOf(r)
	if invalid != nil {
		return invalid.Response()
	}
	ranges, refused := checkRanges(r, asked)
	if refused != nil {
		return refused
	}
	answer := web.JSON(map[string]any{"data": map[string]any{"private_ranges": ranges}})
	var full bool
	err := db.Transaction(r, func(ctx context.Context) error {
		tenants, err := db.Select[struct {
			UUID          string
			PrivateRanges *string
		}](ctx, `select uuid::text as uuid, private_ranges::text as private_ranges from public.device_adapter_tenants
			where organization_id = ? limit 1`, organization.ID)
		if err != nil {
			return err
		}
		if len(tenants) == 0 && len(ranges) == 0 {
			return nil
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if len(tenants) == 0 {
			created, made, err := createTenant(ctx, organization.ID, now)
			if err != nil || !made {
				full = !made
				return err
			}
			tenants = append(tenants, created)
		}
		tenant := tenants[0]
		before := []string{}
		if tenant.PrivateRanges != nil {
			_ = json.Unmarshal([]byte(*tenant.PrivateRanges), &before)
			if before == nil {
				before = []string{}
			}
		}
		if slices.Equal(before, ranges) && tenant.PrivateRanges != nil {
			return nil
		}
		if _, err := db.Exec(ctx, `update public.device_adapter_tenants set private_ranges = ?::json, updated_at = ? where uuid = ?::uuid`,
			phpListJSON(ranges), now, tenant.UUID); err != nil {
			return err
		}
		if slices.Equal(before, ranges) {
			return nil
		}

		return audit.Record(ctx, audit.Entry{
			Action: "device.adapter_tenant.private_ranges_changed", Organization: &organization.ID, Actor: &user.ID,
			SubjectUUID: tenant.UUID, Details: map[string]any{"before": before, "after": ranges},
		})
	})
	if err != nil {
		return web.Fail(err)
	}
	if full {
		return api.Message(http.StatusServiceUnavailable, "Tenant MQTT endpoint capacity reached.")
	}

	return answer
}

// createTenant is AdapterService::tenant: the organization's adapter tenant on the next
// free port, made while every organization is locked so two never take the same port.
func createTenant(ctx context.Context, organization int64, now time.Time) (struct {
	UUID          string
	PrivateRanges *string
}, bool, error) {
	var created struct {
		UUID          string
		PrivateRanges *string
	}
	if _, err := db.Exec(ctx, `select id from public.organizations order by id for update`); err != nil {
		return created, false, err
	}
	deployment := settings.From(ctx)
	highest, err := db.SelectOne[*int](ctx, `select max(listen_port) from public.device_adapter_tenants`)
	if err != nil {
		return created, false, err
	}
	port := deployment.AdapterPortBase
	if highest != nil {
		port = max(port, *highest+1)
	}
	if port > deployment.AdapterPortLimit {
		return created, false, nil
	}
	token, err := authentication.RandomString(64)
	if err != nil {
		return created, false, err
	}
	password, err := authentication.RandomString(64)
	if err != nil {
		return created, false, err
	}
	sealedToken, err := crypt.EncryptString(ctx, token)
	if err != nil {
		return created, false, err
	}
	sealedPassword, err := crypt.EncryptString(ctx, password)
	if err != nil {
		return created, false, err
	}
	uuid, err := db.SelectOne[string](ctx, `insert into public.device_adapter_tenants
		(uuid, organization_id, listen_port, runtime_token, ingress_admin_password, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) returning uuid::text`, organization, port, sealedToken, sealedPassword, now, now)
	created.UUID = uuid

	return created, err == nil, err
}

// privateRangesOf validates `private_ranges` as the controller does: present, an array
// of at most 64, each a string of at most 64 characters.
func privateRangesOf(r *web.Request) ([]string, *api.Invalid) {
	listed, present := authentication.Fields(r)["private_ranges"]
	invalid := &api.Invalid{}
	ranges := []string{}
	item := func(field string, value any) {
		text, isText := value.(string)
		switch {
		case value == nil:
			invalid.Add(field, "The "+field+" field is required.")
		case !isText:
			invalid.Add(field, "The "+field+" field must be a string.")
		case utf8.RuneCountInString(text) > 64:
			invalid.Add(field, "The "+field+" field must not be greater than 64 characters.")
		default:
			ranges = append(ranges, text)
		}
	}
	tooMany := func(count int) {
		if count > 64 {
			invalid.Add("private_ranges", "The private ranges field must not have more than 64 items.")
		}
	}
	switch list := listed.(type) {
	case []any:
		tooMany(len(list))
		for i, value := range list {
			item("private_ranges."+strconv.Itoa(i), deepTrimmed(value))
		}
	case map[string]any:
		tooMany(len(list))
		for _, key := range sortedKeys(list) {
			item("private_ranges."+key, deepTrimmed(list[key]))
		}
	default:
		if !present {
			invalid.Add("private_ranges", "The private ranges field must be present.")
		} else {
			invalid.Add("private_ranges", "The private ranges field must be an array.")
		}
	}
	if invalid.Any() {
		return nil, invalid
	}

	return ranges, nil
}

// checkRanges is Connections::checkRanges: each a network range that reaches nothing
// an organization may never reach, without repeats.
func checkRanges(ctx context.Context, ranges []string) ([]string, *web.Response) {
	never := append(slices.Clone(neverReachable), settings.From(ctx).PlatformRanges...)
	checked := []string{}
	for _, text := range ranges {
		text = phpTrim(text)
		if _, _, parsed := parseRange(text); !parsed {
			return nil, api.Message(http.StatusUnprocessableEntity, text+" is not a network range such as 10.20.0.0/16.")
		}
		for _, other := range never {
			if rangesOverlap(text, other) {
				return nil, api.Message(http.StatusUnprocessableEntity, text+" includes "+other+", which an organization can never reach.")
			}
		}
		if !slices.Contains(checked, text) {
			checked = append(checked, text)
		}
	}

	return checked, nil
}

// parseRange reads an address and prefix length as `inet_pton` does: no zone, and no
// prefix means the whole address.
func parseRange(text string) ([]byte, int, bool) {
	parts := strings.Split(text, "/")
	address, err := netip.ParseAddr(parts[0])
	if err != nil || address.Zone() != "" || len(parts) > 2 {
		return nil, 0, false
	}
	bytes := address.AsSlice()
	most := len(bytes) * 8
	bits := most
	if len(parts) == 2 {
		bits = -1
		if parts[1] != "" && strings.Trim(parts[1], "0123456789") == "" {
			if n, err := strconv.Atoi(parts[1]); err == nil {
				bits = n
			} else {
				bits = most + 1
			}
		}
	}
	if bits < 0 || bits > most {
		return nil, 0, false
	}

	return bytes, bits, true
}

// rangesOverlap reports whether two ranges of one family share an address.
func rangesOverlap(a, b string) bool {
	x, xBits, okX := parseRange(a)
	y, yBits, okY := parseRange(b)
	if !okX || !okY || len(x) != len(y) {
		return false
	}
	for i := range min(xBits, yBits) {
		mask := byte(0x80 >> (i % 8))
		if x[i/8]&mask != y[i/8]&mask {
			return false
		}
	}

	return true
}

// phpListJSON is `json_encode` of a list of strings: `/` escaped as PHP writes it.
func phpListJSON(values []string) string {
	encoded, _ := json.Marshal(values)

	return strings.ReplaceAll(string(encoded), "/", `\/`)
}
