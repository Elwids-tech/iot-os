package routes

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/adapters"
	"app/domain/administration"
	"app/domain/agents"
	"app/domain/assistant"
	"app/domain/authentication"
	"app/domain/billing"
	"app/domain/branding"
	"app/domain/brands"
	"app/domain/dashboards"
	"app/domain/devicemoves"
	"app/domain/devices"
	"app/domain/entities"
	"app/domain/firmware"
	"app/domain/geospatial"
	"app/domain/help"
	"app/domain/integrations"
	"app/domain/placements"
	"app/domain/platformsettings"
	"app/domain/profiles"
	"app/domain/reports"
	"app/domain/signin"
	"app/domain/signup"
	"app/domain/thresholds"
	"app/domain/tickets"
	"app/support/api"
	"app/support/input"
)

// Operation is one operation of the public contract as this build serves it: the
// route, and what guards it. The table below is both what registers the routes and
// what the progress check compares with the contract (tooling/api-conformance.mjs),
// so what is declared is what runs.
type Operation struct {
	Method string
	// Path is the contract's path, under /api.
	Path string
	// Pattern, when set, is what the router matches in Path's place: a path the router
	// cannot tell from another's (`candidates/activations/{batch}` beside
	// `candidates/{candidate}/last-report`) is matched by a wider one its handler narrows.
	Pattern string
	Handler web.Handler
	// SignedIn: only for a signed-in person (the contract's `session` security).
	SignedIn bool
	// Throttle is the operation's rate limit (the contract's `x-rate-limits`), or nil.
	Throttle *api.Throttle
	// Confirmed: a security change, which needs a password confirmed in the last 15
	// minutes (`password.confirm`).
	Confirmed bool
	// Passkeys: only where browsers offer passkeys (EnsurePasskeysAvailable).
	Passkeys bool
	// Organization: the path names an organization the person must belong to, and a
	// person who owes a second step is refused until they set one up.
	Organization bool
	// Runtime: only for the device runtime, by the deployment's runtime token.
	Runtime bool
	// Reporter: for an adapter runtime, whose reports the handler itself measures.
	Reporter bool
	// Application: only for an integration application's token holding this ability
	// (the contract's `applicationToken` and `x-abilities`), counted for each address
	// and for each application.
	Application string
	// Partner: only for a partner application acting for the person who connected it,
	// with that person's token (the contract's `partnerToken`, ADR-033), counted for each
	// person and for each connection. With Application as well, either token will do: a
	// read that a partner application may also make for the person (`partner` on
	// AuthenticateApplication), counted for each address.
	Partner bool
	// Agents: only while the deployment offers agents or partner applications
	// (RequireAgentAccess:any).
	Agents bool
	// Uploads: the handler reads a form with files itself, as PHP does (support tickets).
	Uploads bool
	// LargeJSON: a JSON document of any number of fields, as PHP takes it (max_input_vars
	// counts forms only).
	LargeJSON bool
}

// integrationLimit is the integration API's limit for each address (`throttle:240,1`).
var integrationLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(240, "ip", func(r *web.Request) string { return r.IP() })}}

// partnerLimit is the same limit where a person's token comes first: Laravel's throttle
// counts a signed-in person's requests by the person.
var partnerLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(240, "ip", integrations.PersonKey)}}

// personLimit is `throttle:30,1` on a signed-in route: thirty a minute for each person,
// counted across every route that has it.
var personLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(30, "user", personKey)}}

// searchLimit is `throttle:120,1`: Laravel keys a plain throttle by the person alone,
// whatever its limit, so it counts the same requests as personLimit.
var searchLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(120, "user", personKey)}}

// personTenLimit is `throttle:10,1` on a signed-in route; Laravel counts it with the
// same key as every other limit on the person.
var personTenLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(10, "user", personKey)}}

// activityLimit is what the portal sends of what a person did, thirty a minute on a counter of
// its own: it goes on by itself, and must not use up what the person's own work shares.
var activityLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(30, "user", func(r *web.Request) string { return "activity:" + personKey(r) })}}

func personKey(r *web.Request) string {
	if user := authentication.Current(r); user != nil {
		return "person:" + strconv.FormatInt(user.ID, 10)
	}

	return "person:" + r.IP()
}

// personFiveLimit is `throttle:5,1` on a signed-in route, on the person's one counter.
var personFiveLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(5, "user", personKey)}}

// connectionTestLimit is `throttle:6,1`, on connection tests and a capture's diagnosis:
// six a minute, on the counter every plain throttle shares for the person.
var connectionTestLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(6, "user", personKey)}}

// conversationLimit is starting an assistant conversation, `throttle:30,1`, on the same
// counter.
var conversationLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(30, "user", personKey)}}

// personTwentyLimit is `throttle:20,1` on a signed-in route, on the person's one counter.
var personTwentyLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(20, "user", personKey)}}

// personSixtyLimit is `throttle:60,1` on a signed-in route, on the person's one counter.
var personSixtyLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(60, "user", personKey)}}

// messageLimit is sending the assistant a message, `throttle:20,1`, on the same counter.
var messageLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(20, "user", personKey)}}

// comparisonLimit is comparing readings, thirty a minute on a counter of its own: on the
// person's one counter, opening a page of charts would use up their messages to the
// assistant.
var comparisonLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(30, "user", func(r *web.Request) string { return "comparison:" + personKey(r) })}}

// reportLimit is saving reports, sixty a minute on a counter of its own: an editor that saves
// while somebody types would use up what the person's other pages share.
var reportLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(60, "user", func(r *web.Request) string { return "report-save:" + personKey(r) })}}

// calculationLimit is reading a report's figures again, ten times a minute: each may read a month
// of sixty readings.
var calculationLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(10, "user", func(r *web.Request) string { return "report-figures:" + personKey(r) })}}

// reportFileLimit is making a report's PDF or presentation, or issuing it, twenty times a minute.
var reportFileLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(20, "user", func(r *web.Request) string { return "report-file:" + personKey(r) })}}

// platformSettingsLimit is changing the platform's features, thirty a minute on a counter of
// its own: other work must not keep someone from turning a feature off.
var platformSettingsLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(30, "user", func(r *web.Request) string { return "platform-settings:" + personKey(r) })}}

// platformLimit is asking for the platform's name, which each page load does before anyone
// signs in: 240 a minute for each address, on a counter of its own.
var platformLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(240, "ip", func(r *web.Request) string { return "platform:" + r.IP() })}}

