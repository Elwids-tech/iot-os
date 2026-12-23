package adapters

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/manager"
	"app/support/php"
	"app/support/settings"
)

// What the device onboarding assistant's tools read of data sources, and the adapter
// manager calls they make (spec 020, spec 038 US5). Permissions are the caller's to
// check; every read here is held to one organization.

// Placeholders is SourceSettings::PLACEHOLDERS: the words a polling request may hold.
func Placeholders() []string { return slices.Clone(placeholders) }

// WebhooksOffered is `filled(config('adapters.webhook_public_url'))`.
func WebhooksOffered(ctx context.Context) bool { return filled(settings.From(ctx).WebhookPublicURL) }

// Published is a published device type revision with its device type's name and state.
type Published struct {
	ID             int64
	UUID           string
	ProfileID      int64
	DefinitionHash string
	Definition     string
	ProfileStatus  string
	ProfileUUID    string
	ProfileName    string
}

// DefinitionValue is the revision's definition as the `array` cast reads it.
func (p *Published) DefinitionValue() php.Value { return decoded(&p.Definition) }

// Archived is the refusal of ensureNotArchived, or nil.
func (p *Published) Archived() *web.Response {
	if p.ProfileStatus != "archived" {
		return nil
	}

	return api.Message(http.StatusUnprocessableEntity, "This profile is archived. Restore it before using it.")
}

const publishedColumns = `a.id, a.uuid::text as uuid, a.device_profile_id as profile_id, a.definition_hash, a.definition::text as definition,
	p.status as profile_status, p.uuid::text as profile_uuid, p.name as profile_name
	from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id`

// PublishedByUUID is one of the organization's device type revisions, or nil.
func PublishedByUUID(ctx context.Context, organization int64, uuid string) (*Published, error) {
	return onePublished(ctx, `a.uuid::text = ? and p.organization_id = ? and p.deleted_at is null`, strings.ToLower(uuid), organization)
}

