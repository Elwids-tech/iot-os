package integrations

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
	"app/support/settings"
)

// The live telemetry stream (spec 030, ADR-032): the runtime's frames relayed to the
// application as they come, the grant and the credentials checked again every
// streamRecheck, and a `closed` frame naming why the stream ended.
const (
	// streamMaxDevices is the most devices one stream carries, as the runtime accepts.
	streamMaxDevices = 1000
	// streamOpenWindow: a stream is open while its session was touched this recently.
	streamOpenWindow = 90 * time.Second
	// streamRetryAfter is what a refused client is told to wait, in seconds.
	streamRetryAfter = 30
	streamRecheck    = 30 * time.Second
	streamKeepalive  = 60 * time.Second
	// streamTick is how often a quiet stream looks at its stop conditions.
	streamTick = time.Second
)

// Why a stream ended.
const (
	streamLifetime           = "lifetime"
	streamGrantChanged       = "grant_changed"
	streamCredentialsChanged = "credentials_changed"
	streamRuntimeUnavailable = "runtime_unavailable"
	streamShutdown           = "shutdown"
	streamClient             = "client"
	// streamReset: the runtime answered `reset`; the client takes a new snapshot and no
	// `closed` follows.
	streamReset = "reset"
)

// streamPosition is the shape of a position this platform issues (spec 030, R4).
var streamPosition = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)

var streamRules = [][2]string{
	{"devices", "sometimes|array|max:" + strconv.Itoa(streamMaxDevices)},
	{"devices.*", "uuid|distinct"},
	{"after", `sometimes|string|regex:/^(0|[1-9][0-9]{0,19})$/`},
}

// stopping is whether the process was asked to stop, so a stream can say `shutdown`.
var stopping = sync.OnceValue(func() *atomic.Bool {
	stop := &atomic.Bool{}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM)
	go func() {
		<-signals
		stop.Store(true)
	}()

	return stop
})

// TelemetryStream answers `GET .../telemetry/stream`: the live telemetry of the granted
// devices, or of those the request names, as server-sent events, resumed after the
// position the request names (`Last-Event-ID`, or `after`).
func TelemetryStream(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)

	// `devices=a,b` is accepted beside `devices[]`: one query variable however many devices.
	query, fields := api.Query(r), php.NewObject()
	for _, name := range []string{"devices", "after"} {
		value, sent := query[name]
		if !sent {
			continue
		}
		if text, isText := value.(string); isText && name == "devices" {
			listed := []any{}
			for _, part := range strings.Split(text, ",") {
				if part = strings.TrimSpace(part); part != "" {
					listed = append(listed, part)
				}
			}
			value = listed
		}
		fields.Set(name, rules.From(value))
	}
	if invalid := rules.Validate(fields, streamRules); invalid.Any() {
		return invalid.Response()
	}
	var after *string
	if values, sent := r.Header["Last-Event-Id"]; sent {
		after = &values[0]
	} else if value, sent := fields.Get("after"); sent {
		text := rules.String(value)
		after = &text
	}
	if after != nil && !streamPosition.MatchString(*after) {
		return api.Refused("after", "The position is not one this platform issued.")
	}
	if !accepts(r.Header.Get("Accept"), "text/event-stream") {
		return api.Message(http.StatusNotAcceptable, "Accept text/event-stream to open the stream.")
	}

	var subset []string
	if value, sent := fields.Get("devices"); sent {
		named, _ := php.ObjectOf(value)
		subset = []string{}
		for _, key := range named.Keys {
			subset = append(subset, rules.String(named.Values[key]))
		}
		covered, err := grantCovers(ctx, application, subset)
		if err != nil {
			return web.Fail(err)
		}
		if !covered {
			// Any named device outside the grant refuses the whole request and reveals nothing.
			return api.Message(http.StatusNotFound, "")
		}
	}
	devices := subset
	if devices == nil {
		granted, err := grantedUUIDs(ctx, application)
		if err != nil {
			return web.Fail(err)
		}
		devices = granted
	}
	if len(devices) == 0 {
		return api.Message(http.StatusNotFound, "No granted device to stream.")
	}
	if len(devices) > streamMaxDevices {
		return api.Refused("devices", fmt.Sprintf("The grant covers %d devices; name at most %d with devices[].", len(devices), streamMaxDevices))
	}

	session, refused, err := openStreamSession(ctx, application, len(devices))
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	relay := &streamRelay{application: application, organization: organizationUUID(r), subset: subset, devices: sortedUnique(devices), position: after}
	// The stream outlives the handler: it ends when the client goes, not with the request.
	streaming, stop := context.WithCancel(context.WithoutCancel(ctx))
	body, refused, err := runtime.OpenStream(streaming, "/internal/telemetry/stream", relay.query())
	if err != nil || refused != nil {
		stop()
		if closeErr := closeStreamSession(ctx, session, streamRuntimeUnavailable, after); closeErr != nil {
			return web.Fail(closeErr)
		}
		if err != nil {
			return web.Fail(err)
		}

		return refused
	}

	res := web.Stream(func(w io.Writer) error {
		defer stop()
		relay.run(streaming, ctx, body, session, w)

		return nil
	})
	res.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
	res.Header.Set("Cache-Control", "no-store")
	res.Header.Set("X-Accel-Buffering", "no")
	res.Header.Set("Connection", "keep-alive")

	return res
}