// Operations is every operation this build has a route for. A route here is open only
// once its operation is on the gate list (conformance/ported.json); everything else
// in the contract is answered by the gate before a route is looked for.
var Operations = []Operation{
	{Method: http.MethodPost, Path: "/v1/auth/forgot-password", Handler: authentication.ForgotPassword, Throttle: &authentication.PasswordRecoveryLimiter},
	{Method: http.MethodPost, Path: "/v1/auth/reset-password", Handler: authentication.ResetPassword, Throttle: &authentication.PasswordResetLimiter},
	{Method: http.MethodPost, Path: "/v1/auth/login", Handler: authentication.Login, Throttle: &authentication.LoginLimiter},
	// The second step shares the password step's limiter keys (spec 034).
	{Method: http.MethodPost, Path: "/v1/auth/two-step", Handler: authentication.TwoStep, Throttle: &authentication.LoginLimiter},
	{Method: http.MethodPost, Path: "/v1/auth/confirm-password", Handler: authentication.ConfirmPassword, SignedIn: true, Throttle: &authentication.ConfirmLimiter},
	{Method: http.MethodPost, Path: "/v1/auth/logout", Handler: authentication.Logout, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/me", Handler: authentication.Me, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/users/{user}/impersonation", Handler: authentication.Impersonate, SignedIn: true, Throttle: &personLimit},
	{Method: http.MethodDelete, Path: "/v1/auth/impersonation", Handler: authentication.LeaveImpersonation, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/me/security", Handler: authentication.Security, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/me/product-analytics", Handler: authentication.ChooseAnalytics, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/me/product-analytics/notice", Handler: authentication.SawAnalyticsNotice, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/me/two-step", Handler: authentication.StartTwoStep, SignedIn: true, Confirmed: true},
	{Method: http.MethodPost, Path: "/v1/me/two-step/confirm", Handler: authentication.ConfirmTwoStep, SignedIn: true, Throttle: &authentication.EnrolmentLimiter},
	{Method: http.MethodPost, Path: "/v1/me/two-step/recovery-codes", Handler: authentication.NewRecoveryCodes, SignedIn: true, Confirmed: true},
	{Method: http.MethodDelete, Path: "/v1/me/two-step", Handler: authentication.StopTwoStep, SignedIn: true, Confirmed: true},
	{Method: http.MethodGet, Path: "/v1/me/passkeys/options", Handler: authentication.PasskeyOptions, SignedIn: true, Confirmed: true, Passkeys: true},
	{Method: http.MethodPost, Path: "/v1/me/passkeys", Handler: authentication.AddPasskey, SignedIn: true, Confirmed: true, Passkeys: true},
	// Removing a passkey stays possible where passkeys cannot be used; the handler asks
	// for the confirmation after looking the passkey up, as the PHP route's binding does.
	{Method: http.MethodDelete, Path: "/v1/me/passkeys/{passkey}", Handler: authentication.RemovePasskey, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/auth/passkeys/options", Handler: authentication.SignInPasskeyOptions, Passkeys: true, Throttle: &authentication.PasskeysLimiter},
	{Method: http.MethodPost, Path: "/v1/auth/passkeys", Handler: authentication.SignInWithPasskey, Passkeys: true, Throttle: &authentication.PasskeysLimiter},
	{Method: http.MethodGet, Path: "/v1/auth/confirm-passkey/options", Handler: authentication.ConfirmPasskeyOptions, SignedIn: true, Passkeys: true, Throttle: &authentication.PasskeysLimiter},
	{Method: http.MethodPost, Path: "/v1/auth/confirm-passkey", Handler: authentication.ConfirmWithPasskey, SignedIn: true, Passkeys: true, Throttle: &authentication.PasskeysLimiter},
	{Method: http.MethodPost, Path: "/v1/admin/users/{user}/two-step/reset", Handler: authentication.ResetTwoStep, SignedIn: true},
	// The Help library (spec 007, spec 041 T057).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/help/page", Handler: help.Page, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/help/articles", Handler: help.Index, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/help/articles/{slug}", Handler: help.Show, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/help/news/{id}/seen", Handler: help.Seen, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/context", Handler: administration.Context, SignedIn: true, Organization: true},
	// The administration routes bind the organization and authorize in the handler, as
	// the PHP controllers do: platform staff who manage organizations reach any of them.
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/administration", Handler: administration.Administration, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/name", Handler: administration.Rename, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/security", Handler: administration.Security, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/security", Handler: administration.UpdateSecurity, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/product-analytics", Handler: administration.ProductAnalytics, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/product-analytics", Handler: administration.UpdateProductAnalytics, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/activity", Handler: administration.ReceiveActivity, SignedIn: true, Organization: true, LargeJSON: true, Throttle: &activityLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/logo", Handler: administration.StoreLogo, SignedIn: true, Organization: true, Throttle: &personLimit, Uploads: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/logo", Handler: administration.DestroyLogo, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/logo/dark", Handler: administration.StoreDarkLogo, SignedIn: true, Organization: true, Throttle: &personLimit, Uploads: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/logo/dark", Handler: administration.DestroyDarkLogo, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/brand-assets/{asset}/{variant}", Handler: branding.ServeImage},
	{Method: http.MethodGet, Path: "/v1/platform", Handler: branding.Platform, Throttle: &platformLimit},
	{Method: http.MethodGet, Path: "/v1/portal/runtime-config.js", Handler: branding.RuntimeConfig},
	{Method: http.MethodGet, Path: "/v1/portal/manifest.webmanifest", Handler: branding.Manifest},
	{Method: http.MethodGet, Path: "/v1/portal/icons/{name}", Handler: branding.Icon},
	// Whether a host is in use, asked by the proxy before it gets a certificate (Part 13g-3).
	{Method: http.MethodGet, Path: "/internal/portal-addresses/ask", Handler: branding.Ask},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/branding", Handler: brands.OwnedBranding, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/billing-accounts/{billingAccount}/brand", Handler: brands.OwnedUpdate, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/billing-accounts/{billingAccount}/brand/images/{role}", Handler: brands.OwnedStoreImage, SignedIn: true, Throttle: &personLimit, Uploads: true},
	{Method: http.MethodDelete, Path: "/v1/billing-accounts/{billingAccount}/brand/images/{role}", Handler: brands.OwnedDestroyImage, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing-accounts/{billingAccount}/branding", Handler: brands.PlatformBranding, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-accounts/{billingAccount}/brand", Handler: brands.PlatformUpdate, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-accounts/{billingAccount}/brand/images/{role}", Handler: brands.PlatformStoreImage, SignedIn: true, Throttle: &personLimit, Uploads: true},
	{Method: http.MethodDelete, Path: "/v1/admin/billing-accounts/{billingAccount}/brand/images/{role}", Handler: brands.PlatformDestroyImage, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/billing-accounts/{billingAccount}/addresses/name", Handler: brands.OwnedName, SignedIn: true, Throttle: &personLimit},
	{Method: http.MethodPut, Path: "/v1/billing-accounts/{billingAccount}/addresses/domain", Handler: brands.OwnedDomain, SignedIn: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/billing-accounts/{billingAccount}/addresses/{address}/check", Handler: brands.OwnedCheck, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/billing-accounts/{billingAccount}/addresses/{address}", Handler: brands.OwnedRelease, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/portal-addresses", Handler: brands.PlatformAddresses, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/portal-addresses/{address}/suspend", Handler: brands.PlatformSuspend, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/portal-addresses/{address}/restore", Handler: brands.PlatformRestore, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-accounts/{billingAccount}/addresses/name", Handler: brands.PlatformName, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-accounts/{billingAccount}/addresses/domain", Handler: brands.PlatformDomain, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-accounts/{billingAccount}/addresses/{address}/check", Handler: brands.PlatformCheck, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/billing-accounts/{billingAccount}/addresses/{address}", Handler: brands.PlatformRelease, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/members", Handler: administration.Members, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/members/{member}", Handler: administration.UpdateMember, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/members/{member}", Handler: administration.RemoveMember, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/roles", Handler: administration.Roles, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/roles", Handler: administration.StoreRole, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/roles/{role}", Handler: administration.UpdateRole, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/roles/{role}", Handler: administration.DestroyRole, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/invitations/{token}", Handler: administration.ShowInvitation},
	{Method: http.MethodGet, Path: "/v1/admin/invitations", Handler: administration.PlatformInvitations, SignedIn: true},
	// Self sign-up (spec 035): open to guests, each step behind its own limiter.
	{Method: http.MethodGet, Path: "/v1/sign-up", Handler: signup.Show},
	{Method: http.MethodPost, Path: "/v1/sign-up", Handler: signup.Store, Throttle: &signup.StoreLimiter},
	{Method: http.MethodGet, Path: "/v1/sign-up/status", Handler: signup.Status, Throttle: &signup.StatusLimiter},
	{Method: http.MethodPost, Path: "/v1/sign-up/resend", Handler: signup.Resend, Throttle: &signup.ResendLimiter},
	{Method: http.MethodPost, Path: "/v1/sign-up/confirm", Handler: signup.Confirm, Throttle: &signup.ConfirmLimiter},
	// The public site's form asking for access (Part 13g-4).
	{Method: http.MethodPost, Path: "/site/access-requests", Handler: signup.StoreAccessRequest, Throttle: &signup.AccessRequestLimiter},
	{Method: http.MethodGet, Path: "/v1/admin/sign-up-settings", Handler: signup.ShowSettings, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/sign-up-settings", Handler: signup.UpdateSettings, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/sign-ups", Handler: signup.PlatformSignUps, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/activity", Handler: administration.PlatformActivity, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/invitations/{invitation}", Handler: administration.RevokePlatformInvitation, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/organizations/{organization}/invitations", Handler: administration.StorePlatformInvitation, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/super-administrators/invitations", Handler: administration.StoreSuperAdministratorInvitation, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/users", Handler: administration.PlatformUsers, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations", Handler: administration.PlatformOrganizations, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/organizations", Handler: billing.StorePlatformOrganization, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/invoices", Handler: billing.PlatformInvoices, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/invoices/waiting", Handler: billing.WaitingInvoices, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/invoices/{invoice}", Handler: billing.PlatformInvoice, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/invoices/{invoice}.pdf", Handler: billing.PlatformInvoicePDF, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/invoices/{invoice}.csv", Handler: billing.PlatformInvoiceCSV, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-accounts/{billingAccount}/invoices", Handler: billing.DraftInvoice, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/invoices/{invoice}/recalculate", Handler: billing.RecalculateInvoice, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/invoices/{invoice}/adjustments", Handler: billing.AddAdjustment, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/billing/invoices/{invoice}/adjustments/{line}", Handler: billing.RemoveAdjustment, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/invoices/{invoice}/issue", Handler: billing.IssueInvoice, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/invoices/{invoice}/credit-notes", Handler: billing.StoreCreditNote, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/invoices/{invoice}/payments", Handler: billing.RecordPayment, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/credit-notes/{creditNote}.pdf", Handler: billing.PlatformCreditNotePDF, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/invoices/{invoice}/reconcile", Handler: billing.ReconcileInvoice, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/credit-notes/{creditNote}.csv", Handler: billing.PlatformCreditNoteCSV, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/organizations/{organization}/billing-account", Handler: billing.MoveOrganization, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations/{organization}/building-writes", Handler: administration.PlatformBuildingWrites, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/organizations/{organization}/building-writes", Handler: administration.UpdatePlatformBuildingWrites, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations/{organization}/adapter-private-ranges", Handler: administration.PlatformPrivateRanges, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/organizations/{organization}/adapter-private-ranges", Handler: administration.UpdatePlatformPrivateRanges, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations/{organization}/integration-streams", Handler: administration.PlatformIntegrationStreams, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/admin/organizations/{organization}", Handler: administration.UpdatePlatformOrganization, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations/{organization}/deletion", Handler: administration.PlatformOrganizationDeletion, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/organizations/{organization}", Handler: administration.DeletePlatformOrganization, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/assistant/settings", Handler: assistant.Panel, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/assistant/readings", Handler: assistant.UpdateReadings, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/assistant/conversations", Handler: assistant.Index, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations", Handler: assistant.Store, SignedIn: true, Organization: true, Throttle: &conversationLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}", Handler: assistant.Show, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}", Handler: assistant.Update, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}", Handler: assistant.Destroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/events", Handler: assistant.Events, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/messages", Handler: assistant.Message, SignedIn: true, Organization: true, Throttle: &messageLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/sources", Handler: assistant.Upload, SignedIn: true, Organization: true, Throttle: &messageLimit, Uploads: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/sources/{source}", Handler: assistant.Source, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/proposals", Handler: assistant.Preview, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/proposals/{proposal}/decision", Handler: assistant.Decide, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/runs/{run}/cancel", Handler: assistant.Cancel, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/adapter-proposals/{adapterProposal}/decision", Handler: assistant.DecideAdapterProposal, SignedIn: true, Organization: true, Throttle: &conversationLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/assistant/conversations/{conversation}/adapter-proposals/{adapterProposal}/renew", Handler: assistant.RenewAdapterProposal, SignedIn: true, Organization: true, Throttle: &conversationLimit},
	{Method: http.MethodGet, Path: "/v1/admin/platform-settings", Handler: platformsettings.Index, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/platform-settings/{setting}", Handler: platformsettings.Update, SignedIn: true, Throttle: &platformSettingsLimit},
	{Method: http.MethodDelete, Path: "/v1/admin/platform-settings/{setting}", Handler: platformsettings.Destroy, SignedIn: true, Throttle: &platformSettingsLimit},
	{Method: http.MethodGet, Path: "/v1/admin/assistant-settings", Handler: assistant.Settings, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/assistant-settings", Handler: assistant.UpdateSettings, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/assistant-settings/keys/{provider}", Handler: assistant.DestroyKey, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/assistant-settings/test", Handler: assistant.TestConnection, SignedIn: true, Throttle: &connectionTestLimit},
	{Method: http.MethodGet, Path: "/v1/admin/settings/telemetry-retention", Handler: administration.PlatformRetention, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/settings/telemetry-retention", Handler: administration.UpdatePlatformRetention, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/settings/telemetry-retention/organizations", Handler: administration.RetentionOrganizations, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations/{organization}/settings/telemetry-retention", Handler: administration.PlatformRetention, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/organizations/{organization}/settings/telemetry-retention", Handler: administration.UpdatePlatformRetention, SignedIn: true},
	// Billing (spec 041, T078): the catalog, for staff who manage organizations.
	{Method: http.MethodGet, Path: "/v1/admin/billing/tax-rates", Handler: billing.TaxRates, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/tax-rates", Handler: billing.StoreTaxRate, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/admin/billing/tax-rates/{taxRate}", Handler: billing.UpdateTaxRate, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing/tax-rates/{taxRate}/archive", Handler: billing.ArchiveTaxRate, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing/settings", Handler: billing.BillingSettings, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing/settings", Handler: billing.UpdateBillingSettings, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing-plans", Handler: billing.Plans, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-plans", Handler: billing.StorePlan, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing-plans/{billingPlan}", Handler: billing.Plan, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/admin/billing-plans/{billingPlan}", Handler: billing.UpdatePlan, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/billing-plans/{billingPlan}", Handler: billing.DestroyPlan, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-plans/{billingPlan}/prices", Handler: billing.SetPlanPrices, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-plans/{billingPlan}/archive", Handler: billing.ArchivePlan, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-plans/{billingPlan}/restore", Handler: billing.RestorePlan, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing-accounts", Handler: billing.Accounts, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-accounts", Handler: billing.StoreAccount, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing-accounts/{billingAccount}", Handler: billing.Account, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/admin/billing-accounts/{billingAccount}", Handler: billing.UpdateAccount, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/billing-accounts/{billingAccount}", Handler: billing.DestroyAccount, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-accounts/{billingAccount}/owners/{user}", Handler: billing.AddAccountOwner, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/billing-accounts/{billingAccount}/owners/{user}", Handler: billing.RemoveAccountOwner, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-accounts/{billingAccount}/plan", Handler: billing.UpdateAccountPlan, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-accounts/{billingAccount}/allowances/{kind}", Handler: billing.OverrideAllowance, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/billing-accounts/{billingAccount}/allowances/{kind}", Handler: billing.RemoveAllowanceOverride, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/billing-accounts/{billingAccount}/prices/{price}", Handler: billing.OverridePrice, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/admin/billing-accounts/{billingAccount}/billing-details", Handler: billing.UpdateBillingDetails, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-accounts/{billingAccount}/trial", Handler: billing.StartTrial, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/admin/billing-accounts/{billingAccount}/trial", Handler: billing.ChangeTrial, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-accounts/{billingAccount}/trial/end", Handler: billing.EndTrial, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/billing-accounts/{billingAccount}/trial/convert", Handler: billing.ConvertTrial, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/billing-accounts/{billingAccount}/usage", Handler: billing.AccountUsage, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/usage", Handler: billing.OwnedAccountUsage, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts", Handler: billing.OwnedAccounts, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/billing-accounts/{billingAccount}/organizations", Handler: billing.StoreOwnedOrganization, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/invoices", Handler: billing.OwnedInvoices, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/invoices/{invoice}", Handler: billing.OwnedInvoice, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/invoices/{invoice}.pdf", Handler: billing.OwnedInvoicePDF, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/invoices/{invoice}.csv", Handler: billing.OwnedInvoiceCSV, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/credit-notes/{creditNote}.pdf", Handler: billing.OwnedCreditNotePDF, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/billing-accounts/{billingAccount}/credit-notes/{creditNote}.csv", Handler: billing.OwnedCreditNoteCSV, SignedIn: true},
	// Cards and online payments on Stripe's pages; 404 while payments are off.
	{Method: http.MethodPost, Path: "/v1/billing-accounts/{billingAccount}/payment-method/checkout", Handler: billing.PaymentMethodCheckout, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/billing-accounts/{billingAccount}/payment-method", Handler: billing.RemovePaymentMethod, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/billing-accounts/{billingAccount}/invoices/{invoice}/checkout", Handler: billing.InvoiceCheckout, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/billing-accounts/{billingAccount}/invoices/{invoice}/checkout/returned", Handler: billing.InvoiceCheckoutReturned, SignedIn: true},
	// Stripe's signed events, outside the contract.
	{Method: http.MethodPost, Path: "/stripe/webhook", Handler: billing.StripeWebhook, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/usage", Handler: billing.OrganizationUsage, SignedIn: true, Organization: true},
	// The device runtime's own routes, outside the public contract.
	{Method: http.MethodGet, Path: "/internal/devices/state", Handler: devices.RuntimeState, Runtime: true},
	{Method: http.MethodPost, Path: "/internal/devices/outbox/claim", Handler: devices.ClaimOutbox, Runtime: true},
	{Method: http.MethodPost, Path: "/internal/devices/outbox/ack", Handler: devices.Acknowledge, Runtime: true},
	{Method: http.MethodPost, Path: "/internal/devices/outbox/{event}/ack", Handler: devices.AcknowledgeOne, Runtime: true},
	{Method: http.MethodPost, Path: "/internal/devices/events", Handler: devices.ReceiveEvent, Runtime: true},
	{Method: http.MethodPost, Path: "/internal/devices/events/batch", Handler: devices.ReceiveEvents, Runtime: true},
	{Method: http.MethodPost, Path: "/internal/devices/automation-command-check", Handler: devices.AutomationCommandCheck, Runtime: true},
	// The platform's own monitoring sends with the ingest token, which the handler checks.
	{Method: http.MethodPost, Path: "/internal/notifications/alertmanager", Handler: devices.Alertmanager},
	{Method: http.MethodPost, Path: "/internal/notifications/watchdog", Handler: devices.Watchdog},
	{Method: http.MethodGet, Path: "/internal/notifications/watchdog-preferences", Handler: devices.WatchdogPreferences},
	// An adapter runtime signs with its tenant's token, which the handler checks.
	{Method: http.MethodPost, Path: "/internal/adapters/events", Handler: adapters.ReceiveEvent, Reporter: true},
	// The webhook receiver signs with its own token.
	{Method: http.MethodPost, Path: "/internal/adapters/receiver-reports", Handler: adapters.ReceiveReports, Reporter: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/webhook/secrets", Handler: adapters.CreateWebhookSecret, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/webhook/secrets/{secret}/revoke", Handler: adapters.RevokeWebhookSecret, SignedIn: true, Organization: true},
	// A platform source's device credentials, Fetch now and the connection test (spec 041, Part 13e).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/credentials", Handler: adapters.CreateCredential, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/credentials/{credential}/kit", Handler: adapters.CredentialKit, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/credentials/{credential}/rotate", Handler: adapters.RotateCredential, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/credentials/{credential}/revoke", Handler: adapters.RevokeCredential, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/fetch-now", Handler: adapters.FetchNow, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/connection-test", Handler: adapters.ConnectionTest, SignedIn: true, Organization: true, Throttle: &connectionTestLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/runtime-status", Handler: devices.RuntimeStatus, SignedIn: true, Organization: true},
	// Spec 041, T065: what a person reads of an organization's data sources.
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters", Handler: adapters.Index, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapter-profiles", Handler: adapters.Profiles, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}", Handler: adapters.Show, SignedIn: true, Organization: true},
	// Spec 041, Part 13g: data sources saved and deleted.
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters", Handler: adapters.StoreAdapter, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/device-adapters/{adapter}", Handler: adapters.UpdateAdapter, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/device-adapters/{adapter}", Handler: adapters.DestroyAdapter, SignedIn: true, Organization: true},
	// Spec 041, Part 13i: a draft's decoder tested, a proposal decided from the adapter's page.
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/test", Handler: adapters.TestAdapter, SignedIn: true, Organization: true, Throttle: &personTwentyLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/proposals/{proposal}/decision", Handler: assistant.AdapterProposalDecision, SignedIn: true, Organization: true},
	// Spec 041, Part 13j: a data source deployed by the device-adapters worker.
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/deploy", Handler: adapters.Deploy, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/cursor", Handler: adapters.ResetCursor, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/resume", Handler: adapters.ResumePolling, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/credentials", Handler: adapters.Credentials, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/proposals", Handler: adapters.Proposals, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/poll-runs", Handler: adapters.PollRuns, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/webhook", Handler: adapters.Webhook, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/deliveries", Handler: adapters.Deliveries, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/adapter-connections", Handler: adapters.Connections, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/adapter-connections/{connection}", Handler: adapters.Connection, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/client-certificate", Handler: adapters.ClientCertificate, SignedIn: true, Organization: true},
	// OPC UA connections saved, paused, tried and browsed (spec 041, Part 13f).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections", Handler: adapters.CreateConnection, SignedIn: true, Organization: true, Throttle: &personTwentyLimit},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/adapter-connections/{connection}", Handler: adapters.UpdateConnection, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/adapter-connections/{connection}", Handler: adapters.DeleteConnection, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/endpoints", Handler: adapters.ConnectionEndpoints, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/test", Handler: adapters.TestConnection, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/pause", Handler: adapters.PauseConnection, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/resume", Handler: adapters.ResumeConnection, SignedIn: true, Organization: true},
	// A connection's server certificate accepted, its write sign-in and writing switch (Part 16).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/server-certificate/accept", Handler: adapters.AcceptServerCertificate, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/write-sign-in", Handler: adapters.SetWriteSignIn, SignedIn: true, Organization: true, Throttle: &personTwentyLimit},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/write-sign-in", Handler: adapters.ClearWriteSignIn, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/writing", Handler: adapters.SetWriting, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/nodes", Handler: adapters.ConnectionNodes, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/nodes/read", Handler: adapters.ReadNodes, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/nodes/search", Handler: adapters.SearchNodes, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit},
	// Building a point map (Part 13j).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/nodes/similar", Handler: adapters.SimilarEquipment, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/point-map/suggest", Handler: adapters.SuggestReadings, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/adapter-connections/{connection}/point-map/command-points", Handler: adapters.PointMapCommandPoints, SignedIn: true, Organization: true, Throttle: &adapters.BrowseLimit, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/point-map/device-type", Handler: adapters.PointMapDeviceType, SignedIn: true, Organization: true, Throttle: &adapters.DeviceTypeLimiter, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/candidates", Handler: adapters.Candidates, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/candidates/{candidate}/last-report", Handler: adapters.LastReport, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/candidates/activate", Handler: adapters.ActivateCandidates, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/candidates/activations/{batch}", Handler: adapters.Activation, SignedIn: true, Organization: true,
		Pattern: "/v1/organizations/{organization}/device-adapters/{adapter}/candidates/{list}/{activation}"},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-adapters/{adapter}/candidates/{candidate}/activate", Handler: adapters.ActivateCandidate, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations/{organization}/roles", Handler: administration.PlatformOrganizationRoles, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/organizations/{organization}/permissions", Handler: administration.PlatformCeiling, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/organizations/{organization}/permissions", Handler: administration.UpdatePlatformCeiling, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/roles", Handler: administration.PlatformRoles, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/roles/{role}", Handler: administration.PlatformRole, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/roles/{role}/permissions", Handler: administration.UpdatePlatformRole, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/platform-team", Handler: administration.PlatformTeam, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/platform-team/{user}", Handler: administration.UpdatePlatformTeam, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/admin/super-administrators/{user}", Handler: administration.GrantSuperAdministrator, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/super-administrators/{user}", Handler: administration.RevokeSuperAdministrator, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/invitations/{token}/accept", Handler: administration.AcceptInvitation},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/invitations", Handler: administration.Invitations, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/invitations", Handler: administration.StoreInvitation, SignedIn: true, Throttle: &administration.InvitationLimiter},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/invitations/{invitation}/resend", Handler: administration.ResendInvitation, SignedIn: true, Throttle: &administration.InvitationLimiter},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/invitations/{invitation}", Handler: administration.RevokeInvitation, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/role-permissions", Handler: administration.RolePermissions, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-readings", Handler: devices.DeviceReadings, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices", Handler: devices.Index, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/measurements/latest", Handler: devices.Latest, SignedIn: true, Organization: true},
	// A device's measurements over a range (spec 041, Part 12g).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/measurements/history", Handler: devices.MeasurementHistory, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/measurements/records", Handler: devices.MeasurementRecords, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/measurements/state-history", Handler: devices.MeasurementStateHistory, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/measurements/increase", Handler: devices.MeasurementIncrease, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/measurements/comparison", Handler: devices.MeasurementComparison, SignedIn: true, Organization: true, Throttle: &comparisonLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/measurements/groups", Handler: devices.MeasurementGroups, SignedIn: true, Organization: true, Throttle: &comparisonLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/measurements/states", Handler: devices.MeasurementStates, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/overview", Handler: devices.Overview, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/connectivity", Handler: devices.DeviceConnectivity, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/devices/{device}/connectivity", Handler: devices.UpdateDeviceConnectivity, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles/{profile}/connectivity", Handler: devices.ProfileConnectivity, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/device-profiles/{profile}/connectivity", Handler: devices.UpdateProfileConnectivity, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/connectivity/mutes", Handler: devices.ConnectivityMutes, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/connectivity/mutes", Handler: devices.CreateConnectivityMute, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/connectivity/mutes/{mute}/end", Handler: devices.EndConnectivityMute, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices", Handler: devices.StoreDevice, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}", Handler: devices.ShowDevice, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/devices/{device}", Handler: devices.UpdateDevice, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/devices/{device}/placement", Handler: devices.Place, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/devices/{device}/placement", Handler: devices.Unplace, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/placements", Handler: devices.Placements, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/place-history", Handler: entities.DeviceHistory, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/devices/{device}/parameters/{parameter}/placement", Handler: devices.PlacePoint, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/devices/{device}/parameters/{parameter}/placement", Handler: devices.UnplacePoint, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/archive", Handler: devices.ArchiveDevice, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/link/history", Handler: devices.StopLinkHistory, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/operations/{operation}", Handler: devices.DeviceOperation, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/devices/{device}/configuration", Handler: devices.SaveDeviceConfiguration, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/mapping-suggestions", Handler: devices.DeviceMappingSuggestions, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/validate", Handler: devices.ValidateDeviceConfiguration, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/lifecycle", Handler: devices.DeviceLifecycle, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/activate", Handler: devices.ActivateDevice, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/deactivate", Handler: devices.DeactivateDevice, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/commands", Handler: devices.Commands, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/commands", Handler: devices.PrepareCommand, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/commands/send", Handler: devices.SendCommand, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/commands/{command}/confirm", Handler: devices.ConfirmCommand, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/commands/{command}/cancel", Handler: devices.CancelCommand, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/overrides", Handler: devices.Overrides, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/overrides", Handler: devices.DeviceOverrides, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/overrides/release", Handler: devices.ReleaseOverride, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/settings/override-duration", Handler: devices.UpdateOverrideDuration, SignedIn: true, Organization: true},
	// Firmware starters (spec 027): the targets, and a starter built from published
	// profiles (spec 041, Part 13f).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/firmware/targets", Handler: firmware.Targets, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/firmware/starters", Handler: firmware.Starter, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	// Device onboarding: a setup, a direct connection's broker access and its kit (Part 13g).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-onboardings", Handler: devices.StoreOnboarding, SignedIn: true, Organization: true, Throttle: &personTwentyLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/onboarding", Handler: devices.ShowOnboarding, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/onboarding/provision", Handler: devices.ProvisionOnboarding, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/connection-kit", Handler: devices.OnboardingKit, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/devices/{device}/connection-kit/archive", Handler: devices.OnboardingArchive, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	// Bulk onboarding: a gateway's discovered sources as devices, one run (Part 13g-2).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/gateways/{gateway}/bulk-onboardings", Handler: devices.StoreBulkOnboarding, SignedIn: true, Organization: true, Throttle: &personFiveLimit, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/bulk-onboardings/{run}", Handler: devices.ShowBulkOnboarding, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/bulk-onboardings/{run}/retry", Handler: devices.RetryBulkOnboarding, SignedIn: true, Organization: true, Throttle: &personFiveLimit},
	// A device's or gateway's settings, alone or in a firmware kit (Part 13f-2).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/connection-settings", Handler: firmware.DeviceSettings, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/gateways/{gateway}/connection-settings", Handler: firmware.GatewaySettings, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/devices/{device}/firmware-kit", Handler: firmware.DeviceKit, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/gateways/{gateway}/firmware-kit", Handler: firmware.GatewayKit, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	// Moving devices to another organization of the billing account: where to, the review
	// and a move's status (spec 031, Part 13h).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-move-targets", Handler: devicemoves.Targets, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-placements", Handler: placements.Store, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-placements/review", Handler: placements.Review, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-moves", Handler: devicemoves.Store, SignedIn: true, Organization: true, Throttle: &personTwentyLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-moves/preview", Handler: devicemoves.Preview, SignedIn: true, Organization: true, Throttle: &personSixtyLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-moves/{move}", Handler: devicemoves.Show, SignedIn: true, Organization: true},
	// Discovery: Sparkplug connections, gateways and the sources they reported (spec 041, T065).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/sparkplug-connections", Handler: devices.SparkplugConnections, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/gateways", Handler: devices.SparkplugGateways, SignedIn: true, Organization: true},
	// Discovery provisioning: connections and gateways registered and given broker access (Part 13j).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/sparkplug-connections", Handler: devices.StoreSparkplugConnection, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/sparkplug-connections/{connection}/provision", Handler: devices.ProvisionSparkplugConnection, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/gateways", Handler: devices.StoreSparkplugGateway, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/gateways/{gateway}/provision", Handler: devices.ProvisionSparkplugGateway, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/discovery-candidates", Handler: devices.DiscoveryCandidates, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/discovery-candidates/{candidate}", Handler: devices.DiscoveryCandidate, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/discovery-candidates/{candidate}", Handler: devices.ReviewDiscoveryCandidate, SignedIn: true, Organization: true},
	// Telemetry captures taken through the shared runtime (spec 041, T065).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/telemetry-captures", Handler: devices.TelemetryCaptures, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/telemetry-captures", Handler: devices.StartTelemetryCapture, SignedIn: true, Organization: true, Throttle: &devices.CaptureLimiter},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/telemetry-captures/{capture}", Handler: devices.TelemetryCapture, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/telemetry-captures/{capture}", Handler: devices.UpdateTelemetryCapture, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/telemetry-captures/{capture}/diagnose", Handler: assistant.DiagnoseCapture, SignedIn: true, Organization: true, Throttle: &connectionTestLimit},
	// An organization's automations (spec 041, Part 10a).
	// The portal's geofences, location bindings and map (spec 041, T056).
	// The hierarchy's entities (spec 041, T055): search and the suggestion before {entity}.
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities", Handler: entities.Index, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/search", Handler: entities.Search, SignedIn: true, Organization: true, Throttle: &searchLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/path-name-suggestion", Handler: entities.PathNameSuggestion, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}", Handler: entities.Show, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}/devices", Handler: entities.PlacedDevices, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}/points", Handler: entities.Points, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}/history", Handler: entities.History, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}/branch-at", Handler: entities.BranchAt, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entities", Handler: entities.Store, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/entities/{entity}", Handler: entities.Update, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entities/{entity}/archive", Handler: entities.Archive, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entities/{entity}/restore", Handler: entities.Restore, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/entities/{entity}", Handler: entities.Destroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}/move-impact", Handler: entities.MoveImpact, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entities/{entity}/move", Handler: entities.Move, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}/memberships", Handler: entities.MembershipIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entities/{entity}/memberships", Handler: entities.MembershipStore, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/entities/{entity}/memberships/{group}", Handler: entities.MembershipDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entities/{entity}/dashboards", Handler: dashboards.PlaceIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entities/{entity}/dashboards", Handler: dashboards.PlaceStore, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/entities/{entity}/dashboards/{dashboard}", Handler: dashboards.PlaceDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/sites", Handler: entities.SiteIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/sites", Handler: entities.SiteStore, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/sites/{site}", Handler: entities.SiteUpdate, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/sites/{site}", Handler: entities.SiteDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/settings/timezone", Handler: entities.OrganizationTimezone, SignedIn: true, Organization: true},
	// The hierarchy's types and presets (spec 041, T055).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entity-types", Handler: entities.TypeIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entity-types", Handler: entities.TypeStore, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/entity-types/{type}", Handler: entities.TypeUpdate, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/entity-types/{type}", Handler: entities.TypeDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/entity-presets", Handler: entities.PresetIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/entity-presets/{preset}/apply", Handler: entities.PresetApply, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/geofences", Handler: geospatial.GeofencePortalIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/geofences", Handler: geospatial.GeofencePortalStore, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/geofences/{geofence}", Handler: geospatial.GeofencePortalShow, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/geofences/{geofence}/events", Handler: geospatial.GeofencePortalEvents, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/geofences/{geofence}", Handler: geospatial.GeofencePortalUpdate, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/geofences/{geofence}/activations/{batch}", Handler: geospatial.GeofencePortalActivation, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/geofences/{geofence}/activations/{batch}/items/{item}/retry", Handler: geospatial.GeofencePortalRetry, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/location-bindings", Handler: geospatial.LocationBindingIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/location-bindings/{device}", Handler: geospatial.LocationBindingUpdate, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/location-map/query", Handler: geospatial.LocationMapPortal, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/dag/settings", Handler: devices.AutomationSettings, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/workflows/dag/settings", Handler: devices.AutomationSettings, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/dag/health", Handler: devices.AutomationHealth, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/dag/node-types", Handler: devices.AutomationNodeTypes, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/dag/resources", Handler: devices.AutomationResources, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/units", Handler: profiles.Units, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles", Handler: profiles.Index, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles/{profile}", Handler: profiles.Show, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles/{profile}/artifacts", Handler: profiles.Artifacts, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles/{profile}/artifacts/active", Handler: profiles.ActiveArtifact, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles/{profile}/artifacts/{revision}", Handler: profiles.Artifact, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles/{profile}/transport-bindings", Handler: profiles.TransportBindings, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles", Handler: profiles.Store, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/gateway-health", Handler: profiles.GatewayHealth, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/device-profiles/{profile}", Handler: profiles.Update, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/device-profiles/{profile}", Handler: profiles.Destroy, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/archive", Handler: profiles.Archive, SignedIn: true, Organization: true},
	// Moving a profile's devices to its latest version (spec 042, Go only).
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/migrations/preview", Handler: devices.PreviewProfileMigration, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/migrations", Handler: devices.StoreProfileMigration, SignedIn: true, Organization: true, Throttle: &personFiveLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/device-profiles/{profile}/migrations/{migration}", Handler: devices.ShowProfileMigration, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/migrations/{migration}/retry", Handler: devices.RetryProfileMigration, SignedIn: true, Organization: true, Throttle: &personFiveLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/restore", Handler: profiles.Restore, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameter-groups", Handler: profiles.GroupStore, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameter-groups/{group}", Handler: profiles.GroupUpdate, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameter-groups/{group}", Handler: profiles.GroupDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/device-profiles/{profile}/group-order", Handler: profiles.GroupOrder, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameters", Handler: profiles.ParameterStore, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameters/{parameter}", Handler: profiles.ParameterUpdate, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameters/{parameter}", Handler: profiles.ParameterDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameter-order", Handler: profiles.ParameterOrder, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/calculations", Handler: profiles.CalculationStore, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameters/{parameter}/calculation", Handler: profiles.CalculationUpsert, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/device-profiles/{profile}/parameters/{parameter}/calculation", Handler: profiles.CalculationDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/validate", Handler: profiles.Validate, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/compile", Handler: profiles.Compile, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/publish", Handler: profiles.Publish, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/preview", Handler: profiles.Preview, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/transport-bindings", Handler: profiles.BindingStore, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/device-profiles/{profile}/transport-bindings/{binding}/parameter-mappings", Handler: profiles.MappingStore, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/device-profiles/{profile}/transport-bindings/{binding}", Handler: profiles.BindingDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/dag/validate", Handler: devices.ValidateWorkflow, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows", Handler: devices.StoreWorkflow, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}", Handler: devices.ShowWorkflow, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/workflows/{workflow}", Handler: devices.UpdateWorkflow, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/{workflow}/simulate", Handler: devices.SimulateWorkflow, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/{workflow}/deployments", Handler: devices.DeployWorkflow, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/workflows/{workflow}/layout", Handler: devices.WorkflowLayout, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/notifications", Handler: devices.NotificationSettings, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/workflows/{workflow}/notifications", Handler: devices.UpdateNotificationSettings, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/notification-recipients", Handler: devices.NotificationRecipients, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/actions", Handler: devices.WorkflowActions, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/deployments/{operation}", Handler: devices.WorkflowDeployment, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows", Handler: devices.WorkflowIndex, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/node-types", Handler: devices.WorkflowNodeTypes, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/scenarios", Handler: devices.ScenarioIndex, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/{workflow}/scenarios", Handler: devices.ScenarioSave, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/workflows/{workflow}/scenarios/{scenario}", Handler: devices.ScenarioSave, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/workflows/{workflow}/scenarios/{scenario}", Handler: devices.ScenarioDestroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/scenarios/{scenario}/runs", Handler: devices.ScenarioHistory, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/{workflow}/scenarios/{scenario}/runs", Handler: devices.ScenarioRun, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/dag/commands/{command}/reconcile", Handler: devices.ReconcileCommand, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/dag", Handler: devices.DagIndex, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/alert-limits", Handler: devices.WorkflowAlertLimits, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/series", Handler: devices.DagSeries, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/timeline", Handler: devices.DagTimeline, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/timeline/{evaluation}", Handler: devices.DagTimeline, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/transitions", Handler: devices.WorkflowTransitions, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/execution", Handler: devices.WorkflowExecution, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/location-overview", Handler: devices.WorkflowLocationOverview, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/workflows/{workflow}/alert-overview", Handler: devices.WorkflowAlertOverview, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/workflows/{workflow}/alert-mute", Handler: devices.MuteWorkflowAlert, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/{workflow}/archive", Handler: devices.ArchiveWorkflow, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/workflows/{workflow}/restore", Handler: devices.RestoreWorkflow, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/alerts", Handler: devices.Alerts, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/alert-readings", Handler: devices.AlertReadings, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/alerts/acknowledge", Handler: devices.AcknowledgeAlerts, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/alerts/{alert}", Handler: devices.ShowAlert, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/alerts/{alert}/acknowledge", Handler: devices.AcknowledgeAlert, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/alerts/{alert}/assignee", Handler: devices.AssignAlert, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/alerts/{alert}/comments", Handler: devices.AlertComments, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/alerts/{alert}/comments", Handler: devices.CommentOnAlert, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/alerts/{alert}/deliveries/{delivery}/retry", Handler: devices.RetryAlertDelivery, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/alerts/{alert}/deliveries", Handler: devices.AlertDeliveries, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/alert-notifications", Handler: devices.AlertNotifications, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/alert-notifications/summary", Handler: devices.AlertNotificationSummary, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/alert-notifications/read", Handler: devices.ReadAlertNotifications, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/notifications/preferences", Handler: devices.NotificationPreferences, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/notifications/preferences", Handler: devices.UpdateNotificationPreferences, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/notifications/events", Handler: devices.NotificationEvents, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/notifications/push", Handler: devices.PushSettings, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/notifications/push", Handler: devices.UpdatePushSettings, SignedIn: true},
	{Method: http.MethodPut, Path: "/v1/notifications/push/organizations/{organization}", Handler: devices.PushOrganization, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/notifications/push/devices", Handler: devices.StorePushDevice, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/notifications/push/devices/sync", Handler: devices.SyncPushDevice, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/notifications/push/devices/{pushDevice}", Handler: devices.DestroyPushDevice, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/notifications/push/devices/{pushDevice}/test", Handler: devices.TestPushDevice, SignedIn: true, Throttle: &devices.PushTestLimiter},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/applications/{application}/webhook", Handler: integrations.WebhookShow, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/applications/{application}/webhook", Handler: integrations.WebhookConfigure, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/applications/{application}/webhook/disable", Handler: integrations.WebhookDisable, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/applications/{application}/webhook/deliveries", Handler: integrations.WebhookDeliveries, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/applications/{application}/webhook/deliveries/{delivery}/retry", Handler: integrations.WebhookRetry, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/applications", Handler: integrations.ApplicationIndex, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/applications", Handler: integrations.ApplicationStore, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/applications/{application}", Handler: integrations.ApplicationUpdate, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/applications/{application}/token", Handler: integrations.ApplicationRotate, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/applications/{application}/revoke", Handler: integrations.ApplicationRevoke, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/applications/{application}/partner-client", Handler: integrations.ApplicationPartnerClient, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/applications/{application}/partner-client", Handler: integrations.ApplicationRemovePartnerClient, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodGet, Path: "/v1/admin/sign-in-applications", Handler: signin.PlatformIndex, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/sign-in-applications", Handler: signin.PlatformStore, SignedIn: true, Throttle: &personLimit},
	{Method: http.MethodPatch, Path: "/v1/admin/sign-in-applications/{signInApplication}", Handler: signin.PlatformUpdate, SignedIn: true, Throttle: &personLimit},
	{Method: http.MethodDelete, Path: "/v1/admin/sign-in-applications/{signInApplication}", Handler: signin.PlatformDestroy, SignedIn: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/admin/sign-in-applications/{signInApplication}/secret", Handler: signin.PlatformSecret, SignedIn: true, Throttle: &personLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/sign-in-applications", Handler: signin.Index, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/sign-in-applications", Handler: signin.Store, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboards", Handler: dashboards.Index, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/dashboards", Handler: dashboards.Store, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboards/{dashboard}", Handler: dashboards.Show, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/dashboards/{dashboard}", Handler: dashboards.Update, SignedIn: true, Organization: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/duplicate", Handler: dashboards.Duplicate, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/dashboards/{dashboard}", Handler: dashboards.Destroy, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/archive", Handler: dashboards.Archive, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/restore", Handler: dashboards.Unarchive, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/star", Handler: dashboards.Star, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/revisions", Handler: dashboards.Revisions, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/revisions/{number}", Handler: dashboards.Revision, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/revisions/{number}/restore", Handler: dashboards.Restore, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/access", Handler: dashboards.Access, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/access", Handler: dashboards.UpdateAccess, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboards/{dashboard}/entities", Handler: dashboards.Places, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboard-places", Handler: dashboards.AllPlaces, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/dashboard-share-targets", Handler: dashboards.ShareTargets, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports", Handler: reports.Index, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports", Handler: reports.Create, SignedIn: true, Organization: true, Throttle: &reportLimit, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/suggestions", Handler: reports.Suggest, SignedIn: true, Organization: true, Throttle: &reportLimit, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/report-previews", Handler: reports.Preview, SignedIn: true, Organization: true, Throttle: &calculationLimit, LargeJSON: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/report-previews/{calculation}", Handler: reports.ShowPreview, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}", Handler: reports.Show, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/reports/{report}", Handler: reports.Save, SignedIn: true, Organization: true, Throttle: &reportLimit, LargeJSON: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/reports/{report}", Handler: reports.Destroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/report-share-targets", Handler: reports.ShareTargets, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/access", Handler: reports.ShowAccess, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/reports/{report}/access", Handler: reports.UpdateAccess, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/recipients", Handler: reports.ShowRecipients, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/reports/{report}/recipients", Handler: reports.SaveRecipients, SignedIn: true, Organization: true, Throttle: &reportLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/unsubscribe", Handler: reports.ShowOwnEmails, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/unsubscribe", Handler: reports.StopEmails, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/reports/{report}/unsubscribe", Handler: reports.ResumeEmails, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/deliveries", Handler: reports.ShowDeliveries, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/deliveries", Handler: reports.SendEdition, SignedIn: true, Organization: true, Throttle: &personTenLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/settings/report-email", Handler: reports.ShowEmailSetting, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/settings/report-email", Handler: reports.UpdateEmailSetting, SignedIn: true, Organization: true},
	// The link in a report's email to somebody without an account: it stops these emails, and does nothing else.
	{Method: http.MethodGet, Path: "/v1/report-emails/{token}", Handler: reports.ShowStop, Throttle: &reports.StopLimit},
	{Method: http.MethodPost, Path: "/v1/report-emails/{token}", Handler: reports.Stop, Throttle: &reports.StopLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/schedule", Handler: reports.ShowSchedule, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/reports/{report}/schedule", Handler: reports.SaveSchedule, SignedIn: true, Organization: true, Throttle: &reportLimit},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/reports/{report}/schedule", Handler: reports.DestroySchedule, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/schedule/preview", Handler: reports.PreviewSchedule, SignedIn: true, Organization: true, Throttle: &reportLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/revisions", Handler: reports.Revisions, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/revisions/{number}/restore", Handler: reports.Restore, SignedIn: true, Organization: true, Throttle: &reportLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/editions", Handler: reports.Prepare, SignedIn: true, Organization: true, Throttle: &calculationLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}", Handler: reports.ShowEdition, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/calculation", Handler: reports.Recalculate, SignedIn: true, Organization: true, Throttle: &calculationLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/messages", Handler: reports.WriteMessages, SignedIn: true, Organization: true, Throttle: &reportLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/numbers", Handler: reports.ConfirmNumber, SignedIn: true, Organization: true, Throttle: &reportLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/correction", Handler: reports.CorrectEdition, SignedIn: true, Organization: true, Throttle: &calculationLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/issue", Handler: reports.Issue, SignedIn: true, Organization: true, Throttle: &reportFileLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/pdf", Handler: reports.ShowPDF, SignedIn: true, Organization: true, Throttle: &reportFileLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/presentation", Handler: reports.ShowPresentation, SignedIn: true, Organization: true, Throttle: &reportFileLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}/logo", Handler: reports.ShowLogo, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/reports/{report}/editions/{edition}", Handler: reports.DestroyEdition, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/thresholds", Handler: thresholds.Index, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/thresholds", Handler: thresholds.Save, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/thresholds/effective", Handler: thresholds.EffectiveRead, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/thresholds/{set}", Handler: thresholds.Destroy, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/events/checkpoint", Handler: integrations.EventCheckpoint, Throttle: &integrationLimit, Application: "events:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/events", Handler: integrations.Events, Throttle: &integrationLimit, Application: "events:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/devices/{uuid}/telemetry/latest", Handler: integrations.TelemetryLatest, Throttle: &integrationLimit, Application: "telemetry:read"},
	{Method: http.MethodPost, Path: "/integration/v1/organizations/{organization}/telemetry/latest/query", Handler: integrations.TelemetryLatestBatch, Throttle: &integrationLimit, Application: "telemetry:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/devices/{uuid}/telemetry/records", Handler: integrations.TelemetryRecords, Throttle: &integrationLimit, Application: "telemetry:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/devices/{uuid}/telemetry/history", Handler: integrations.TelemetryHistory, Throttle: &integrationLimit, Application: "telemetry:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/devices/{uuid}/location-bindings", Handler: integrations.LocationBindings, Throttle: &integrationLimit, Application: "telemetry:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/devices/{uuid}/locations/{event}", Handler: integrations.LocationShow, Throttle: &integrationLimit, Application: "telemetry:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/telemetry/stream", Handler: integrations.TelemetryStream, Throttle: &integrationLimit, Application: "telemetry:stream"},
	{Method: http.MethodPost, Path: "/integration/v1/organizations/{organization}/location-map/query", Handler: integrations.LocationMap, Throttle: &integrationLimit, Application: "locations:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/geofences", Handler: integrations.GeofenceIndex, Throttle: &integrationLimit, Application: "geofences:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/geofences/{uuid}", Handler: integrations.GeofenceShow, Throttle: &integrationLimit, Application: "geofences:read"},
	{Method: http.MethodPost, Path: "/integration/v1/organizations/{organization}/geofences", Handler: integrations.GeofenceStore, Throttle: &integrationLimit, Application: "geofences:activate"},
	{Method: http.MethodPut, Path: "/integration/v1/organizations/{organization}/geofences/{uuid}", Handler: integrations.GeofenceUpdate, Throttle: &integrationLimit, Application: "geofences:activate"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/geofences/{uuid}/activations/{batch}", Handler: integrations.GeofenceActivation, Throttle: &integrationLimit, Application: "geofences:read"},
	{Method: http.MethodPost, Path: "/integration/v1/organizations/{organization}/geofences/{uuid}/activations/{batch}/items/{item}/retry", Handler: integrations.GeofenceRetry, Throttle: &integrationLimit, Application: "geofences:activate"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/devices", Handler: integrations.Devices, Throttle: &integrationLimit, Application: "devices:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/devices/{uuid}", Handler: integrations.Device, Throttle: &integrationLimit, Application: "devices:read", Partner: true},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/alerts", Handler: integrations.Alerts, Throttle: &integrationLimit, Application: "alerts:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/alerts/{uuid}", Handler: integrations.Alert, Throttle: &integrationLimit, Application: "alerts:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/sites", Handler: integrations.Sites, Throttle: &integrationLimit, Application: "entities:read"},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/entities", Handler: integrations.Entities, Throttle: &integrationLimit, Application: "entities:read"},
	{Method: http.MethodPost, Path: "/integration/v1/organizations/{organization}/devices/{uuid}/commands/send", Handler: integrations.Send, Throttle: &partnerLimit, Partner: true},
	{Method: http.MethodGet, Path: "/integration/v1/organizations/{organization}/commands/{uuid}", Handler: integrations.Command, Throttle: &partnerLimit, Partner: true},
	{Method: http.MethodPost, Path: "/integration/v1/organizations/{organization}/alerts/{uuid}/acknowledge", Handler: integrations.Acknowledge, Throttle: &partnerLimit, Partner: true},

	// The portal's /connect page, for a request waiting in this browser (spec 041, Part 12b).
	{Method: http.MethodGet, Path: "/v1/agent-authorizations/current", Handler: agents.ConsentCurrent, SignedIn: true, Agents: true},
	{Method: http.MethodPost, Path: "/v1/agent-authorizations/approve", Handler: agents.ConsentApprove, SignedIn: true, Agents: true},
	{Method: http.MethodPost, Path: "/v1/agent-authorizations/approve-all", Handler: agents.ConsentApproveAll, SignedIn: true, Agents: true},
	{Method: http.MethodPost, Path: "/v1/agent-authorizations/deny", Handler: agents.ConsentDeny, SignedIn: true, Agents: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/sign-in-applications/{signInApplication}", Handler: signin.Update, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/sign-in-applications/{signInApplication}", Handler: signin.Destroy, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/sign-in-applications/{signInApplication}/secret", Handler: signin.Secret, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/sign-in-applications/{signInApplication}/sign-ins", Handler: signin.SignIns, SignedIn: true, Organization: true, Throttle: &personLimit},
	{Method: http.MethodGet, Path: "/v1/me/sign-in-approvals", Handler: signin.Mine, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/me/sign-in-approvals/{approval}", Handler: signin.Disconnect, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/sign-in-authorizations/current", Handler: agents.SignInCurrent, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/sign-in-authorizations/approve", Handler: agents.SignInApprove, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/sign-in-authorizations/deny", Handler: agents.SignInDeny, SignedIn: true},
	// The team's ticket queue (spec 015, spec 041 T081): super administrators only.
	{Method: http.MethodGet, Path: "/v1/admin/tickets", Handler: tickets.AdminIndex, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/tickets/assignees", Handler: tickets.AdminAssignees, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/tickets/summary", Handler: tickets.AdminSummary, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/tickets/{ticket}", Handler: tickets.AdminShow, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/tickets/{ticket}", Handler: tickets.AdminDestroy, SignedIn: true},
	{Method: http.MethodPatch, Path: "/v1/admin/tickets/{ticket}", Handler: tickets.AdminUpdate, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/tickets/{ticket}/attachments/{attachment}", Handler: tickets.AdminAttachment, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/tickets/{ticket}/messages", Handler: tickets.AdminMessage, SignedIn: true, Uploads: true},
	{Method: http.MethodPut, Path: "/v1/admin/tickets/{ticket}/participants/{user}", Handler: tickets.AdminAddParticipant, SignedIn: true},
	{Method: http.MethodDelete, Path: "/v1/admin/tickets/{ticket}/participants/{user}", Handler: tickets.AdminRemoveParticipant, SignedIn: true},
	{Method: http.MethodGet, Path: "/v1/admin/tickets/{ticket}/people", Handler: tickets.AdminPeople, SignedIn: true},
	{Method: http.MethodPost, Path: "/v1/admin/tickets/{ticket}/read", Handler: tickets.AdminRead, SignedIn: true},
	// Support tickets for the people on them (spec 015, spec 041 T081).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/tickets", Handler: tickets.Index, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/tickets", Handler: tickets.Store, SignedIn: true, Organization: true, Throttle: &tickets.SupportTickets, Uploads: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/tickets/summary", Handler: tickets.Summary, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/tickets/{ticket}", Handler: tickets.Show, SignedIn: true, Organization: true},
	{Method: http.MethodPatch, Path: "/v1/organizations/{organization}/tickets/{ticket}", Handler: tickets.Update, SignedIn: true, Organization: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/tickets/{ticket}/messages", Handler: tickets.Reply, SignedIn: true, Organization: true, Throttle: &tickets.SupportMessages, Uploads: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/tickets/{ticket}/read", Handler: tickets.Read, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/tickets/{ticket}/attachments/{attachment}", Handler: tickets.Attachment, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/tickets/{ticket}/people", Handler: tickets.People, SignedIn: true, Organization: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/tickets/{ticket}/participants/{user}", Handler: tickets.Tag, SignedIn: true, Organization: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/tickets/{ticket}/participants/{user}", Handler: tickets.Untag, SignedIn: true, Organization: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/agent-access", Handler: agents.AccessShow, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodPut, Path: "/v1/organizations/{organization}/agent-access", Handler: agents.AccessUpdate, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/agent-connections", Handler: agents.ConnectionIndex, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodDelete, Path: "/v1/organizations/{organization}/agent-connections/{connection}", Handler: agents.ConnectionDisconnect, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/agent-connections/{connection}/activity", Handler: agents.ConnectionActivity, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodGet, Path: "/v1/me/agent-connections", Handler: agents.ConnectionMine, SignedIn: true, Agents: true},
	{Method: http.MethodGet, Path: "/v1/me/agent-connections/{connection}/activity", Handler: agents.ConnectionActivityMine, SignedIn: true, Agents: true},
	{Method: http.MethodDelete, Path: "/v1/me/agent-connections/{connection}", Handler: agents.ConnectionDisconnectMine, SignedIn: true, Agents: true},
	// The review page of what agents prepared: the Go build's alone (ADR-060).
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/agent-reviews/{group}", Handler: agents.ReviewShow, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/agent-reviews/{group}/apply", Handler: agents.ReviewApply, SignedIn: true, Organization: true, Agents: true, LargeJSON: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/agent-reviews/{group}/discard", Handler: agents.ReviewDiscard, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodGet, Path: "/v1/organizations/{organization}/agent-reviews/{group}/proposals/{proposal}/preview", Handler: agents.ProposalPreview, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/agent-reviews/{group}/proposals/{proposal}/apply", Handler: agents.ProposalApply, SignedIn: true, Organization: true, Agents: true},
	{Method: http.MethodPost, Path: "/v1/organizations/{organization}/agent-reviews/{group}/proposals/{proposal}/discard", Handler: agents.ProposalDiscard, SignedIn: true, Organization: true, Agents: true},
}

