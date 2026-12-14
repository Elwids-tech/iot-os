package feature_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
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

// The carried-over data (spec 041, T085, SC-008): every row of the table in
// specs/041-laravel-go-api/data-model.md, checked in both directions. What the PHP
// application wrote, through its own models and packages (tooling/api-go/carry-over.php),
// is read by this build; what this build wrote, through its own handlers where a test
// can reach them, is read by the PHP application's models and packages. A row a test
// elsewhere already crosses names that test here, so the compiler keeps it; a row that is
// not carried over says why. A row of the table with no entry here fails the test.
//
// tooling/verify-api-carry-over.mjs makes the same checks on a stack, across a claim.

// carriedOver is the table, row by row, as data-model.md names each row.
var carriedOver = []struct {
	row string
	// check crosses the row both ways. Nil only for a row not carried over.
	check func(t *testing.T, written phpWritten)
	// also are the tests elsewhere that cross the row too, through the whole product.
	also []func(*testing.T)
	// notCarried says why a row is not carried over, by decision.
	notCarried string
}{
	{row: "`users.password`", check: carryPasswords},
	{row: "`encrypted` columns", check: carryEncryptedColumns,
		also: []func(*testing.T){Test_integration_webhooks, Test_v1_admin_assistant_settings}},
	{row: "`users.two_factor_secret`, `two_factor_recovery_codes`", check: carryTwoStep,
		also: []func(*testing.T){Test_v1_auth_two_step_SignsInWithTheRightCode, Test_v1_auth_two_step_UsesUpARecoveryCode, Test_v1_me_two_step_SetsUpConfirmsAndTurnsOff}},
	{row: "`passkeys`", check: carryPasskeys,
		also: []func(*testing.T){Test_v1_auth_passkeys_APasskeyAddedOnPHPSignsInHere, Test_v1_me_passkeys_AddSignInConfirmAndRemove}},
	{row: "`personal_access_tokens`", check: carryTokens, also: []func(*testing.T){Test_integration_reads}},
	// Authorization codes, access and refresh tokens either build issued, redeemed and
	// opened by the other, with the same signing keys: PHP's own lcobucci and Defuse read
	// what this build issued there.
	{row: "`oauth_*` tables and signing keys", check: carryOAuth,
		also: []func(*testing.T){Test_passport_token, Test_consent_approve_gives_a_code_that_is_redeemed}},
	{row: "`model_has_roles`, `model_has_permissions`, `roles`, `permissions`", check: carryClassNames,
		also: []func(*testing.T){TestTheTableHasEveryClassThePreparedDatabaseNames, Test_v1_organizations_roles_store_update_and_destroy}},
	{row: "`activity_log`", check: carryActivity,
		also: []func(*testing.T){TestTheActivityLogIsWrittenAsThePHPApplicationWritesIt, Test_v1_admin_activity_index}},
	{row: "Billing tables", check: carryBilling,
		also: []func(*testing.T){Test_v1_admin_billing_accounts_changes, Test_v1_billing_accounts_owned}},
	{row: "Sessions, kept sign-ins, cache, queued jobs", check: carrySessionsApart,
		notCarried: "each application keeps its own (spec FR-017): people sign in again after a switch; the check proves the two are apart"},
}

func Test_carry_over_EveryRowOfTheTableIsChecked(t *testing.T) {
	rows := carriedOverRows(t)
	for _, row := range rows {
		found := false
		for _, entry := range carriedOver {
			found = found || strings.HasPrefix(row, entry.row)
		}
		if !found {
			t.Errorf("the carried-over data row %q has no check here", row)
		}
	}
	for _, entry := range carriedOver {
		if !slices.ContainsFunc(rows, func(row string) bool { return strings.HasPrefix(row, entry.row) }) {
			t.Errorf("%q is no row of the carried-over data table", entry.row)
		}
		if entry.check == nil {
			t.Errorf("%q has no check", entry.row)
		}
	}
}