// accepts is Laravel's Request::accepts for one type: no Accept header, a wildcard,
// the type or its family accepts it.
func accepts(header, kind string) bool {
	if strings.TrimSpace(header) == "" {
		return true
	}
	family, _, _ := strings.Cut(kind, "/")
	for _, part := range strings.Split(header, ",") {
		media, _, _ := strings.Cut(part, ";")
		media = strings.ToLower(strings.TrimSpace(media))
		if media == "*/*" || media == "*" || media == kind || media == family+"/*" {
			return true
		}
	}

	return false
}

func sortedUnique(values []string) []string {
	sorted := slices.Clone(values)
	slices.Sort(sorted)

	return slices.Compact(sorted)
}

// openStreamSession is StreamSessions::open: a session for the new stream, unless the
// application, its organization or the platform already has as many streams open as
// it may.
func openStreamSession(ctx context.Context, application *Application, devices int) (int64, *web.Response, error) {
	var session int64
	var refused *web.Response
	limits := settings.From(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// The session's foreign key needs the organization's row, which a device move and
		// others hold for long: an opening waits for it here, before the platform's turn
		// below. It comes before the application's row, in the order they are locked.
		if _, err := db.Select[int64](ctx, `select id from public.organizations where id = ? for key share`, application.OrganizationID); err != nil {
			return err
		}
		if _, err := db.Select[int64](ctx, `select id from public.integration_applications where id = ? for update`, application.ID); err != nil {
			return err
		}
		// That row holds off only this application's openings: the organization's and the
		// platform's counts need every opening to take its turn.
		if _, err := db.Exec(ctx, `select pg_advisory_xact_lock(hashtext('integration_streams'), 0)`); err != nil {
			return err
		}
		now := date.Now(ctx).UTC()
		open := `select count(*) from public.integration_stream_sessions where closed_at is null and last_seen_at > ?`
		since := now.Add(-streamOpenWindow)
		for _, limit := range []struct {
			where   string
			args    []any
			most    int
			message string
		}{
			{` and integration_application_id = ?`, []any{application.ID}, limits.StreamsPerApplication,
				"This application already has %d open telemetry streams; the limit is %d per application."},
			{` and organization_id = ?`, []any{application.OrganizationID}, limits.StreamsPerOrganization,
				"This organization already has %d open telemetry streams; the limit is %d per organization."},
			{``, nil, limits.StreamsMaxOpen, "The platform already has %d open telemetry streams; the limit is %d."},
		} {
			count, err := db.SelectOne[int64](ctx, open+limit.where, append([]any{since}, limit.args...)...)
			if err != nil {
				return err
			}
			if count >= int64(limit.most) {
				refused = api.Message(http.StatusTooManyRequests, fmt.Sprintf(limit.message, count, limit.most)).
					WithHeader("Retry-After", strconv.Itoa(streamRetryAfter))

				return nil
			}
		}
		var err error
		session, err = db.SelectOne[int64](ctx, `insert into public.integration_stream_sessions
			(integration_application_id, organization_id, opened_at, last_seen_at, device_count)
			values (?, ?, ?, ?, ?) returning id`, application.ID, application.OrganizationID, now, now, devices)

		return err
	})

	return session, refused, err
}

// touchStreamSession refreshes the open window and keeps the last position relayed.
func touchStreamSession(ctx context.Context, session int64, position *string) error {
	now := date.Now(ctx).UTC()
	_, err := db.Exec(ctx, `update public.integration_stream_sessions set last_seen_at = ?, last_position = coalesce(?, last_position) where id = ?`,
		now, position, session)

	return err
}