// suffixed splits a path whose last segment is a wildcard with an ending, such as
// `/invoices/{invoice}.csv`, into the bare path, the wildcard's name and the ending.
// http.ServeMux cannot match such a segment, so the bare path's route picks them.
func suffixed(path string) (bare, name, ending string) {
	slash := strings.LastIndex(path, "/")
	last := path[slash+1:]
	close := strings.Index(last, "}")
	if !strings.HasPrefix(last, "{") || close < 0 || close == len(last)-1 {
		return path, "", ""
	}

	return path[:slash+1] + last[:close+1], last[1:close], last[close+1:]
}

// byEnding routes a request on a bare wildcard path to the operation its ending names,
// with the wildcard's value without it; without a known ending, to bare, or not found.
func byEnding(name string, endings map[string]web.Handler, bare web.Handler) web.Handler {
	return func(r *web.Request) *web.Response {
		value := r.PathValue(name)
		for ending, handler := range endings {
			if strings.HasSuffix(value, ending) {
				r.SetPathValue(name, strings.TrimSuffix(value, ending))

				return handler(r)
			}
		}
		if bare == nil {
			return api.RouteNotFound(r)
		}

		return bare(r)
	}
}

// API registers the operations, under /api.
func API(route *routing.Router, cfg *config.Config) {
	// The operations whose path ends in a wildcard with an ending, by their bare route.
	endings := map[string]map[string]web.Handler{}
	wildcard := map[string]string{}
	for _, operation := range Operations {
		if bare, name, ending := suffixed(operation.Path); ending != "" {
			key := operation.Method + " " + bare
			if endings[key] == nil {
				endings[key] = map[string]web.Handler{}
			}
			endings[key][ending], wildcard[key] = operation.Handler, name
		}
	}
	registered := map[string]bool{}
	for _, operation := range Operations {
		handler, path := operation.Handler, operation.Path
		if operation.Pattern != "" {
			path = operation.Pattern
		}
		if bare, _, ending := suffixed(path); ending != "" {
			// Registered with its bare route, or as one if there is none.
			if registered[operation.Method+" "+bare] || bareOperation(operation.Method, bare) {
				continue
			}
			handler, path = nil, bare
		}
		if key := operation.Method + " " + path; endings[key] != nil {
			handler = byEnding(wildcard[key], endings[key], handler)
			registered[key] = true
		}
		var guards []web.Middleware
		if operation.Uploads {
			guards = append(guards, web.MiddlewareFunc(input.Uploads))
		}
		if operation.LargeJSON {
			guards = append(guards, web.MiddlewareFunc(input.LargeJSON))
		}
		// A guest is turned away before anything is counted, as `auth:sanctum` comes
		// before a route's own limit in PHP.
		if operation.SignedIn {
			guards = append(guards, authentication.Required{})
			// Someone who owes a second step reaches only what they need to set one up
			// (the PHP application's RequireTwoStep, right after the sign-in check).
			if !setUpExempt(operation.Path) {
				guards = append(guards, authentication.SetUp{})
			}
		}
		if personal(operation.Path) {
			guards = append(guards, authentication.Personal{})
		}
		// A person's token is checked before anything is counted, as `auth:partner` is.
		if operation.Partner && operation.Application == "" {
			guards = append(guards, integrations.Person{})
		}
		// Counted before anything else, so a refused sign-in costs a try too: Laravel's
		// middleware priority puts `throttle` ahead of what the route lists before it.
		if operation.Throttle != nil {
			guards = append(guards, *operation.Throttle)
		}
		if operation.Confirmed {
			guards = append(guards, authentication.PasswordConfirmed{})
		}
		// After `password.confirm`, in the PHP routes' order.
		if operation.Passkeys {
			guards = append(guards, authentication.PasskeysAvailable{})
		}
		if operation.Agents {
			guards = append(guards, agents.Deployment{Any: true})
		}
		if operation.Organization {
			guards = append(guards, access.Organization{})
		}
		if operation.Runtime {
			guards = append(guards, devices.Runtime{})
		}
		if operation.Reporter {
			guards = append(guards, adapters.Reporter{})
		}
		switch {
		case operation.Application != "" && operation.Partner:
			guards = append(guards, integrations.Either{Ability: operation.Application})
		case operation.Application != "":
			guards = append(guards, integrations.Token{Ability: operation.Application})
		case operation.Partner:
			guards = append(guards, integrations.Partner{})
		}
		route.Middleware(guards...).Match([]string{operation.Method}, path, handler)
	}
}