func Test_carry_over(t *testing.T) {
	written := writtenByPHP(t)
	for _, entry := range carriedOver {
		t.Run(entry.row, func(t *testing.T) {
			if entry.notCarried != "" {
				t.Logf("not carried over: %s", entry.notCarried)
			}
			for _, test := range entry.also {
				t.Logf("also crossed by %s", testName(test))
			}
			entry.check(t, written)
		})
	}
}

// carriedOverRows are the first cells of the table's rows, as written.
func carriedOverRows(t *testing.T) []string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(tests.Root(), "specs", "041-laravel-go-api", "data-model.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(text), "## Carried-over data")
	if !found {
		t.Fatal("data-model.md has no carried-over data table")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var rows []string
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 3 || strings.TrimSpace(cells[1]) == "Data" || strings.HasPrefix(strings.TrimSpace(cells[1]), "---") {
			continue
		}
		rows = append(rows, strings.TrimSpace(cells[1]))
	}
	if len(rows) == 0 {
		t.Fatal("the carried-over data table has no rows")
	}

	return rows
}

func testName(test func(*testing.T)) string {
	name := runtime.FuncForPC(reflect.ValueOf(test).Pointer()).Name()

	return name[strings.LastIndex(name, ".")+1:]
}

// The PHP application's side.

// phpWritten is every value as the PHP application wrote it.
type phpWritten struct {
	Password struct {
		Plain string `json:"plain"`
		Hash  string `json:"hash"`
	} `json:"password"`
	Encrypted []struct {
		Model  string          `json:"model"`
		Table  string          `json:"table"`
		Column string          `json:"column"`
		Cast   string          `json:"cast"`
		Plain  json.RawMessage `json:"plain"`
		Stored string          `json:"stored"`
	} `json:"encrypted"`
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
}

// phpRead is what the PHP application made of one value: an exception names the reason.
type phpRead struct {
	OK    bool            `json:"ok"`
	Value json.RawMessage `json:"value"`
	Error string          `json:"error"`
}

func (r phpRead) Fail(t *testing.T, what string) bool {
	t.Helper()
	if !r.OK {
		t.Errorf("PHP could not read %s: %s", what, r.Error)
	}

	return !r.OK
}

// onPHP runs operations in tooling/api-go/carry-over.php and gives each one's result.
func onPHP(t *testing.T, operations ...map[string]any) []json.RawMessage {
	t.Helper()
	input, err := json.Marshal(operations)
	if err != nil {
		t.Fatal(err)
	}
	command := osexec.Command("php", filepath.Join(tests.Root(), "tooling", "api-go", "carry-over.php"))
	command.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		t.Fatalf("PHP failed: %v\n%s%s", err, out, stderr.String())
	}
	var results []json.RawMessage
	if err := json.Unmarshal(out, &results); err != nil || len(results) != len(operations) {
		t.Fatalf("PHP answered %d results for %d operations (%v): %.500s", len(results), len(operations), err, out)
	}

	return results
}

func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("%v: %.500s", err, raw)
	}

	return value
}

func writtenByPHP(t *testing.T) phpWritten {
	t.Helper()

	return decode[phpWritten](t, onPHP(t, map[string]any{"op": "write"})[0])
}

