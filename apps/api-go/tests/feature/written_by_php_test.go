package feature_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/domain/authentication"
	"app/support/php"
	"app/tests"
)

// What the PHP application left in a database that is older than this one (spec 041,
// SC-008; ADR-065): password hashes, encrypted columns, two-step secrets, tokens and class
// names. testdata/php/written.json holds a sample of each, written by the PHP
// application's own models and packages with the tests' key on the day it was removed.
// Nothing can write them again, so a sample that stops opening is a fault here.
//
// Other tests read more of it: OAuth's codes and tokens (Test_passport_token), a passkey
// (Test_v1_auth_passkeys_APasskeyAddedOnPHPSignsInHere) and the billing tables
// (Test_v1_admin_billing_accounts_changes).

type phpWritten struct {
	Password struct {
		Plain string `json:"plain"`
		Hash  string `json:"hash"`
	} `json:"password"`
	Encrypted []phpEncrypted `json:"encrypted"`
	// Prepared are the encrypted values the prepared database holds, by the hash of
	// what is stored, and what the PHP application's model read from each.
	Prepared []struct {
		Table  string          `json:"table"`
		Column string          `json:"column"`
		SHA256 string          `json:"sha256"`
		OK     bool            `json:"ok"`
		Value  json.RawMessage `json:"value"`
	} `json:"prepared"`
	TwoStep struct {
		Secret       string   `json:"secret"`
		Codes        []string `json:"codes"`
		SecretStored string   `json:"secret_stored"`
		CodesStored  string   `json:"codes_stored"`
	} `json:"two_step"`
	Token struct {
		Secret    string `json:"secret"`
		Name      string `json:"name"`
		Token     string `json:"token"`
		Abilities string `json:"abilities"`
	} `json:"token"`
	// AnotherKey is a two-step secret sealed with another application's key.
	AnotherKey string `json:"another_key"`
}

type phpEncrypted struct {
	Table  string          `json:"table"`
	Column string          `json:"column"`
	Cast   string          `json:"cast"`
	Plain  json.RawMessage `json:"plain"`
	Stored string          `json:"stored"`
}

func writtenByPHP(t *testing.T) phpWritten {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "php", "written.json"))
	if err != nil {
		t.Fatal(err)
	}

	return decode[phpWritten](t, raw)
}

func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("%v: %.500s", err, raw)
	}

	return value
}

// totp is the authenticator app's code for a secret at a time, worked out here apart
// from either application.
func totp(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, at.Unix()/30)
	sum := mac.Sum(nil)
	offset := sum[19] & 0x0f

	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1_000_000)
}

func Test_written_by_php_a_password_signs_in(t *testing.T) {
	const email = "admin@example.test"
	written := writtenByPHP(t)
	if !strings.HasPrefix(written.Password.Hash, "$2y$12$") {
		t.Fatalf("PHP's hash is %.7s…, not bcrypt $2y$ at cost 12", written.Password.Hash)
	}
	client := tests.New(t)
	exec(t, client, `update public.users set password = ? where email = ?`, written.Password.Hash, email)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	if res := browser.Send(http.MethodPost, "/api/v1/auth/login", map[string]any{"email": email, "password": written.Password.Plain}, nil); res.Status != http.StatusOK {
		t.Fatalf("PHP's password did not sign in: %d %s", res.Status, res.Body)
	}
	if res := browser.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusOK {
		t.Fatalf("signed in, /me answered %d", res.Status)
	}
}

// openAsThisBuild reads a column's value as this build's readers do.
func openAsThisBuild(client *laraveltest.Client, cast, stored string) (php.Value, error) {
	plain, err := crypt.DecryptString(client.Context(), stored)
	if err != nil {
		return nil, err
	}
	if cast == "encrypted" {
		return plain, nil
	}
	value, ok := php.Decode([]byte(plain))
	if !ok {
		return nil, fmt.Errorf("the value opened, but %.40q… is no JSON", plain)
	}

	return value, nil
}