// bareOperation tells whether an operation takes the bare path itself.
func bareOperation(method, path string) bool {
	for _, operation := range Operations {
		if operation.Method == method && operation.Path == path {
			return true
		}
	}

	return false
}

// personal are the operations that change how a person signs in, or let an agent act as
// them: a super administrator acting as that person cannot reach them.
func personal(path string) bool {
	switch {
	case path == "/v1/auth/confirm-password", strings.HasPrefix(path, "/v1/auth/confirm-passkey"),
		path == "/v1/me/two-step", strings.HasPrefix(path, "/v1/me/two-step/"),
		strings.HasPrefix(path, "/v1/me/passkeys"), strings.HasPrefix(path, "/v1/agent-authorizations/approve"),
		strings.HasPrefix(path, "/v1/sign-in-authorizations/"), strings.HasPrefix(path, "/v1/me/sign-in-approvals"):
		return true
	}

	return false
}

// setUpExempt are the operations a person who must set up two-step can still reach:
// RequireTwoStep::ALLOWED.
func setUpExempt(path string) bool {
	switch {
	case path == "/v1/me", path == "/v1/me/security", path == "/v1/auth/confirm-password", path == "/v1/auth/logout":
		return true
	case path == "/v1/me/two-step", strings.HasPrefix(path, "/v1/me/two-step/"),
		strings.HasPrefix(path, "/v1/me/passkeys"), strings.HasPrefix(path, "/v1/auth/confirm-passkey"):
		return true
	}

	return false
}

