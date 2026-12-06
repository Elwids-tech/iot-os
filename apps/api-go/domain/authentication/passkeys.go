package authentication

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// Passkeys (spec 034, FR-016 to FR-019) as the PHP application runs them with
// laravel/passkeys and web-auth/webauthn-lib: options kept in the session for the
// answer, "none" attestation, ES256 or RS256, user verification required, and the
// credential stored in the PHP library's own JSON, so a passkey added on either build
// signs in on the other (T045). The ceremonies are checked by go-webauthn's `protocol`
// package; what is stored, what is refused and in which words are the PHP
// application's.

const (
	registrationKey = "passkey.registration_options"
	verificationKey = "passkey.verification_options"
	// passkeyTimeout is `passkeys.timeout`, in milliseconds.
	passkeyTimeout = 60000

	nameMessage       = "Give the passkey a name of 1 to 60 characters."
	invalidFormat     = "Invalid credential format."
	registrationGone  = "Passkey registration session expired. Please try again."
	verificationGone  = "Passkey verification session expired. Please try again."
	unableToRegister  = "Unable to register passkey. Please try again."
	alreadyRegistered = "Unable to register this passkey."
	unableToVerify    = "Unable to verify passkey. Please try again."
	notRecognized     = "Passkey not recognized. It may have been removed from your account."
	handleBroken      = "This passkey can no longer be used. Please remove it from your account and register a new one."
)

// PasskeysLimiter is the PHP application's `passkeys` limiter: six a minute for each
// route, per signed-in person, or per address before sign-in.
var PasskeysLimiter = api.Throttle{
	Name: "passkeys",
	Rules: []api.Rule{api.PerMinute(6, "ip", func(r *web.Request) string {
		route := r.Method + " " + r.URL.Path
		if user := Current(r); user != nil {
			return "user:" + route + "|" + strconv.FormatInt(user.ID, 10)
		}

		return "ip:" + route + "|" + r.IP()
	})},
}

// PasskeysAvailable is EnsurePasskeysAvailable: passkey routes are not found where
// browsers would not offer passkeys.
type PasskeysAvailable struct{}

func (PasskeysAvailable) Handle(r *web.Request, next web.Next) *web.Response {
	if !passkeysAvailable(settings.From(r)) {
		return api.Message(http.StatusNotFound, "")
	}

	return next(r)
}

// ceremony is what the session keeps between the options and the answer.
type ceremony struct {
	Challenge    string   `json:"challenge"`
	RelyingParty string   `json:"rp"`
	UserHandle   string   `json:"user_handle,omitempty"`
	Allowed      []string `json:"allowed,omitempty"`
}

type descriptor struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// PasskeyOptions are the creation options for the signed-in person
// (`v1.me.passkeys.options`). Passkeys they already have on this domain are excluded.
func PasskeyOptions(r *web.Request) *web.Response {
	user := Current(r)
	deployment := settings.From(r)
	party := deployment.PasskeyRelyingParty
	challenge, err := newChallenge()
	if err != nil {
		return web.Fail(err)
	}
	excluded, err := passkeysHere(r, user.ID, party)
	if err != nil {
		return web.Fail(err)
	}
	handle := userHandle(deployment, user.ID)
	r.Session().Put(registrationKey, ceremony{Challenge: challenge, RelyingParty: party, UserHandle: handle})

	type entity struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}
	type person struct {
		Name        string `json:"name"`
		ID          string `json:"id"`
		DisplayName string `json:"displayName"`
	}
	type parameter struct {
		Type string `json:"type"`
		Alg  int    `json:"alg"`
	}
	type selection struct {
		RequireResidentKey bool   `json:"requireResidentKey"`
		UserVerification   string `json:"userVerification"`
		ResidentKey        string `json:"residentKey"`
	}

	return web.JSON(map[string]any{"options": struct {
		RP                     entity       `json:"rp"`
		User                   person       `json:"user"`
		Challenge              string       `json:"challenge"`
		PubKeyCredParams       []parameter  `json:"pubKeyCredParams"`
		Timeout                int          `json:"timeout"`
		ExcludeCredentials     []descriptor `json:"excludeCredentials"`
		AuthenticatorSelection selection    `json:"authenticatorSelection"`
		Attestation            string       `json:"attestation"`
	}{
		RP:                     entity{Name: party, ID: party},
		User:                   person{Name: user.Email, ID: base64url([]byte(handle)), DisplayName: user.Name},
		Challenge:              challenge,
		PubKeyCredParams:       []parameter{{"public-key", -7}, {"public-key", -257}},
		Timeout:                passkeyTimeout,
		ExcludeCredentials:     excluded,
		AuthenticatorSelection: selection{RequireResidentKey: true, UserVerification: "required", ResidentKey: "required"},
		Attestation:            "none",
	}})
}

