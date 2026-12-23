package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/branding"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// The browsers a person turned push on in (spec 033, FR-017, FR-020, FR-028). Personal:
// only the owner sees or changes them, and endpoints and keys never leave the server.

// pushDeviceLimit is how many devices a person may have ("at most 10 per person").
const pushDeviceLimit = 10

// pushDeviceClass is the model a missing device is reported as.
const pushDeviceClass = `App\Domain\Notifications\Models\PushDevice`

// PushTestLimiter is the test push's `throttle:6,1`: six a minute for each person.
var PushTestLimiter = api.Throttle{
	Rules: []api.Rule{api.PerMinute(6, "user", func(r *web.Request) string {
		if user := authentication.Current(r); user != nil {
			return strconv.FormatInt(user.ID, 10)
		}

		return r.IP()
	})},
}

// endpointHash is PushDevice::hash.
func endpointHash(endpoint string) string {
	sum := sha256.Sum256([]byte(endpoint))

	return hex.EncodeToString(sum[:])
}

// pushAddress is the portal address push was turned on at, or nil for the platform's
// own; a later sync from the same browser is the same address (spec 036, FR-032).
func pushAddress(r *web.Request) *int64 {
	if address := branding.AddressOf(r.Context()); address != nil {
		return &address.ID
	}

	return nil
}

// pushLinks is what a device is tied to besides its address: this browser's session
// and the kept sign-in it came from.
func pushLinks(ctx context.Context, r *web.Request) (session *string, kept *int64, err error) {
	if id := r.Session().ID(); id != "" {
		sealed, err := crypt.EncryptString(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		session = &sealed
	}

	return session, authentication.KeptSignInOf(r), nil
}

// StorePushDevice answers POST /v1/notifications/push/devices: a browser registered
// for push, or registered again. The endpoint proves control of the browser, so a
// device another person had there is released first; past the limit the device
// heard from longest ago makes room.
func StorePushDevice(r *web.Request) *web.Response {
	if !settings.From(r).Push {
		return api.Message(http.StatusConflict, "push_unavailable")
	}
	fields := notificationFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"endpoint", "required|string|url:https|max:2048"}, {"keys", "required|array"},
		{"keys.p256dh", "required|string|max:255|browser_key:65,04"}, {"keys.auth", "required|string|max:255|browser_key:16"},
		{"content_encoding", "nullable|in:aes128gcm,aesgcm"}, {"label", "nullable|string|max:60"},
	}); invalid.Any() {
		return invalid.Response()
	}
	text := func(path ...string) string {
		var value php.Value = fields
		for _, key := range path {
			object, _ := php.ObjectOf(value)
			value, _ = object.Get(key)
		}

		return rules.String(value)
	}
	user := authentication.Current(r)
	endpoint := text("endpoint")
	encoding := text("content_encoding")
	if encoding == "" {
		encoding = "aes128gcm"
	}
	// `$input['label'] ?: 'Browser'`: PHP takes "0" for nothing too.
	label := text("label")
	if label == "" || label == "0" {
		label = "Browser"
	}
	var (
		uuid     string
		created  bool
		replaced any
	)
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := preferencesRow(ctx, user.ID); err != nil {
			return err
		}
		existing, err := db.Select[struct {
			ID     int64
			UUID   string
			UserID int64
		}](ctx, `select id, uuid::text as uuid, user_id from public.push_devices where endpoint_hash = ? for update`, endpointHash(endpoint))
		if err != nil {
			return err
		}
		if len(existing) > 0 && existing[0].UserID != user.ID {
			if _, err := db.Exec(ctx, `delete from public.push_devices where id = ?`, existing[0].ID); err != nil {
				return err
			}
			existing = nil
		}
		if len(existing) == 0 {
			count, err := db.SelectOne[int](ctx, `select count(*) from public.push_devices where user_id = ?`, user.ID)
			if err != nil {
				return err
			}
			if count >= pushDeviceLimit {
				oldest, err := db.Select[struct {
					ID    int64
					Label string
				}](ctx, `select id, label from public.push_devices where user_id = ? order by coalesce(last_reached_at, created_at) asc, id asc limit 1`, user.ID)
				if err != nil {
					return err
				}
				replaced = map[string]string{"label": oldest[0].Label}
				if _, err := db.Exec(ctx, `delete from public.push_devices where id = ?`, oldest[0].ID); err != nil {
					return err
				}
			}
		}
		sealed := make([]string, 3)
		for i, plain := range []string{endpoint, text("keys", "p256dh"), text("keys", "auth")} {
			if sealed[i], err = crypt.EncryptString(ctx, plain); err != nil {
				return err
			}
		}
		session, kept, err := pushLinks(ctx, r)
		if err != nil {
			return err
		}
		now := utcNow(ctx)
		if len(existing) > 0 {
			uuid = existing[0].UUID
			_, err = db.Exec(ctx, `update public.push_devices set endpoint = ?, endpoint_hash = ?, public_key = ?, auth_token = ?, content_encoding = ?, label = ?,
				session_id = ?, kept_sign_in_id = ?, portal_address_id = ?, last_synced_at = ? where id = ?`,
				sealed[0], endpointHash(endpoint), sealed[1], sealed[2], encoding, label, session, kept, pushAddress(r), now, existing[0].ID)
		} else {
			uuid, created = str.UUID(), true
			_, err = db.Exec(ctx, `insert into public.push_devices (uuid, user_id, created_at, endpoint, endpoint_hash, public_key, auth_token, content_encoding, label,
				session_id, kept_sign_in_id, portal_address_id, last_synced_at) values (?::uuid, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				uuid, user.ID, now, sealed[0], endpointHash(endpoint), sealed[1], sealed[2], encoding, label, session, kept, pushAddress(r), now)
		}
		if err != nil {
			return err
		}

		return enablePushDefaults(ctx, user.ID)
	})
	if err != nil {
		return web.Fail(err)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}

	return web.JSON(map[string]any{"data": map[string]any{"uuid": uuid, "label": label, "replaced": replaced}}).WithStatus(status)
}

// enablePushDefaults is Preferences::enablePushDefaults: the first device turns push
// on with every activation level; after that the person's own choices stand.
func enablePushDefaults(ctx context.Context, user int64) error {
	row, err := preferencesRow(ctx, user)
	if err != nil || row.PushLevels != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.notification_preferences set push_enabled = true, push_levels = ?, push_revision = ?, updated_at = ? where user_id = ?`,
		`{"critical":true,"warning":true,"info":true,"recovery":false}`, row.PushRevision+1, utcNow(ctx), user)

	return err
}