func closeStreamSession(ctx context.Context, session int64, reason string, position *string) error {
	now := date.Now(ctx).UTC()
	_, err := db.Exec(ctx, `update public.integration_stream_sessions set closed_at = ?, last_seen_at = ?, close_reason = ?,
		last_position = coalesce(?, last_position) where id = ?`, now, now, reason, position, session)

	return err
}

// streamRelay is StreamRelay: one stream, relayed from the runtime to one client.
type streamRelay struct {
	application  *Application
	organization string
	// subset is the devices the client named, nil for the whole grant; devices is the
	// set the current internal stream was opened with.
	subset, devices []string
	position        *string
	openPosition    *string
	openRelayed     bool
	dropNextOpen    bool
	resetRelayed    bool
	reopen          bool
	reason          string
	buffer          string
	deadline        time.Time
	nextCheck       time.Time
	lastWrite       time.Time
	w               io.Writer
	session         int64
	// ctx is the request's, kept past the client going, for the clock and the database.
	ctx context.Context
}

// query is the internal request: the device set, and the position to continue from
// (the last relayed reading, else the position the stream opened at).
func (s *streamRelay) query() []runtime.Param {
	devices := strings.Join(s.devices, ",")
	after := s.position
	if after == nil {
		after = s.openPosition
	}

	return []runtime.Param{{Name: "organization", Value: &s.organization}, {Name: "devices", Value: &devices}, {Name: "after", Value: after}}
}

// chunk is what one read of the runtime's body gave.
type chunk struct {
	bytes []byte
	err   error
}

// read passes the body's bytes on until it ends or fails, or nobody wants them.
func read(body io.Reader, chunks chan<- chunk, done <-chan struct{}) {
	for {
		buffer := make([]byte, 8192)
		n, err := body.Read(buffer)
		if n > 0 {
			select {
			case chunks <- chunk{bytes: buffer[:n]}:
			case <-done:
				return
			}
		}
		if err != nil {
			select {
			case chunks <- chunk{err: err}:
			case <-done:
			}

			return
		}
	}
}

// run relays until a reason ends the stream; stream is the internal stream's context,
// request the client's, which ends when the client goes.
func (s *streamRelay) run(stream, request context.Context, body io.ReadCloser, session int64, w io.Writer) {
	ctx := context.WithoutCancel(request)
	s.w, s.session, s.ctx = w, session, ctx
	now := date.Now(ctx)
	s.deadline = now.Add(settings.From(ctx).StreamLifetime)
	s.nextCheck = now.Add(streamRecheck)
	s.lastWrite = now
	tick := time.NewTicker(streamTick)
	defer tick.Stop()

	for s.reason == "" {
		s.buffer = ""
		chunks, done := make(chan chunk), make(chan struct{})
		go read(body, chunks, done)
		ended := false
		for !ended && s.reason == "" && !s.reopen {
			select {
			case got := <-chunks:
				if got.err != nil {
					ended = true

					break
				}
				s.onChunk(string(got.bytes))
			case <-tick.C:
			case <-request.Done():
				s.reason = streamClient
			case <-stream.Done():
				s.reason = streamClient
			}
			if !ended {
				s.shouldStop(ctx)
			}
		}
		close(done)
		body.Close()
		if s.reason != "" {
			break
		}
		if s.resetRelayed {
			s.reason = streamReset

			break
		}
		if s.reopen {
			// The device set changed: continue from the last relayed position with the new
			// set, and drop that stream's `open` so the client sees one.
			s.reopen = false
			if len(s.devices) == 0 {
				// Nothing is granted for now: nothing is asked of the runtime, and the client
				// keeps its connection until a device returns. Closing the pipe ends its read.
				body, _ = io.Pipe()

				continue
			}
			reopened, refused, err := runtime.OpenStream(stream, "/internal/telemetry/stream", s.query())
			if err != nil || refused != nil {
				s.reason = streamRuntimeUnavailable

				break
			}
			body, s.dropNextOpen = reopened, true

			continue
		}
		// The runtime's body ended on its own.
		s.reason = streamRuntimeUnavailable
	}

	position := s.position
	if position == nil {
		position = s.openPosition
	}
	if s.reason != streamReset && s.reason != streamClient && position != nil {
		closed := php.NewObject()
		closed.Set("schema_version", "telemetry-stream-closed.v1")
		closed.Set("reason", s.reason)
		closed.Set("position", *position)
		s.write("event: closed\ndata: " + php.EncodeStored(closed, true) + "\n\n")
	}
	if err := closeStreamSession(ctx, session, s.reason, position); err != nil {
		slog.ErrorContext(ctx, "a telemetry stream's session could not be closed", "error", err)
	}
}