// SignInPasskeyOptions are the request options for a passkey sign-in
// (`v1.auth.passkeys.options`): no credentials named, so the browser offers each one
// it holds for this site.
func SignInPasskeyOptions(r *web.Request) *web.Response {
	return requestOptions(r, nil)
}

// ConfirmPasskeyOptions are the request options to confirm the signed-in person
// (`v1.auth.confirm-passkey.options`): their passkeys on this domain.
func ConfirmPasskeyOptions(r *web.Request) *web.Response {
	allowed, err := passkeysHere(r, Current(r).ID, settings.From(r).PasskeyRelyingParty)
	if err != nil {
		return web.Fail(err)
	}

	return requestOptions(r, allowed)
}

func requestOptions(r *web.Request, allowed []descriptor) *web.Response {
	party := settings.From(r).PasskeyRelyingParty
	challenge, err := newChallenge()
	if err != nil {
		return web.Fail(err)
	}
	kept := ceremony{Challenge: challenge, RelyingParty: party}
	for _, credential := range allowed {
		kept.Allowed = append(kept.Allowed, credential.ID)
	}
	r.Session().Put(verificationKey, kept)
	if allowed == nil {
		allowed = []descriptor{}
	}

	return web.JSON(map[string]any{"options": struct {
		Challenge        string       `json:"challenge"`
		Timeout          int          `json:"timeout"`
		RPID             string       `json:"rpId"`
		AllowCredentials []descriptor `json:"allowCredentials"`
		UserVerification string       `json:"userVerification"`
	}{challenge, passkeyTimeout, party, allowed, "required"}})
}