func sameJSON(t *testing.T, got php.Value, want json.RawMessage) bool {
	t.Helper()
	expected, ok := php.Decode(want)
	if !ok {
		t.Fatalf("%s is no JSON", want)
	}

	return php.Identical(got, expected)
}

func Test_written_by_php_encrypted_columns_open(t *testing.T) {
	written := writtenByPHP(t)
	client := tests.New(t)
	for _, column := range written.Encrypted {
		got, err := openAsThisBuild(client, column.Cast, column.Stored)
		if err != nil {
			t.Errorf("%s.%s as PHP wrote it does not open: %v", column.Table, column.Column, err)
		} else if !sameJSON(t, got, column.Plain) {
			t.Errorf("%s.%s opens as %s, PHP wrote %s", column.Table, column.Column, php.Encode(got), column.Plain)
		}
	}
	// And every value the prepared database holds: this build opens what PHP's model
	// opened, to the same value. (The recorder also wrote placeholders past the casts,
	// which neither opens.)
	opened := 0
	for _, value := range written.Prepared {
		at := slices.IndexFunc(written.Encrypted, func(column phpEncrypted) bool {
			return column.Table == value.Table && column.Column == value.Column
		})
		stored, err := db.Select[string](client.Context(), `select "`+value.Column+`" from public.`+value.Table+` where "`+value.Column+`" is not null`)
		if err != nil {
			t.Fatal(err)
		}
		found := slices.IndexFunc(stored, func(text string) bool {
			sum := sha256.Sum256([]byte(text))

			return hex.EncodeToString(sum[:]) == value.SHA256
		})
		if found < 0 {
			t.Errorf("the prepared database no longer holds a value of %s.%s", value.Table, value.Column)

			continue
		}
		got, err := openAsThisBuild(client, written.Encrypted[at].Cast, stored[found])
		switch {
		case value.OK != (err == nil):
			t.Errorf("a value of %s.%s: PHP opened it %v, this build %v (%v)", value.Table, value.Column, value.OK, err == nil, err)
		case value.OK && !sameJSON(t, got, value.Value):
			t.Errorf("a value of %s.%s opens as %s here, %s on PHP", value.Table, value.Column, php.Encode(got), value.Value)
		case value.OK:
			opened++
		}
	}
	if opened == 0 {
		t.Error("the prepared database holds no encrypted value PHP opened")
	}
}

func Test_written_by_php_two_step_settings_sign_in(t *testing.T) {
	written := writtenByPHP(t)
	client := tests.New(t)
	secret, err := authentication.OpenSecret(client.Context(), written.TwoStep.SecretStored)
	if err != nil || secret != written.TwoStep.Secret {
		t.Errorf("PHP's secret opens as %q (%v)", secret, err)
	}
	codes, err := authentication.OpenRecoveryCodes(client.Context(), written.TwoStep.CodesStored)
	if err != nil || !slices.Equal(codes, written.TwoStep.Codes) {
		t.Errorf("PHP's recovery codes open as %q (%v)", codes, err)
	}
	// The second step with them, for a person who has them.
	exec(t, client, `update public.users set two_factor_secret = ?, two_factor_recovery_codes = ?, two_factor_confirmed_at = now() where email = ?`,
		written.TwoStep.SecretStored, written.TwoStep.CodesStored, "admin@example.test")
	for _, code := range []map[string]any{{"code": totp(t, written.TwoStep.Secret, client.Now())}, {"recovery_code": written.TwoStep.Codes[1]}} {
		browser := tests.NewBrowser(t, client.Client)
		if res := browser.SignIn("admin@example.test"); res.Status != http.StatusAccepted {
			t.Fatalf("the password: %d %s", res.Status, res.Body)
		}
		if res := browser.Send(http.MethodPost, twoStepPath, code, nil); res.Status != http.StatusOK {
			t.Errorf("PHP's two-step settings refused %v: %d %s", slices.Collect(mapKeys(code)), res.Status, res.Body)
		}
	}
	if _, err := authentication.OpenSecret(client.Context(), written.AnotherKey); err == nil {
		t.Error("a secret sealed with another key opens")
	}
}