func onePublished(ctx context.Context, where string, args ...any) (*Published, error) {
	found, err := db.Select[Published](ctx, `select `+publishedColumns+` where `+where+` limit 1`, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// Source is a data source as the assistant reads it.
type Source struct {
	Draft
	UUID, Status string
	// Live is whether a revision runs.
	Live     bool
	Artifact *Published
	row      *adapterRow
}

// SourceByID reads a data source, or nil when there is none.
func SourceByID(ctx context.Context, id int64) (*Source, error) {
	draft, err := DraftOf(ctx, id)
	if err != nil || draft == nil {
		return nil, err
	}
	a, err := adapterByID(ctx, id)
	if err != nil || a == nil {
		return nil, err
	}
	artifact, err := onePublished(ctx, `a.id = ?`, a.ArtifactID)
	if err != nil {
		return nil, err
	}

	return &Source{Draft: *draft, UUID: a.UUID, Status: a.Status, Live: a.Applied != nil, Artifact: artifact, row: a}, nil
}

// SourceByUUID reads one of the organization's data sources, or nil.
func SourceByUUID(ctx context.Context, organization int64, uuid string) (*Source, error) {
	found, err := db.Select[int64](ctx, `select id from public.device_adapters where organization_id = ? and uuid::text = ?`, organization, strings.ToLower(uuid))
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return SourceByID(ctx, found[0])
}

// Summary is AdapterDiagnostics::summary.
func (s *Source) Summary(ctx context.Context) (*php.Object, error) {
	now := nowIn(ctx)
	webhook, err := webhookSummary(ctx, s.row, now)
	if err != nil {
		return nil, err
	}
	polling, err := pollingSummary(ctx, s.row)
	if err != nil {
		return nil, err
	}
	steps, err := checklist(ctx, s.row, s.Artifact.ProfileName, webhook, polling)
	if err != nil {
		return nil, err
	}
	out := php.NewObject()
	out.Set("webhook", webhook)
	out.Set("polling", nil)
	if polling != nil {
		out.Set("polling", polling)
	}
	out.Set("source_state", sourceState(s.row, webhook, polling, now))
	out.Set("checklist", steps)

	return out, nil
}

// Counts is AdapterDiagnostics::counts.
func (s *Source) Counts(ctx context.Context) (*php.Object, error) {
	day, week, err := outcomeCounts(ctx, s.row, nowIn(ctx))
	if err != nil {
		return nil, err
	}
	out := php.NewObject()
	out.Set("24h", php.Array(day))
	out.Set("7d", php.Array(week))

	return out, nil
}

// LastRevision is the newest revision's number, last test and when it ran.
type LastRevision struct {
	Revision   int64
	TestResult php.Value
	TestedAt   *time.Time
}

// Revision is `revisions()->orderByDesc('revision')->first()`, or nil.
func (s *Source) Revision(ctx context.Context) (*LastRevision, error) {
	current, err := currentRevision(ctx, s.ID)
	if err != nil || current == nil {
		return nil, err
	}

	return &LastRevision{Revision: current.Revision, TestResult: decoded(current.TestResult), TestedAt: current.TestedAt}, nil
}

// SavedCredentials names the source's saved secrets, never their values.
func (s *Source) SavedCredentials(ctx context.Context) (php.List, error) {
	secrets, err := s.row.secrets(ctx)
	if err != nil {
		return nil, err
	}
	names := php.List{}
	for _, key := range secrets.Keys {
		if filled(secrets.Values[key]) {
			names = append(names, key)
		}
	}

	return names, nil
}

// Fetch is PollingService::fetch.
func (s *Source) Fetch(ctx context.Context) (*php.Object, *web.Response, error) {
	if s.row.sourceType() != "poll" {
		return nil, unprocessable("Fetch now is for HTTP polling sources."), nil
	}

	return fetchNow(ctx, s.row)
}

// NormalizeSource is SourceSettings::normalize.
func NormalizeSource(ctx context.Context, source php.Value) (php.Value, *web.Response) {
	fields, isArray := php.ObjectOf(source)
	if !isArray {
		fields = php.NewObject()
	}

	return sourceSettings(ctx, fields)
}

// RunDecoder is the adapter manager's run of a decoder against samples.
func RunDecoder(ctx context.Context, code string, fixtures php.List, definition php.Value) (php.Value, *web.Response, error) {
	body := php.NewObject()
	body.Set("code", code)
	body.Set("fixtures", fixtures)
	body.Set("profile", definition)

	return manager.Post(ctx, "/test", body)
}

// Server is a saved OPC UA connection, without its secrets.
type Server struct {
	UUID, Name, EndpointURL, State string
	// CertificateToReview is whether the server presented a certificate nobody accepted.
	CertificateToReview bool
	row                 connectionRow
}

func servers(rows []connectionRow) []Server {
	found := make([]Server, len(rows))
	for i, row := range rows {
		found[i] = Server{UUID: row.UUID, Name: row.Name, EndpointURL: row.EndpointURL, State: row.State, CertificateToReview: row.PendingCert != nil, row: row}
	}

	return found
}

// Servers are the organization's connections by name, at most limit of them when it is
// not 0.
func Servers(ctx context.Context, organization int64, limit int) ([]Server, error) {
	where, args := `c.organization_id = ? order by c.name, c.id`, []any{organization}
	if limit > 0 {
		where += ` limit ?`
		args = append(args, limit)
	}
	rows, err := connectionsWhere(ctx, where, args...)

	return servers(rows), err
}

// ServerByUUID is one of the organization's connections, or nil.
func ServerByUUID(ctx context.Context, organization int64, uuid string) (*Server, error) {
	rows, err := connectionsWhere(ctx, `c.organization_id = ? and c.uuid = ?::uuid limit 1`, organization, uuid)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &servers(rows)[0], nil
}

// Browse is Connections::browse: one page of the nodes under parent.
func (s *Server) Browse(ctx context.Context, parent, cursor php.Value) (php.Value, *web.Response, error) {
	extra := php.NewObject()
	extra.Set("parent", parent)
	extra.Set("cursor", cursor)

	return callConnection(ctx, &s.row, "/opcua/browse", extra)
}

// Read is Connections::read: the nodes' current values.
func (s *Server) Read(ctx context.Context, points php.List) (php.Value, *web.Response, error) {
	extra := php.NewObject()
	extra.Set("points", points)

	return callConnection(ctx, &s.row, "/opcua/read", extra)
}

// Search is Connections::search: nodes whose names hold the text, under root.
func (s *Server) Search(ctx context.Context, root, text php.Value) (php.Value, *web.Response, error) {
	extra := php.NewObject()
	extra.Set("root", root)
	extra.Set("text", text)

	return callConnection(ctx, &s.row, "/opcua/search", extra)
}

// NodeAddress is AdapterConnectionController::address.
func NodeAddress(node php.Value) (php.Value, *web.Response) { return address(node) }

// PointMapSource is PointMaps::source: an OPC UA source over a connection and a point
// map, checked for the device type; adapter is 0 for a new data source.
func PointMapSource(ctx context.Context, organization int64, connection string, pointMap php.Value, artifact *Published, adapter int64) (php.Value, *web.Response, error) {
	source := php.NewObject()
	source.Set("connection_uuid", connection)
	source.Set("point_map", pointMap)
	row := artifactRow{ID: artifact.ID, UUID: artifact.UUID, ProfileID: artifact.ProfileID, DefinitionHash: artifact.DefinitionHash,
		Definition: artifact.Definition, ProfileStatus: artifact.ProfileStatus}
	made, _, refused, err := pointMapSource(ctx, organization, source, &row, adapter)
	if refused != nil || err != nil {
		return nil, refused, err
	}

	return made, nil, nil
}

// PointCount is PointMaps::pointCount.
func PointCount(pointMap php.Value) int64 { return pointCount(pointMap) }

// Found is a data source as the assistant's search lists it.
type Found struct {
	UUID, Name, Status       string
	Source                   *string
	ProfileName, ProfileUUID string
	Live                     bool
	Devices                  int64
}

// FindSources are the organization's newest data sources whose name holds one of the
// words, or all of them without words; 50 at most.
func FindSources(ctx context.Context, organization int64, words []string) ([]Found, error) {
	where, args := namedLike("s.name", words, []any{organization})

	return db.Select[Found](ctx, `select s.uuid::text as uuid, s.name, s.status, s.source::text as source, p.name as profile_name, p.uuid::text as profile_uuid,
		s.applied_revision_uuid is not null as live,
		(select count(*) from public.device_installations i where i.ended_at is null
			and i.device_adapter_candidate_id in (select id from public.device_adapter_candidates where device_adapter_id = s.id)) as devices
		from public.device_adapters s join public.device_profile_artifacts a on a.id = s.device_profile_artifact_id join public.device_profiles p on p.id = a.device_profile_id
		where s.organization_id = ?`+where+` order by s.created_at desc, s.id desc limit 50`, args...)
}

// FoundType is a published device type as the assistant's search lists it.
type FoundType struct {
	UUID, ArtifactUUID, Name string
	ProfileID, Revision      int64
	Definition               string
}

// FindPublished are the highest 100 published revisions of the organization's device
// types whose name holds one of the words.
func FindPublished(ctx context.Context, organization int64, words []string) ([]FoundType, error) {
	where, args := namedLike("p.name", words, []any{organization})

	return db.Select[FoundType](ctx, `select p.uuid::text as uuid, a.uuid::text as artifact_uuid, p.name, p.id as profile_id, a.revision, a.definition::text as definition
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id
		where p.organization_id = ? and p.deleted_at is null`+where+` order by a.revision desc, a.id limit 100`, args...)
}

func namedLike(column string, words []string, args []any) (string, []any) {
	if len(words) == 0 {
		return "", args
	}
	var any []string
	for _, word := range words {
		any = append(any, `lower(`+column+`) like ?`)
		args = append(args, "%"+strings.NewReplacer("%", `\%`, "_", `\_`).Replace(word)+"%")
	}

	return ` and (` + strings.Join(any, " or ") + `)`, args
}

// Sample is a delivery kept for writing a decoder: a captured sample, or one that failed.
type Sample struct {
	UUID, Kind   string
	ReceivedAt   *time.Time
	Error, Input *string
}

// Samples are the newest deliveries kept as samples, those with a message only when
// asked.
func (s *Source) Samples(ctx context.Context, limit int, withInput bool) ([]Sample, error) {
	where := ""
	if withInput {
		where = ` and input is not null`
	}

	return db.Select[Sample](ctx, `select uuid::text as uuid, kind, received_at, error, input::text as input from public.device_adapter_deliveries
		where device_adapter_id = ? and kind in ('sample', 'failed')`+where+` order by received_at desc, id desc limit ?`, s.ID, limit)
}

// Seen is a device the source found.
type Seen struct {
	SourceDeviceID, Status string
	LastSeenAt             *time.Time
	Preview                *string
}

// Discovered are the devices the source saw last.
func (s *Source) Discovered(ctx context.Context, limit int) ([]Seen, error) {
	return db.Select[Seen](ctx, `select source_device_id, status, last_seen_at, preview::text as preview from public.device_adapter_candidates
		where device_adapter_id = ? order by last_seen_at desc, id desc limit ?`, s.ID, limit)
}