// SyncPushDevice answers POST /v1/notifications/push/devices/sync: whether the
// browser's subscription is this person's, released if it was somebody else's.
func SyncPushDevice(r *web.Request) *web.Response {
	fields := notificationFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"endpoint", "required|string|max:2048"}}); invalid.Any() {
		return invalid.Response()
	}
	endpoint, _ := fields.Get("endpoint")
	user := authentication.Current(r)
	answer := map[string]any{"status": "unknown", "uuid": nil}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		found, err := db.Select[struct {
			ID     int64
			UUID   string
			UserID int64
		}](ctx, `select id, uuid::text as uuid, user_id from public.push_devices where endpoint_hash = ? for update`, endpointHash(rules.String(endpoint)))
		if err != nil || len(found) == 0 {
			return err
		}
		device := found[0]
		if device.UserID != user.ID {
			answer["status"] = "released"
			_, err = db.Exec(ctx, `delete from public.push_devices where id = ?`, device.ID)

			return err
		}
		session, kept, err := pushLinks(ctx, r)
		if err != nil {
			return err
		}
		answer["status"], answer["uuid"] = "mine", device.UUID
		_, err = db.Exec(ctx, `update public.push_devices set session_id = ?, kept_sign_in_id = ?, portal_address_id = ?, last_synced_at = ? where id = ?`,
			session, kept, pushAddress(r), utcNow(ctx), device.ID)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": answer})
}

// ownedPushDevice is the person's device the path names, or the 404 PHP answers.
type ownedDevice struct {
	pushDevice
	UUID          string
	KeptSignInID  *int64
	SessionSealed *string `db:"session_id"`
}

func ownedPushDevice(r *web.Request) (*ownedDevice, *web.Response) {
	named := r.PathValue("pushDevice")
	if !api.IsUUID(named) {
		return nil, api.Message(http.StatusNotFound, "")
	}
	found, err := db.Select[ownedDevice](r, `select id, uuid::text as uuid, label, endpoint, public_key, auth_token, content_encoding, kept_sign_in_id, session_id
		from public.push_devices where uuid = ?::uuid and user_id = ?`, named, authentication.Current(r).ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 {
		return nil, api.Message(http.StatusNotFound, "No query results for model ["+pushDeviceClass+"].")
	}

	return &found[0], nil
}

// DestroyPushDevice answers DELETE /v1/notifications/push/devices/{device}. Removing a
// device signs that browser out too (a lost phone).
func DestroyPushDevice(r *web.Request) *web.Response {
	device, refused := ownedPushDevice(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if device.KeptSignInID != nil {
			if err := authentication.EndKeptSignIn(ctx, *device.KeptSignInID, authentication.KeptDeviceRemoved); err != nil {
				return err
			}
		}
		if device.SessionSealed != nil {
			session, err := crypt.DecryptString(ctx, *device.SessionSealed)
			if err != nil {
				return err
			}
			// The PHP application's session, and this build's.
			for _, query := range []string{`delete from public.sessions where id = ?`, `delete from api_go.sessions where id = ?`} {
				if _, err := db.Exec(ctx, query, session); err != nil {
					return err
				}
			}
		}
		_, err := db.Exec(ctx, `delete from public.push_devices where id = ?`, device.ID)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// TestPushDevice answers POST /v1/notifications/push/devices/{device}/test: a test push
// to one device, and how its push service answered.
func TestPushDevice(r *web.Request) *web.Response {
	if !settings.From(r).Push {
		return api.Message(http.StatusConflict, "push_unavailable")
	}
	device, refused := ownedPushDevice(r)
	if refused != nil {
		return refused
	}
	payload := phpArray("v", php.Int(1), "kind", "test", "organization", nil, "alert", nil,
		"occurred_at", zulu(utcNow(r)), "count", nil, "url", "/settings/my-notifications")
	result, err := pushOne(r.Context(), device.pushDevice, []byte(php.EncodeStored(payload, true)), pushHeaders(payload))
	if err != nil {
		return web.Fail(err)
	}
	status := "failed"
	switch result.outcome {
	case "accepted", "gone":
		status = result.outcome
	}

	return web.JSON(map[string]any{"data": map[string]string{"status": status}})
}