// Guards is the table as the progress check reads it.
type Guards struct {
	Method         string   `json:"method"`
	Path           string   `json:"path"`
	Authentication []string `json:"authentication"`
	// Abilities is the contract's `x-abilities` for a token.
	Abilities  map[string]any  `json:"abilities"`
	RateLimits []api.Described `json:"rate_limits"`
}

// Declared describes every operation's guards in the contract's own words.
func Declared() []Guards {
	declared := make([]Guards, len(Operations))
	for i, operation := range Operations {
		guards := Guards{Method: operation.Method, Path: "/api" + operation.Path, Authentication: []string{}, RateLimits: []api.Described{}}
		if operation.SignedIn {
			guards.Authentication = append(guards.Authentication, "session")
		}
		if operation.Throttle != nil {
			guards.RateLimits = operation.Throttle.Describe()
		}
		if operation.Application != "" {
			guards.Authentication = append(guards.Authentication, "applicationToken")
			guards.Abilities = abilitiesOf(operation.Application)
			guards.RateLimits = append(guards.RateLimits, api.Described{Limit: integrations.RequestsPerMinute, Per: "minute", Key: "application"})
		}
		if operation.Partner {
			guards.Authentication = append(guards.Authentication, "partnerToken")
			guards.RateLimits = append(guards.RateLimits, api.Described{Limit: integrations.PartnerPerMinute, Per: "minute", Key: "connection"},
				api.Described{Limit: integrations.PartnerPerHour, Per: "hour", Key: "connection"})
		}
		declared[i] = guards
	}

	return declared
}