// asPDO is a row as PHP's PostgreSQL driver hands it to a model: numbers and booleans
// as themselves, everything else as PostgreSQL writes it as text.
func asPDO(t *testing.T, client *laraveltest.Client, table, where string, args ...any) []map[string]any {
	t.Helper()
	columns, err := db.Select[struct {
		Name string `db:"column_name"`
		Type string `db:"data_type"`
	}](client.Context(), `select column_name, data_type from information_schema.columns
		where table_schema = 'public' and table_name = ? order by ordinal_position`, table)
	if err != nil {
		t.Fatal(err)
	}
	if len(columns) == 0 {
		t.Fatalf("public.%s has no columns", table)
	}
	var fields []string
	for _, column := range columns {
		value := `t."` + column.Name + `"`
		if !slices.Contains([]string{"boolean", "smallint", "integer", "bigint"}, column.Type) {
			value += "::text"
		}
		fields = append(fields, `'`+column.Name+`', `+value)
	}
	raw, err := db.Select[string](client.Context(), `select json_build_object(`+strings.Join(fields, ", ")+`)::text from public.`+table+` t where `+where+` order by 1`, args...)
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, text := range raw {
		rows = append(rows, decode[map[string]any](t, json.RawMessage(text)))
	}

	return rows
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

// The rows.

func carryPasswords(t *testing.T, written phpWritten) {
	const email = "admin@example.test"
	t.Run("PHP wrote, this build reads", func(t *testing.T) {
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
	})
	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		// At a deployment's cost, as the `hashed` cast writes it.
		client := tests.NewWithEnv(t, map[string]string{"BCRYPT_ROUNDS": "12"})
		hashed, err := authentication.HashPassword(client.Context(), "a password set on the Go build ✓")
		if err != nil {
			t.Fatal(err)
		}
		got := decode[struct {
			Check       phpRead `json:"check"`
			NeedsRehash phpRead `json:"needs_rehash"`
		}](t, onPHP(t, map[string]any{"op": "password", "plain": "a password set on the Go build ✓", "hash": hashed})[0])
		if !got.Check.Fail(t, "the hash") && string(got.Check.Value) != "true" {
			t.Errorf("PHP's Hash::check refuses this build's hash %.7s…", hashed)
		}
		if !got.NeedsRehash.Fail(t, "the hash's cost") && string(got.NeedsRehash.Value) != "false" {
			t.Errorf("PHP would hash this build's %.7s… again on the next sign-in", hashed)
		}
	})
}

// encryptedColumns are the encrypted columns this build reads and writes, by table and
// column, with the PHP cast that says their form. A column PHP adds fails the test until
// it is listed here, ported, and crossed.
var encryptedColumns = []string{
	"adapter_connections.secrets encrypted:array",
	"adapter_connections.write_secrets encrypted:array",
	"assistant_provider_keys.api_key encrypted",
	"device_adapter_credentials.password encrypted",
	"device_adapter_revisions.secret_snapshot encrypted:array",
	"device_adapter_tenants.ingress_admin_password encrypted",
	"device_adapter_tenants.runtime_token encrypted",
	"device_adapter_webhook_secrets.secret encrypted",
	"device_adapters.secrets encrypted:array",
	"integration_webhooks.secret encrypted",
	"push_devices.auth_token encrypted",
	"push_devices.endpoint encrypted",
	"push_devices.public_key encrypted",
	"push_devices.session_id encrypted",
	"sparkplug_connections.password encrypted",
	"sparkplug_gateways.password encrypted",
}