func mapKeys(m map[string]any) func(func(string) bool) {
	return func(yield func(string) bool) {
		for key := range m {
			if !yield(key) {
				return
			}
		}
	}
}

func Test_written_by_php_a_token_is_accepted(t *testing.T) {
	written := writtenByPHP(t)
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "apps.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	// An application whose grant reads devices, with PHP's token in place of the
	// recorded one.
	example := tests.Recorded(t, "apps.devices")
	recordedID, _, _ := strings.Cut(strings.TrimPrefix(example.Request.Headers["Authorization"], "Bearer "), "|")
	id := value[int64](t, client, `insert into public.personal_access_tokens (tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at)
		select tokenable_type, tokenable_id, ?, ?, ?, now() + interval '30 days', now(), now() from public.personal_access_tokens where id = ? returning id`,
		written.Token.Name, written.Token.Token, written.Token.Abilities, recordedID)
	res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, example.Request.Path, nil,
		map[string]string{"Authorization": "Bearer " + strconv.FormatInt(id, 10) + "|" + written.Token.Secret})
	if res.Status != http.StatusOK {
		t.Errorf("PHP's token was refused: %d %s", res.Status, res.Body)
	}
}

// classNamesWritten are the PHP class names this build's source writes or compares.
func classNamesWritten(t *testing.T) []string {
	t.Helper()
	literal := regexp.MustCompile("`((?:App|Laravel)(?:\\\\[A-Za-z0-9]+)+)`")
	var names []string
	root := filepath.Join(tests.Root(), "apps", "api-go")
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range literal.FindAllStringSubmatch(string(text), -1) {
			if !slices.Contains(names, match[1]) {
				names = append(names, match[1])
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)

	return names
}

func Test_written_by_php_class_names_are_known(t *testing.T) {
	names := classNamesWritten(t)
	client := tests.New(t)
	for _, column := range []string{"model_has_roles.model_type", "model_has_permissions.model_type"} {
		table, field, _ := strings.Cut(column, ".")
		stored, err := db.Select[string](client.Context(), `select distinct `+field+` from public.`+table)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range stored {
			if !slices.Contains(names, name) {
				t.Errorf("%s holds %s, which this build never names", column, name)
			}
		}
	}
	// A person's roles and permissions as PHP granted them sign them in to the same
	// organizations: Test_v1_organizations_roles_store_update_and_destroy and every
	// replay of /api/v1/me.
	if res := tests.NewBrowser(t, client.Client).SignIn("admin@example.test"); res.Status != http.StatusOK {
		t.Errorf("signing in: %d", res.Status)
	}
}

func Test_written_by_php_the_activity_log_is_read(t *testing.T) {
	client := tests.New(t)
	names := classNamesWritten(t)
	for _, column := range []string{"subject_type", "causer_type"} {
		stored, err := db.Select[string](client.Context(), `select distinct `+column+` from public.activity_log where `+column+` is not null`)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range stored {
			if !slices.Contains(names, name) {
				t.Errorf("activity_log.%s holds %s, which this build never names", column, name)
			}
		}
	}
	properties, err := db.Select[string](client.Context(), `select properties::text from public.activity_log where properties is not null`)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range properties {
		if _, ok := php.Decode([]byte(text)); !ok {
			t.Errorf("activity_log.properties holds %.80s, which this build does not read", text)
		}
	}
}

func Test_written_by_php_sessions_are_not_carried_over(t *testing.T) {
	client := tests.New(t)
	for _, table := range []string{"sessions", "cache", "cache_locks", "jobs", "failed_jobs", "job_batches"} {
		if !value[bool](t, client, `select to_regclass('api_go.`+table+`') is not null and to_regclass('public.`+table+`') is not null`) {
			t.Errorf("%s: this application should have its own in api_go, beside the PHP application's in public", table)
		}
	}
	// A PHP session's cookie signs no one in here.
	browser := tests.NewBrowser(t, client.Client)
	browser.Hold("laravel_session", "a-session-the-php-application-issued")
	if res := browser.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusUnauthorized {
		t.Errorf("a PHP session cookie answered %d", res.Status)
	}
}