// abilitiesOf is what a token must hold for an operation, as the contract writes it:
// the ability, and what AuthenticateApplication asks for besides.
func abilitiesOf(ability string) map[string]any {
	switch ability {
	case "events:read":
		return map[string]any{"all": []string{ability}, "any_of": [][]string{{"alerts:read", "geofences:read"}}}
	case "geofences:activate":
		return map[string]any{"all": []string{ability, "geofences:manage"}}
	case "telemetry:stream":
		return map[string]any{"all": []string{ability, "telemetry:read"}}
	}

	return map[string]any{"all": []string{ability}}
}

// WellFormed answers a path whose organization, device or other record is no UUID as
// the PHP application does: it is no route at all (`whereUuid`), whoever asks, so it
// gets no session either. It runs before the API's own middleware.
type WellFormed struct{}

// uuids are the path parameters the PHP routes constrained to UUIDs.
var uuids = map[string]bool{
	"{organization}": true, "{capture}": true, "{device}": true, "{operation}": true, "{site}": true, "{command}": true,
	"{connection}": true, "{gateway}": true, "{candidate}": true, "{run}": true, "{move}": true, "{dashboard}": true,
	"{invitation}": true, "{event}": true, "{alert}": true, "{delivery}": true, "{workflow}": true, "{uuid}": true, "{application}": true, "{batch}": true,
	"{ticket}": true, "{attachment}": true, "{geofence}": true, "{type}": true, "{entity}": true, "{taxRate}": true, "{billingPlan}": true, "{billingAccount}": true,
	"{adapter}": true, "{adapterProposal}": true, "{credential}": true, "{proposal}": true, "{secret}": true, "{conversation}": true, "{source}": true,
	"{profile}": true, "{group}": true, "{parameter}": true, "{address}": true, "{invoice}": true, "{creditNote}": true,
	"{binding}": true, "{scenario}": true, "{migration}": true, "{set}": true, "{signInApplication}": true, "{approval}": true, "{report}": true, "{edition}": true, "{calculation}": true, "{mute}": true,
}