// sealAsThisBuild writes a column's value as this build's writers do: the text, or for
// an array cast PHP's JSON of it (php.EncodeStored), then the application's encryption.
func sealAsThisBuild(t *testing.T, client *laraveltest.Client, cast string, plain json.RawMessage) string {
	t.Helper()
	text := ""
	if cast == "encrypted" {
		text = decode[string](t, plain)
	} else {
		value, ok := php.Decode(plain)
		if !ok {
			t.Fatalf("%s is no JSON", plain)
		}
		text = php.EncodeStored(value, false)
	}
	sealed, err := crypt.EncryptString(client.Context(), text)
	if err != nil {
		t.Fatal(err)
	}

	return sealed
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

func carryEncryptedColumns(t *testing.T, written phpWritten) {
	var listed []string
	for _, column := range written.Encrypted {
		listed = append(listed, column.Table+"."+column.Column+" "+column.Cast)
	}
	for _, column := range listed {
		if !slices.Contains(encryptedColumns, column) {
			t.Errorf("the PHP application encrypts %s, which this build does not list: port it and add it to encryptedColumns", column)
		}
	}
	for _, column := range encryptedColumns {
		if !slices.Contains(listed, column) {
			t.Errorf("the PHP application no longer encrypts %s", column)
		}
	}

	t.Run("PHP wrote, this build reads", func(t *testing.T) {
		client := tests.New(t)
		for _, column := range written.Encrypted {
			got, err := openAsThisBuild(client, column.Cast, column.Stored)
			if err != nil {
				t.Errorf("%s.%s as PHP wrote it does not open: %v", column.Table, column.Column, err)
			} else if !sameJSON(t, got, column.Plain) {
				t.Errorf("%s.%s opens as %s, PHP wrote %s", column.Table, column.Column, php.Encode(got), column.Plain)
			}
		}
		// And every value the prepared database holds: this build opens what PHP's
		// model opens, to the same value. (The recorder also writes placeholders past the
		// casts, which neither opens.)
		var operations []map[string]any
		var values []string
		var columns []int
		for i, column := range written.Encrypted {
			stored, err := db.Select[string](client.Context(), `select "`+column.Column+`" from public.`+column.Table+` where "`+column.Column+`" is not null`)
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range stored {
				operations = append(operations, map[string]any{"op": "open", "model": column.Model, "column": column.Column, "stored": value})
				values, columns = append(values, value), append(columns, i)
			}
		}
		if len(operations) == 0 {
			t.Fatal("the prepared database holds no encrypted values")
		}
		opened := 0
		for i, result := range onPHP(t, operations...) {
			column := written.Encrypted[columns[i]]
			read := decode[phpRead](t, result)
			got, err := openAsThisBuild(client, column.Cast, values[i])
			switch {
			case read.OK != (err == nil):
				t.Errorf("a value of %s.%s: PHP opens it %v (%s), this build %v (%v)", column.Table, column.Column, read.OK, read.Error, err == nil, err)
			case read.OK && !sameJSON(t, got, read.Value):
				t.Errorf("a value of %s.%s opens as %s here, %s on PHP", column.Table, column.Column, php.Encode(got), read.Value)
			case read.OK:
				opened++
			}
		}
		t.Logf("of the %d encrypted values in the prepared database, both open the same %d", len(operations), opened)
	})

	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		client := tests.New(t)
		var operations []map[string]any
		for _, column := range written.Encrypted {
			operations = append(operations, map[string]any{"op": "open", "model": column.Model, "column": column.Column,
				"stored": sealAsThisBuild(t, client, column.Cast, column.Plain)})
		}
		for i, result := range onPHP(t, operations...) {
			column := written.Encrypted[i]
			read := decode[phpRead](t, result)
			if read.Fail(t, column.Table+"."+column.Column) {
				continue
			}
			if got, ok := php.Decode(read.Value); !ok || !sameJSON(t, got, column.Plain) {
				t.Errorf("PHP reads %s.%s as %s, this build wrote %s", column.Table, column.Column, read.Value, column.Plain)
			}
		}
	})
}

func carryTwoStep(t *testing.T, written phpWritten) {
	t.Run("PHP wrote, this build reads", func(t *testing.T) {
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
	})

	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		client := tests.NewWithEnv(t, map[string]string{"SESSION_DRIVER": "database"})
		browser := tests.NewBrowser(t, client.Client)
		browser.Replay("setup.login.csrf-cookie")
		browser.Replay("setup.login")
		browser.Replay("setup.confirm-password")
		secret := started(t, client, "setup.start", browser.Send(http.MethodPost, setupPath, nil, nil))
		confirmed := browser.Send(http.MethodPost, setupPath+"/confirm", map[string]any{"code": codeFor(t, client, secret, 0)}, nil)
		codes := decode[struct {
			Codes []string `json:"recovery_codes"`
		}](t, json.RawMessage(confirmed.Body)).Codes
		if confirmed.Status != http.StatusOK || len(codes) != 8 {
			t.Fatalf("confirming two-step sign-in: %d %s", confirmed.Status, confirmed.Body)
		}
		stored := value[struct {
			Secret string `db:"two_factor_secret"`
			Codes  string `db:"two_factor_recovery_codes"`
		}](t, client, `select two_factor_secret, two_factor_recovery_codes from public.users where email = ?`, setupEmail)

		// PHP checks the code against its own clock.
		got := decode[struct {
			Secret phpRead `json:"secret"`
			Codes  phpRead `json:"codes"`
			Code   phpRead `json:"code"`
		}](t, onPHP(t, map[string]any{"op": "two_step", "secret": stored.Secret, "codes": stored.Codes, "code": totp(t, secret, time.Now())})[0])
		if !got.Secret.Fail(t, "the secret") && decode[string](t, got.Secret.Value) != secret {
			t.Errorf("PHP opens the secret as %s, this build set up %q", got.Secret.Value, secret)
		}
		if !got.Codes.Fail(t, "the recovery codes") && !slices.Equal(decode[[]string](t, got.Codes.Value), codes) {
			t.Errorf("PHP reads the recovery codes as %s, this build issued %q", got.Codes.Value, codes)
		}
		if !got.Code.Fail(t, "the code") && string(got.Code.Value) != "true" {
			t.Errorf("PHP's Fortify refuses the authenticator's code for the secret this build set up")
		}
	})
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