func (s *streamRelay) write(text string) bool {
	if _, err := io.WriteString(s.w, text); err != nil {
		return false
	}

	return true
}

// onChunk splits complete frames out of the runtime's bytes and relays each one.
func (s *streamRelay) onChunk(bytes string) {
	s.buffer += bytes
	for {
		end := strings.Index(s.buffer, "\n\n")
		if end < 0 {
			return
		}
		frame := s.buffer[:end+2]
		s.buffer = s.buffer[end+2:]
		s.relay(frame)
		if s.reason != "" {
			return
		}
	}
}

func (s *streamRelay) relay(frame string) {
	var event, id, data *string
	for _, line := range strings.Split(frame, "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			value := line[7:]
			event = &value
		case strings.HasPrefix(line, "id: "):
			value := line[4:]
			id = &value
		case strings.HasPrefix(line, "data: "):
			value := line[6:]
			data = &value
		}
	}
	switch {
	case event != nil && *event == "open":
		if s.openRelayed || s.dropNextOpen {
			s.dropNextOpen = false

			return
		}
		s.openRelayed = true
		s.openPosition = s.position
		if data != nil {
			if decoded, ok := php.Decode([]byte(*data)); ok {
				if object, isArray := php.ObjectOf(decoded); isArray {
					if position, has := object.Get("position"); has {
						if text, isText := position.(string); isText {
							s.openPosition = &text
						}
					}
				}
			}
		}
	case event != nil && *event == "reading" && id != nil:
		s.position = id
	case event != nil && *event == "reset":
		s.resetRelayed = true
	}
	if !s.write(frame) {
		s.reason = streamClient

		return
	}
	s.lastWrite = date.Now(s.ctx)
}

// shouldStop looks at the stop conditions, the periodic re-check and the relay's own
// keepalive, between chunks and every quiet tick.
func (s *streamRelay) shouldStop(ctx context.Context) {
	if s.reason != "" {
		return
	}
	now := date.Now(ctx)
	switch {
	case stopping().Load():
		s.reason = streamShutdown
	case !now.Before(s.deadline):
		s.reason = streamLifetime
	case !now.Before(s.nextCheck):
		s.nextCheck = now.Add(streamRecheck)
		// A stream that cannot be checked may no longer be allowed: it closes, and the
		// client reconnects from its position.
		if err := s.recheck(ctx); err != nil {
			slog.ErrorContext(ctx, "a telemetry stream could not be checked again, so it is closed", "error", err)
			s.reason = streamRuntimeUnavailable
		}
	}
	if s.reason == "" && !s.lastWrite.Add(streamKeepalive).After(now) {
		if !s.write(": keepalive\n\n") {
			s.reason = streamClient
		}
		s.lastWrite = now
	}
}

// recheck reads the application and the token once each, touches the session, and
// for a scope resolves the device set again. A saved grant also deletes the token, so
// the grant revision is judged first: the client learns the grant changed.
func (s *streamRelay) recheck(ctx context.Context) error {
	found, err := db.Select[struct {
		GrantRevision int64      `db:"grant_revision"`
		RevokedAt     *time.Time `db:"revoked_at"`
	}](ctx, `select grant_revision, revoked_at from public.integration_applications where id = ?`, s.application.ID)
	if err != nil {
		return err
	}
	if len(found) == 0 || found[0].RevokedAt != nil {
		s.reason = streamCredentialsChanged

		return nil
	}
	if found[0].GrantRevision != s.application.GrantRevision {
		s.reason = streamGrantChanged

		return nil
	}
	expires, err := db.Select[*time.Time](ctx, `select expires_at from public.personal_access_tokens where id = ?`, s.application.TokenID)
	if err != nil {
		return err
	}
	if len(expires) == 0 || expires[0] == nil || !expires[0].After(date.Now(ctx)) {
		s.reason = streamCredentialsChanged

		return nil
	}
	if err := touchStreamSession(ctx, s.session, s.position); err != nil {
		return err
	}
	if len(s.application.DeviceUUIDs) > 0 {
		return nil
	}
	resolved, err := grantedUUIDs(ctx, s.application)
	if err != nil {
		return err
	}
	devices := resolved
	if s.subset != nil {
		devices = []string{}
		for _, uuid := range s.subset {
			if slices.Contains(resolved, uuid) {
				devices = append(devices, uuid)
			}
		}
	}
	devices = sortedUnique(devices)
	if !slices.Equal(devices, s.devices) {
		s.devices, s.reopen = devices, true
	}

	return nil
}