// numbers are the path parameters the PHP routes constrained to numbers (`whereNumber`),
// each with the most digits it may have, or 0 for any number of them (a dashboard's
// version is `[0-9]{1,9}`).
var numbers = map[string]int{"{user}": 0, "{passkey}": 0, "{member}": 0, "{role}": 0, "{number}": 9, "{item}": 0, "{revision}": 0, "{line}": 0}

// shapes are the path parameters the PHP routes constrained with a pattern of their own
// (`->where('preset', '[a-z_]+')`).
var shapes = map[string]*regexp.Regexp{
	"{preset}": regexp.MustCompile(`^[a-z_]+$`),
	// A Help article's slug.
	"{slug}": regexp.MustCompile(`^[a-z][a-z0-9-]*$`),
	// A piece of the guides' news.
	"{id}": regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,79}$`),
	// An AI provider the assistant lists (`whereIn('provider', ...)`).
	"{provider}": regexp.MustCompile(`^(openai|anthropic)$`),
	// An allowance kind and an overridable price.
	"{kind}":  regexp.MustCompile(`^(alerts|sms|devices|data_points|retention_days|organizations|branding|custom_domain|hide_powered_by)$`),
	"{price}": regexp.MustCompile(`^(base_price|alert_overage_price|data_point_overage_price)$`),
	// A brand image's public name: its UUID, then the start of its content hash.
	"{asset}":   regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}[0-9a-f]{12}$`),
	"{variant}": regexp.MustCompile(`^[a-z0-9]{1,16}$`),
}