type passkeyRecord struct {
	ID         string `json:"id"`
	UserHandle string `json:"user_handle"`
	Counter    int64  `json:"counter"`
	Type       string `json:"type"`
	AAGUID     string `json:"aaguid"`
	PublicKey  string `json:"public_key"`
}

func carryPasskeys(t *testing.T, _ phpWritten) {
	// What PHP stored when the recorder added the software passkey.
	var recorded struct {
		Passkeys []struct {
			CredentialID string          `json:"credential_id"`
			Credential   json.RawMessage `json:"credential"`
		} `json:"passkeys"`
	}
	if err := json.Unmarshal(tests.Recorded(t, "passkeys.store.effects").Response.Body, &recorded); err != nil || len(recorded.Passkeys) != 1 {
		t.Fatalf("the recorded passkey: %v %+v", err, recorded)
	}

	t.Run("PHP wrote, this build reads", func(t *testing.T) {
		// Signing in with it here: Test_v1_auth_passkeys_APasskeyAddedOnPHPSignsInHere.
		Test_v1_auth_passkeys_APasskeyAddedOnPHPSignsInHere(t)
	})

	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		client := tests.New(t)
		session := tests.NewBrowser(t, client.Client)
		session.Replay("passkeys.add.login.csrf-cookie")
		session.Replay("passkeys.add.login")
		session.Replay("passkeys.add.confirm-password")
		options := passkeyOptions(t, "passkeys.add.options", session.Send(http.MethodGet, addPasskeyOptions, nil, nil))
		if res := session.Send(http.MethodPost, addPasskey, map[string]any{"name": "Carried", "credential": authenticator(t, nil, "register", options)}, nil); res.Status != http.StatusCreated {
			t.Fatalf("adding the passkey: %d %s", res.Status, res.Body)
		}
		stored := value[struct {
			ID         string `db:"credential_id"`
			Credential string `db:"credential"`
		}](t, client, `select p.credential_id, p.credential::text as credential from public.passkeys p join public.users u on u.id = p.user_id where u.email = ?`, passkeyEmail)

		results := onPHP(t, map[string]any{"op": "passkey", "credential": stored.Credential}, map[string]any{"op": "passkey", "credential": string(recorded.Passkeys[0].Credential)})
		mine, theirs := decode[phpRead](t, results[0]), decode[phpRead](t, results[1])
		if mine.Fail(t, "the passkey this build stored") || theirs.Fail(t, "the passkey PHP stored") {
			return
		}
		got, want := decode[passkeyRecord](t, mine.Value), decode[passkeyRecord](t, theirs.Value)
		if got.ID != stored.ID {
			t.Errorf("PHP reads the credential's id as %q, the row has %q", got.ID, stored.ID)
		}
		// The same passkey for the same person: PHP reads the same record from both.
		if got != want {
			t.Errorf("PHP reads this build's passkey as %+v, its own as %+v", got, want)
		}
	})
}