// AddPasskey adds a passkey to the signed-in person (`v1.me.passkeys.store`). It does
// not end their other sign-ins; it mails them and writes an activity entry that names
// the passkey and holds nothing of the credential.
func AddPasskey(r *web.Request) *web.Response {
	user := Current(r)
	fields := trimmed(input(r))
	invalid := &api.Invalid{}
	name, isText := fields["name"].(string)
	switch {
	case !filled(fields["name"]):
		invalid.Add("name", nameMessage)
	case !isText:
		invalid.Add("name", "The name field must be a string.")
	case utf8.RuneCountInString(name) > 60:
		invalid.Add("name", nameMessage)
	}
	credentialRules(invalid, fields)
	if invalid.Any() {
		return invalid.Response()
	}
	raw, kind := credentialOf(fields)
	if kind == "" {
		return api.Refused("credential", invalidFormat)
	}

	session := r.Session()
	kept, ok := session.Value[ceremony](registrationKey)
	session.Forget(registrationKey)
	if !ok {
		return api.Refused("credential", registrationGone)
	}
	if kind != "attestation" {
		return api.Refused("credential", unableToRegister)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(raw)
	if err != nil {
		return api.Refused("credential", invalidFormat)
	}
	deployment := settings.From(r)
	// The PHP application lets the library's refusal through as a server error.
	_, err = parsed.Verify(kept.Challenge, kept.RelyingParty, deployment.PasskeyOrigins, nil, nil,
		protocol.TopOriginDefaultVerificationMode, false, true, true, nil,
		[]protocol.CredentialParameter{{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256}, {Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgRS256}},
		protocol.AttestationPolicy{}, protocol.SignaturePolicy{})
	if format := parsed.Response.AttestationObject.Format; err == nil && format != "none" {
		err = fmt.Errorf("attestation %q where none was asked for", format)
	}
	if err != nil {
		r.Report(fmt.Errorf("passkey registration refused: %w", err))

		return api.ServerError()
	}

	authData := parsed.Response.AttestationObject.AuthData
	credentialID := base64url(authData.AttData.CredentialID)
	transports := []string{}
	for _, transport := range parsed.Response.Transports {
		transports = append(transports, string(transport))
	}
	record := credentialRecord{
		PublicKeyCredentialID: credentialID,
		Type:                  "public-key",
		Transports:            transports,
		AttestationType:       "none",
		TrustPath:             json.RawMessage(`[]`),
		AAGUID:                aaguid(authData.AttData.AAGUID),
		CredentialPublicKey:   base64url(authData.AttData.CredentialPublicKey),
		UserHandle:            base64url([]byte(kept.UserHandle)),
		Counter:               int64(authData.Counter),
		BackupEligible:        pointer(authData.Flags.HasBackupEligible()),
		BackupStatus:          pointer(authData.Flags.HasBackupState()),
		UVInitialized:         pointer(authData.Flags.HasUserVerified()),
	}
	stored, err := json.Marshal(record)
	if err != nil {
		return web.Fail(err)
	}

	var added *passkey
	refused := false
	err = db.Transaction(r, func(ctx context.Context) error {
		taken, err := db.Select[int](ctx, `select 1 from public.passkeys where credential_id = ? limit 1`, credentialID)
		if err != nil {
			return err
		}
		if len(taken) > 0 {
			refused = true

			return nil
		}
		at := now(ctx)
		rows, err := db.Select[passkey](ctx, `insert into public.passkeys (user_id, name, credential_id, credential, relying_party_id, created_at, updated_at)
			values (?, ?, ?, ?::json, ?, ?, ?) returning id, name, relying_party_id, created_at, last_used_at`,
			user.ID, name, credentialID, string(stored), strings.ToLower(kept.RelyingParty), at, at)
		if err != nil {
			return err
		}
		added = &rows[0]

		return RecordSecurityChange(ctx, user, PasskeyAdded, &user.ID, SecurityDetails{Name: name})
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused {
		return api.Refused("credential", alreadyRegistered)
	}

	return web.JSON(map[string]any{"data": added.resource(r, deployment)}).WithStatus(http.StatusCreated)
}

// SignInWithPasskey signs in with a passkey alone (`v1.auth.passkeys`). It counts as
// both steps, so it also finishes a pending password sign-in, which it replaces.
func SignInWithPasskey(r *web.Request) *web.Response {
	fields := trimmed(input(r))
	remember, refused := passkeyAnswer(fields)
	if refused != nil {
		return refused
	}
	found, refused := verifyPasskey(r, fields, nil)
	if refused != nil {
		return refused
	}
	user, err := Users{}.Find(r, strconv.FormatInt(found.UserID, 10))
	if err != nil {
		return web.Fail(err)
	}
	if user == nil {
		return api.Refused("credential", "Unable to sign in with this account.")
	}
	r.Session().Forget(pendingKey)

	return completeSignIn(r, user, remember, func() *web.Response { return accountOf(r, user) })
}

// ConfirmWithPasskey confirms the signed-in person with one of their passkeys, as
// their password would (`v1.auth.confirm-passkey`).
func ConfirmWithPasskey(r *web.Request) *web.Response {
	fields := trimmed(input(r))
	if _, refused := passkeyAnswer(fields); refused != nil {
		return refused
	}
	user := Current(r)
	if _, refused := verifyPasskey(r, fields, user); refused != nil {
		return refused
	}
	r.Session().Put(confirmedAtKey, date.Now(r).Unix())

	return web.JSON(map[string]bool{"confirmed": true})
}

// RemovePasskey removes one of the signed-in person's passkeys
// (`v1.me.passkeys.destroy`). It stays possible where passkeys cannot be used any more.
func RemovePasskey(r *web.Request) *web.Response {
	named := r.PathValue("passkey")
	rows, err := db.Select[struct {
		ID     int64
		UserID int64
		Name   string
	}](r, `select id, user_id, name from public.passkeys where id = ?`, named)
	if err != nil {
		return web.Fail(err)
	}
	// The route's binding answers before the confirmation is asked for.
	if len(rows) == 0 {
		return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.Passkey+"] "+named))
	}
	if refused := (PasswordConfirmed{}).Handle(r, func(*web.Request) *web.Response { return nil }); refused != nil {
		return refused
	}
	user := Current(r)
	// Only the owner can address a passkey; anyone else's is not found.
	if rows[0].UserID != user.ID {
		return api.Message(http.StatusNotFound, "")
	}
	err = db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `delete from public.passkeys where id = ?`, rows[0].ID); err != nil {
			return err
		}

		return RecordSecurityChange(ctx, user, PasskeyRemoved, &user.ID, SecurityDetails{Name: rows[0].Name})
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// passkeyAnswer checks a sign-in or confirmation: the credential, and whether to keep
// the browser signed in.
func passkeyAnswer(fields map[string]any) (remember bool, refused *web.Response) {
	invalid := &api.Invalid{}
	credentialRules(invalid, fields)
	if value, present := fields["remember"]; present && value != nil {
		is, known := boolean(value)
		if !known {
			invalid.Add("remember", "The remember field must be true or false.")
		}
		remember = is
	}
	if invalid.Any() {
		return false, invalid.Response()
	}

	return remember, nil
}

// verifyPasskey checks an assertion against the options kept in the session and the
// stored credential, records the use and gives the passkey. person, when set, must own
// the passkey.
func verifyPasskey(r *web.Request, fields map[string]any, person *User) (*storedPasskey, *web.Response) {
	raw, kind := credentialOf(fields)
	if kind == "" {
		return nil, api.Refused("credential", invalidFormat)
	}
	session := r.Session()
	kept, ok := session.Value[ceremony](verificationKey)
	session.Forget(verificationKey)
	if !ok {
		return nil, api.Refused("credential", verificationGone)
	}
	if kind != "assertion" {
		return nil, api.Refused("credential", unableToVerify)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(raw)
	if err != nil {
		return nil, api.Refused("credential", invalidFormat)
	}

	var found *storedPasskey
	var refusal string
	err = db.Transaction(r, func(ctx context.Context) error {
		rows, err := db.Select[storedPasskey](ctx, `select id, user_id, credential::text as credential from public.passkeys
			where credential_id = ? and relying_party_id = ? for update`, base64url(parsed.RawID), strings.ToLower(kept.RelyingParty))
		if err != nil {
			return err
		}
		if len(rows) == 0 || (person != nil && rows[0].UserID != person.ID) {
			refusal = notRecognized

			return nil
		}
		var record credentialRecord
		if err := json.Unmarshal([]byte(rows[0].Credential), &record); err != nil {
			return err
		}
		if refusal = checkAssertion(parsed, kept, record, settings.From(ctx)); refusal != "" {
			return nil
		}

		// What the authenticator says now, as the PHP library keeps it.
		authData := parsed.Response.AuthenticatorData
		record.Counter = int64(authData.Counter)
		if record.BackupEligible == nil {
			record.BackupEligible = pointer(authData.Flags.HasBackupEligible())
		}
		record.BackupStatus = pointer(authData.Flags.HasBackupState())
		if record.UVInitialized != nil && !*record.UVInitialized {
			record.UVInitialized = pointer(authData.Flags.HasUserVerified())
		}
		stored, err := json.Marshal(record)
		if err != nil {
			return err
		}
		at := now(ctx)
		if _, err := db.Exec(ctx, `update public.passkeys set credential = ?::json, last_used_at = ?, updated_at = ? where id = ?`,
			string(stored), at, at, rows[0].ID); err != nil {
			return err
		}
		found = &rows[0]

		return nil
	})
	if err != nil {
		return nil, web.Fail(err)
	}
	if refusal != "" {
		return nil, api.Refused("credential", refusal)
	}

	return found, nil
}

// checkAssertion runs the request ceremony's checks in the PHP library's order, and
// gives the refusal's words, or "".
func checkAssertion(parsed *protocol.ParsedCredentialAssertionData, kept ceremony, record credentialRecord, deployment *settings.Settings) string {
	id := base64url(parsed.RawID)
	if len(kept.Allowed) > 0 && !slices.Contains(kept.Allowed, id) {
		return unableToVerify
	}
	handle, err := fromBase64url(record.UserHandle)
	if err != nil {
		return unableToVerify
	}
	if given := parsed.Response.UserHandle; len(given) > 0 && !hmac.Equal(given, handle) {
		return handleBroken
	}
	key, err := fromBase64url(record.CredentialPublicKey)
	if err != nil {
		return unableToVerify
	}
	if err := parsed.Verify(kept.Challenge, kept.RelyingParty, "", deployment.PasskeyOrigins, nil, nil,
		protocol.TopOriginDefaultVerificationMode, false, true, true, key, protocol.SignaturePolicy{}); err != nil {
		return unableToVerify
	}
	flags := parsed.Response.AuthenticatorData.Flags
	if !flags.HasBackupEligible() && flags.HasBackupState() {
		return unableToVerify
	}
	if record.BackupEligible != nil && flags.HasBackupEligible() != *record.BackupEligible {
		return unableToVerify
	}
	if counter := int64(parsed.Response.AuthenticatorData.Counter); (counter != 0 || record.Counter != 0) && counter <= record.Counter {
		return unableToVerify
	}

	return ""
}

// credentialRules are laravel/passkeys' rules for `credential`, in their order.
func credentialRules(invalid *api.Invalid, fields map[string]any) {
	credential := fields["credential"]
	switch {
	case !filled(credential):
		invalid.Add("credential", "The credential field is required.")
	case !isArray(credential):
		invalid.Add("credential", "The credential field must be an array.")
	}
	object, _ := credential.(map[string]any)
	for _, part := range []string{"id", "rawId", "type", "response"} {
		attribute := "credential." + part
		shown := "credential." + map[string]string{"rawId": "raw id"}[part]
		if part != "rawId" {
			shown = attribute
		}
		value := object[part]
		if text, isText := value.(string); isText && strings.TrimSpace(text) == "" {
			value = nil
		}
		if !filled(value) {
			invalid.Add(attribute, "The "+shown+" field is required.")

			continue
		}
		switch part {
		case "response":
			if !isArray(value) {
				invalid.Add(attribute, "The "+shown+" field must be an array.")
			}
		default:
			text, isText := value.(string)
			if !isText {
				invalid.Add(attribute, "The "+shown+" field must be a string.")
			}
			if part == "type" && text != "public-key" {
				invalid.Add(attribute, "The selected "+shown+" is invalid.")
			}
		}
	}
}

func isArray(value any) bool {
	switch value.(type) {
	case map[string]any, []any:
		return true
	}

	return false
}

// credentialOf gives the credential as the browser sent it, and which answer it is:
// "attestation", "assertion", or "" for one the PHP library cannot read.
func credentialOf(fields map[string]any) ([]byte, string) {
	credential, _ := fields["credential"].(map[string]any)
	response, _ := credential["response"].(map[string]any)
	raw, err := json.Marshal(credential)
	if err != nil || response == nil {
		return nil, ""
	}
	if _, isText := response["clientDataJSON"].(string); !isText {
		return nil, ""
	}
	switch {
	case response["attestationObject"] != nil:
		if _, err := protocol.ParseCredentialCreationResponseBytes(raw); err != nil {
			return nil, ""
		}

		return raw, "attestation"
	case response["authenticatorData"] != nil && response["signature"] != nil:
		if _, err := protocol.ParseCredentialRequestResponseBytes(raw); err != nil {
			return nil, ""
		}

		return raw, "assertion"
	}

	return nil, ""
}

// credentialRecord is web-auth/webauthn-lib's CredentialRecord as its serializer
// writes it, field for field and in its order; laravel/passkeys stores it in
// `passkeys.credential`.
type credentialRecord struct {
	PublicKeyCredentialID string          `json:"publicKeyCredentialId"`
	Type                  string          `json:"type"`
	Transports            []string        `json:"transports"`
	AttestationType       string          `json:"attestationType"`
	TrustPath             json.RawMessage `json:"trustPath"`
	AAGUID                string          `json:"aaguid"`
	CredentialPublicKey   string          `json:"credentialPublicKey"`
	UserHandle            string          `json:"userHandle"`
	Counter               int64           `json:"counter"`
	OtherUI               json.RawMessage `json:"otherUI,omitempty"`
	BackupEligible        *bool           `json:"backupEligible,omitempty"`
	BackupStatus          *bool           `json:"backupStatus,omitempty"`
	UVInitialized         *bool           `json:"uvInitialized,omitempty"`
}

type storedPasskey struct {
	ID         int64
	UserID     int64
	Credential string
}

type passkey struct {
	ID             int64
	Name           string
	RelyingPartyID string
	CreatedAt      *time.Time
	LastUsedAt     *time.Time
}

// passkeysHere are the person's passkeys made on this domain, as descriptors.
func passkeysHere(ctx context.Context, user int64, party string) ([]descriptor, error) {
	ids, err := db.Select[string](ctx, `select credential_id from public.passkeys where user_id = ? and relying_party_id = ? order by id`,
		user, strings.ToLower(party))
	if err != nil {
		return nil, err
	}
	found := []descriptor{}
	for _, id := range ids {
		// The id as the PHP library writes it again: decoded and encoded once more.
		raw, err := fromBase64url(id)
		if err != nil {
			continue
		}
		found = append(found, descriptor{Type: "public-key", ID: base64url(raw)})
	}

	return found, nil
}

// userHandle is laravel/passkeys' handle for a person: an HMAC of their table and key.
func userHandle(deployment *settings.Settings, user int64) string {
	mac := hmac.New(sha256.New, []byte(deployment.PasskeyUserHandleSecret))
	mac.Write([]byte("users|" + strconv.FormatInt(user, 10)))

	return hex.EncodeToString(mac.Sum(nil))
}

func newChallenge() (string, error) {
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return "", err
	}

	return base64url(challenge), nil
}

func base64url(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

// fromBase64url reads base64 as the PHP library does: URL-safe or standard, padded or
// not.
func fromBase64url(text string) ([]byte, error) {
	text = strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(text), "=")

	return base64.RawURLEncoding.DecodeString(text)
}

// aaguid writes the authenticator's AAGUID as a UUID.
func aaguid(raw []byte) string {
	if len(raw) != 16 {
		raw = make([]byte, 16)
	}
	text := hex.EncodeToString(raw)

	return text[0:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}

func pointer[T any](value T) *T { return &value }

// resource is the passkey as the security page and the PHP PasskeyResource show it.
func (p passkey) resource(ctx context.Context, deployment *settings.Settings) map[string]any {
	return map[string]any{
		"id":               p.ID,
		"name":             p.Name,
		"relying_party_id": p.RelyingPartyID,
		"usable_here":      p.RelyingPartyID == strings.ToLower(deployment.PasskeyRelyingParty),
		"created_at":       zuluOrNull(ctx, p.CreatedAt),
		"last_used_at":     zuluOrNull(ctx, p.LastUsedAt),
	}
}