// imageRoles are the roles a brand image plays.
var imageRoles = regexp.MustCompile(`^(logo|logo_dark|icon)$`)

func number(segment string) bool {
	_, constrained := numbers[segment]

	return constrained
}

func digits(value string, most int) bool {
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}

	return value != "" && (most == 0 || len(value) <= most)
}

func (WellFormed) Handle(r *web.Request, next web.Next) *web.Response {
	asked := strings.Split(r.URL.Path, "/")
	// A path that one route takes is that route's, though another's constraint refuses
	// it (`tickets/summary` beside `tickets/{ticket}`).
	refused := false
	for _, operation := range Operations {
		if operation.Method != r.Method {
			continue
		}
		path := strings.Split("/api"+operation.Path, "/")
		if len(path) != len(asked) {
			continue
		}
		matches, wellFormed := true, true
		for i, segment := range path {
			switch {
			case segment == "{role}" && i > 0 && path[i-1] == "images":
				// A brand image's role (`whereIn('role', BrandAsset::ROLES)`).
				wellFormed = wellFormed && imageRoles.MatchString(asked[i])
			case segment == "{name}" && i > 0 && path[i-1] == "icons":
				// One of the portal's five icon paths (`whereIn('name', PortalBootstrap::ICONS)`).
				_, icon := branding.Icons[asked[i]]
				wellFormed = wellFormed && icon
			case uuids[segment]:
				wellFormed = wellFormed && api.IsUUID(asked[i])
			case strings.HasPrefix(segment, "{") && !strings.HasSuffix(segment, "}"):
				// A wildcard with an ending (`{invoice}.csv`): the ending, then the wildcard's shape.
				_, name, ending := suffixed("/" + segment)
				value, ends := strings.CutSuffix(asked[i], ending)
				matches = matches && ends
				wellFormed = wellFormed && (!uuids["{"+name+"}"] || api.IsUUID(value))
			case number(segment):
				wellFormed = wellFormed && digits(asked[i], numbers[segment])
			case shapes[segment] != nil:
				wellFormed = wellFormed && shapes[segment].MatchString(asked[i])
			case strings.HasPrefix(segment, "{"):
			default:
				matches = matches && segment == asked[i]
			}
		}
		switch {
		case matches && wellFormed:
			return next(r)
		case matches:
			refused = true
		}
	}
	if refused {
		return api.RouteNotFound(r)
	}

	return next(r)
}