func carryTokens(t *testing.T, written phpWritten) {
	t.Run("PHP wrote, this build reads", func(t *testing.T) {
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
	})

	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		client := tests.NewWithEnv(t, map[string]string{"IOT_PARTNER_CONNECTIONS_ENABLED": "true"})
		exec(t, client, recordedSQL(t, "apps.manage-setup"))
		manager := tests.NewBrowser(t, client.Client)
		manager.Replay("apps.manage.login.csrf-cookie")
		manager.Replay("apps.manage.login")
		rotate := tests.Recorded(t, "apps.manage.rotate").Request.Path
		uuid := regexp.MustCompile(`applications/([0-9a-f-]{36})/`).FindStringSubmatch(rotate)
		if uuid == nil {
			t.Fatalf("no application in %s", rotate)
		}
		revision := value[int64](t, client, `select revision from public.integration_applications where uuid = ?`, uuid[1])
		res := manager.Send(http.MethodPost, rotate, map[string]any{"revision": revision, "abilities": []string{"devices:read"}, "expires_in_days": 30}, nil)
		issued := decode[struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}](t, json.RawMessage(res.Body))
		if res.Status != http.StatusCreated || issued.Data.Token == "" {
			t.Fatalf("issuing a token: %d %s", res.Status, res.Body)
		}
		id, _, _ := strings.Cut(issued.Data.Token, "|")
		rows := asPDO(t, client, "personal_access_tokens", "id = ?", id)
		read := decode[phpRead](t, onPHP(t, map[string]any{"op": "token", "plain": issued.Data.Token, "row": rows[0], "ability": "devices:read"})[0])
		if read.Fail(t, "the token") {
			return
		}
		found := decode[*struct {
			ID            int64    `json:"id"`
			TokenableType string   `json:"tokenable_type"`
			Abilities     []string `json:"abilities"`
			Can           bool     `json:"can"`
			ExpiresAt     *string  `json:"expires_at"`
		}](t, read.Value)
		if found == nil {
			t.Fatalf("PHP's findToken does not find the token this build issued")
		}
		if strconv.FormatInt(found.ID, 10) != id || found.TokenableType != php.IntegrationApplication || !found.Can || found.ExpiresAt == nil {
			t.Errorf("PHP reads this build's token as %+v", *found)
		}
	})
}

func carryOAuth(t *testing.T, _ phpWritten) {
	// Both directions are Test_passport_token's "a refresh token PHP issued" and "PHP
	// opens what this build issued", run here as they run there.
	Test_passport_token(t)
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

func carryClassNames(t *testing.T, _ phpWritten) {
	names := classNamesWritten(t)
	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		// Every class name this build stores is a model of the PHP application, so its
		// morph relations resolve.
		for _, class := range decode[[]struct {
			Name  string `json:"name"`
			Model bool   `json:"model"`
		}](t, onPHP(t, map[string]any{"op": "classes", "names": names})[0]) {
			if !class.Model {
				t.Errorf("this build names %s, which is no model of the PHP application", class.Name)
			}
		}
	})
	t.Run("PHP wrote, this build reads", func(t *testing.T) {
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
	})
}

func carryActivity(t *testing.T, _ phpWritten) {
	t.Run("PHP wrote, this build reads", func(t *testing.T) {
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
	})
	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		client := tests.New(t)
		last := value[int64](t, client, `select coalesce(max(id), 0) from public.activity_log`)
		// A person uses up a recovery code: the log records it against them.
		sealed, err := authentication.SealRecoveryCodes(client.Context(), []string{"aaaaaaaaaa-bbbbbbbbbb", "cccccccccc-dddddddddd"})
		if err != nil {
			t.Fatal(err)
		}
		exec(t, client, `update public.users set two_factor_recovery_codes = ? where email = 'twostep@example.test'`, sealed)
		browser := pendingFor(t, client, "two-step.recovery.login")
		browser.Replay("two-step.recovery-code")

		rows := asPDO(t, client, "activity_log", "id > ?", last)
		if len(rows) == 0 {
			t.Fatal("this build logged nothing")
		}
		for i, read := range decode[[]phpRead](t, onPHP(t, map[string]any{"op": "rows", "model": `App\Domain\Audit\Models\Activity`, "rows": rows})[0]) {
			read.Fail(t, fmt.Sprintf("the log entry %v (%v)", rows[i]["id"], rows[i]["event"]))
		}
		t.Logf("PHP reads the %d entries this build logged", len(rows))
	})
}

// billingModels are the PHP application's models of the billing tables, and the billing
// package's, by table.
var billingModels = map[string]string{
	"billing_accounts":            `App\Domain\Billing\Models\BillingAccount`,
	"billing_account_assignments": `App\Domain\Billing\Models\BillingAccountAssignment`,
	"billing_plans":               `App\Domain\Billing\Models\BillingPlan`,
	"billing_plan_allowances":     `App\Domain\Billing\Models\PlanAllowance`,
	"billing_plan_assignments":    `App\Domain\Billing\Models\PlanAssignment`,
	"billing_allowance_overrides": `App\Domain\Billing\Models\AllowanceOverride`,
	"billing_invoices":            `App\Domain\Billing\Models\Invoice`,
	"billing_invoice_lines":       `App\Domain\Billing\Models\InvoiceLine`,
	"billing_credit_notes":        `App\Domain\Billing\Models\CreditNote`,
	"billing_payments":            `App\Domain\Billing\Models\Payment`,
	"billing_tax_rates":           `App\Domain\Billing\Models\TaxRate`,
	"subscriptions":               `Laravel\Cashier\Subscription`,
	"subscription_items":          `Laravel\Cashier\SubscriptionItem`,
}

func carryBilling(t *testing.T, _ phpWritten) {
	t.Run("PHP wrote, this build reads", func(t *testing.T) {
		// Platform staff's changes to accounts PHP set up and billed, replayed: their
		// answers are PHP's, and so is what they leave.
		Test_v1_admin_billing_accounts_changes(t)
	})
	t.Run("this build wrote, PHP reads", func(t *testing.T) {
		client, _ := billingGroup(t, "billing-changes", true)
		read := 0
		tables := make([]string, 0, len(billingModels))
		for table := range billingModels {
			tables = append(tables, table)
		}
		slices.Sort(tables)
		for _, table := range tables {
			if !value[bool](t, client, `select to_regclass(?) is not null`, "public."+table) {
				t.Logf("public.%s does not exist: the PHP application has not made it", table)

				continue
			}
			rows := asPDO(t, client, table, "true")
			if len(rows) == 0 {
				continue
			}
			for i, result := range decode[[]phpRead](t, onPHP(t, map[string]any{"op": "rows", "model": billingModels[table], "rows": rows})[0]) {
				result.Fail(t, fmt.Sprintf("%s row %v", table, rows[i]["id"]))
			}
			read += len(rows)
		}
		if read == 0 {
			t.Fatal("no billing rows to read")
		}
		t.Logf("PHP's models read the %d rows of the billing tables", read)
	})
}

func carrySessionsApart(t *testing.T, _ phpWritten) {
	client := tests.New(t)
	for _, table := range []string{"sessions", "cache", "cache_locks", "jobs", "failed_jobs", "job_batches"} {
		if !value[bool](t, client, `select to_regclass('api_go.`+table+`') is not null and to_regclass('public.`+table+`') is not null`) {
			t.Errorf("%s: each application should have its own, in api_go and public", table)
		}
	}
	// A PHP session's cookie signs no one in here.
	browser := tests.NewBrowser(t, client.Client)
	browser.Hold("laravel_session", "a-session-the-php-application-issued")
	if res := browser.Send(http.MethodGet, "/api/v1/me", nil, nil); res.Status != http.StatusUnauthorized {
		t.Errorf("a PHP session cookie answered %d", res.Status)
	}
}
