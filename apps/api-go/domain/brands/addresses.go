package brands

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"
	"golang.org/x/net/idna"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/billing"
	"app/domain/branding"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A billing account's portal addresses (spec 036, ADR-050), as the PHP application's
// PortalAddresses keeps them: a name under the platform's domain, and a custom domain
// the account proves it controls with a CNAME record. Owners claim, check and give
// them up; platform staff do the same for any account, and suspend and restore them.

// addressClass is the PHP model a missing `{address}` is named by.
const addressClass = `App\Domain\Branding\Models\PortalAddress`

// unreachableAfter is how many failed checks make a serving domain unreachable
// (`branding.unreachable_after`).
const unreachableAfter = 3

// certificateProbe is how long a certificate read may take
// (`branding.certificate_probe_seconds`).
const certificateProbe = 10 * time.Second

// The states a custom domain's scheduled check looks at.
var checked = []string{"waiting_dns", "active", "unreachable"}

// listed are the states the staff list shows.
var listed = []string{"waiting_dns", "active", "unreachable", "suspended", "lapsed"}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,38})[a-z0-9]$`)
	schemeAhead = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
	label       = `[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?`
	domainShape = regexp.MustCompile(`^` + label + `(?:\.` + label + `)*$`)
	numericTail = regexp.MustCompile(`\.[0-9]+$`)
	nonASCII    = regexp.MustCompile(`[^\x20-\x7e]`)
	// idnaLookup is idn_to_ascii with IDNA_DEFAULT and the UTS #46 variant.
	idnaLookup = idna.New(idna.MapForLookup(), idna.Transitional(true))
)

// OwnedName answers `PUT /v1/billing-accounts/{billingAccount}/addresses/name`
// (`v1.billing-accounts.addresses.name`): claims a name under the platform's domain,
// or renames the one the account holds.
func OwnedName(r *web.Request) *web.Response {
	found, refused := owned(r, false)
	if refused != nil {
		return refused
	}
	if allowed, err := branding.Allows(r, found.ID, "branding"); err != nil {
		return web.Fail(err)
	} else if !allowed {
		return branding.Refusal(http.StatusForbidden, "branding_not_allowed", "Branding is not part of this billing account's plan.", "")
	}

	return claimNameAnswer(r, found)
}

// PlatformName answers `PUT /v1/admin/billing-accounts/{billingAccount}/addresses/name`
// (`v1.admin.billing-accounts.addresses.name`).
func PlatformName(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}

	return claimNameAnswer(r, found)
}

// OwnedDomain answers `PUT /v1/billing-accounts/{billingAccount}/addresses/domain`
// (`v1.billing-accounts.addresses.domain`): asks for a custom domain, which serves once
// its CNAME record is found.
func OwnedDomain(r *web.Request) *web.Response {
	found, refused := owned(r, false)
	if refused != nil {
		return refused
	}
	branded, err := branding.Allows(r, found.ID, "branding")
	if err != nil {
		return web.Fail(err)
	}
	domains, err := branding.Allows(r, found.ID, "custom_domain")
	if err != nil {
		return web.Fail(err)
	}
	if !branded || !domains {
		return branding.Refusal(http.StatusForbidden, "custom_domain_not_allowed", "A custom domain is not part of this billing account's plan.", "")
	}

	return claimDomainAnswer(r, found)
}

// PlatformDomain answers `PUT /v1/admin/billing-accounts/{billingAccount}/addresses/domain`
// (`v1.admin.billing-accounts.addresses.domain`).
func PlatformDomain(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}

	return claimDomainAnswer(r, found)
}

// OwnedCheck answers `POST /v1/billing-accounts/{billingAccount}/addresses/{address}/check`
// (`v1.billing-accounts.addresses.check`): looks the domain's record up now, at most
// once a minute.
func OwnedCheck(r *web.Request) *web.Response {
	found, refused := owned(r, false)
	if refused != nil {
		return refused
	}

	return checkAnswer(r, found)
}

// PlatformCheck answers `POST /v1/admin/billing-accounts/{billingAccount}/addresses/{address}/check`
// (`v1.admin.billing-accounts.addresses.check`).
func PlatformCheck(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}

	return checkAnswer(r, found)
}

// OwnedRelease answers `DELETE /v1/billing-accounts/{billingAccount}/addresses/{address}`
// (`v1.billing-accounts.addresses.destroy`): gives an address up. A suspended one is
// staff's to lift first.
func OwnedRelease(r *web.Request) *web.Response {
	found, refused := owned(r, false)
	if refused != nil {
		return refused
	}
	address, refused := accountAddress(r, found)
	if refused != nil {
		return refused
	}
	if address.State == "suspended" {
		return branding.Refusal(http.StatusConflict, "suspended", "This address is suspended. Contact support to remove it.", "")
	}

	return releaseAnswer(r, address)
}

// PlatformRelease answers `DELETE /v1/admin/billing-accounts/{billingAccount}/addresses/{address}`
// (`v1.admin.billing-accounts.addresses.destroy`).
func PlatformRelease(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}
	address, refused := accountAddress(r, found)
	if refused != nil {
		return refused
	}

	return releaseAnswer(r, address)
}

// PlatformAddresses answers `GET /v1/admin/portal-addresses`
// (`v1.admin.portal-addresses.index`): every address that is not given up, by host,
// filtered by state and by host or account name.
func PlatformAddresses(r *web.Request) *web.Response {
	if refused := platformStaff(r); refused != nil {
		return refused
	}
	query := api.Query(r)
	fields := queryObject(query)
	if invalid := rules.Validate(fields, [][2]string{
		{"state", "nullable|in:" + strings.Join(listed, ",")}, {"search", "nullable|string|max:255"}, {"per_page", "nullable|integer"},
	}); invalid.Any() {
		return invalid.Response()
	}
	text := func(key string) string {
		value, _ := query[key].(string)

		return value
	}
	state, search := text("state"), strings.Trim(text("search"), " \t\n\r\x00\x0B")
	where, args := ` where address.state in (`, []any{}
	states := listed
	if state != "" {
		states = []string{state}
	}
	for i, value := range states {
		if i > 0 {
			where += `, `
		}
		where += `?`
		args = append(args, value)
	}
	where += `)`
	if search != "" {
		where += ` and (address.host::text ilike ? or exists (select 1 from public.billing_accounts account
			where account.id = address.billing_account_id and account.deleted_at is null and account.name::text ilike ?))`
		args = append(args, "%"+search+"%", "%"+search+"%")
	}
	perPage := 25
	if value, given := query["per_page"]; given {
		perPage = min(max(phpInt(value), 1), 100)
	}
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](r, `select count(*) from public.portal_addresses address`+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[branding.Address](r, `select `+qualified("address")+` from public.portal_addresses address`+where+`
		order by address.host limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}
	views := make([]platformView, 0, len(rows))
	for i := range rows {
		view, err := platformViewOf(r, &rows[i])
		if err != nil {
			return web.Fail(err)
		}
		views = append(views, *view)
	}

	return web.JSON(api.Paginate(r, views, total, page, perPage))
}

// PlatformSuspend answers `POST /v1/admin/portal-addresses/{address}/suspend`
// (`v1.admin.portal-addresses.suspend`): staff stop an address; its owner sees it
// suspended and cannot change or remove it.
func PlatformSuspend(r *web.Request) *web.Response {
	address, refused := staffAddress(r)
	if refused != nil {
		return refused
	}
	if address.State != "suspended" {
		user := authentication.Current(r)
		at := now(r)
		err := db.Transaction(r, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, `update public.portal_addresses set state = 'suspended', suspended_at = ?, suspended_by = ?, updated_at = ?
				where id = ?`, at, user.ID, at, address.ID); err != nil {
				return err
			}

			return recordAddress(ctx, "portal_address.suspended", &user.ID, address, map[string]any{"host": address.Host})
		})
		if err != nil {
			return web.Fail(err)
		}
		address.State, address.SuspendedAt, address.SuspendedBy = "suspended", &at, &user.ID
	}

	return platformAnswer(r, address)
}

// PlatformRestore answers `POST /v1/admin/portal-addresses/{address}/restore`
// (`v1.admin.portal-addresses.restore`): staff lift a suspension. A name serves at
// once; a custom domain waits again, gets seven fresh days and is checked now.
func PlatformRestore(r *web.Request) *web.Response {
	address, refused := staffAddress(r)
	if refused != nil {
		return refused
	}
	if address.State == "suspended" {
		user := authentication.Current(r)
		at := now(r)
		err := db.Transaction(r, func(ctx context.Context) error {
			if address.Kind == "name" {
				address.State = "active"
				if _, err := db.Exec(ctx, `update public.portal_addresses set state = 'active', suspended_at = null, suspended_by = null, updated_at = ?
					where id = ?`, at, address.ID); err != nil {
					return err
				}
			} else {
				address.State, address.ClaimedAt, address.FailedChecks, address.UnreachableSince = "waiting_dns", &at, 0, nil
				if _, err := db.Exec(ctx, `update public.portal_addresses set state = 'waiting_dns', suspended_at = null, suspended_by = null,
					claimed_at = ?, failed_checks = 0, unreachable_since = null, updated_at = ? where id = ?`, at, at, address.ID); err != nil {
					return err
				}
			}
			address.SuspendedAt, address.SuspendedBy = nil, nil

			return recordAddress(ctx, "portal_address.restored", &user.ID, address, map[string]any{"host": address.Host})
		})
		if err != nil {
			return web.Fail(err)
		}
		if err := check(r, address); err != nil {
			return web.Fail(err)
		}
	}

	return platformAnswer(r, address)
}

// platformStaff refuses anyone but platform staff who manage organizations.
func platformStaff(r *web.Request) *web.Response {
	_, refused := platformAccountOf(r, false)

	return refused
}

// staffAddress is the address a staff path names: the permission first, then the
// address, which must still be held.
func staffAddress(r *web.Request) (*branding.Address, *web.Response) {
	if refused := platformStaff(r); refused != nil {
		return nil, refused
	}
	named := r.PathValue("address")
	found, err := db.Select[branding.Address](r, `select `+branding.AddressColumns+` from public.portal_addresses where uuid = ?::uuid`, named)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 {
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+addressClass+"] "+named))
	}
	if !found[0].Live() {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return &found[0], nil
}

// accountAddress is one of the account's live addresses by the path's UUID.
func accountAddress(r *web.Request, found *account) (*branding.Address, *web.Response) {
	list, err := branding.AccountAddresses(r, found.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	for i := range list {
		if list[i].UUID == r.PathValue("address") {
			return &list[i], nil
		}
	}

	return nil, api.Message(http.StatusNotFound, "")
}

func claimNameAnswer(r *web.Request, found *account) *web.Response {
	name, refused := requiredText(r, "name", 63)
	if refused != nil {
		return refused
	}
	address, err := claimName(r, found, name, authentication.Current(r).ID)
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return addressAnswer(r, address)
}

func claimDomainAnswer(r *web.Request, found *account) *web.Response {
	host, refused := requiredText(r, "host", 260)
	if refused != nil {
		return refused
	}
	address, err := claimDomain(r, found, host, authentication.Current(r).ID)
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return addressAnswer(r, address)
}

// requiredText validates a field as required|string|max.
func requiredText(r *web.Request, field string, max int) (string, *web.Response) {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{field, "required|string|max:" + strconv.Itoa(max)}}); invalid.Any() {
		return "", invalid.Response()
	}

	return rules.String(fields.Values[field]), nil
}

func checkAnswer(r *web.Request, found *account) *web.Response {
	address, refused := accountAddress(r, found)
	if refused != nil {
		return refused
	}
	// At most once a minute for each address.
	limited, retryAfter, err := api.Attempt(r, "portal-address-check:"+strconv.FormatInt(address.ID, 10), api.Rule{Max: 1, Every: time.Minute})
	if err != nil {
		return web.Fail(err)
	}
	if limited {
		return web.JSON(struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		}{"This address was checked a moment ago. Try again in a minute.", "checked_recently"}).
			WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", strconv.Itoa(retryAfter))
	}
	if err := check(r, address); err != nil {
		return web.Fail(err)
	}

	return addressAnswer(r, address)
}

func releaseAnswer(r *web.Request, address *branding.Address) *web.Response {
	user := authentication.Current(r)
	if err := db.Transaction(r, func(ctx context.Context) error {
		return release(ctx, address, &user.ID, "removed")
	}); err != nil {
		return web.Fail(err)
	}

	return &web.Response{Status: http.StatusNoContent}
}

// addressAnswer is PortalAddressResource for one address.
func addressAnswer(r *web.Request, address *branding.Address) *web.Response {
	views, err := branding.AddressViews(r, *address.BillingAccountID, []branding.Address{*address})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]branding.AddressView{"data": views[0]})
}

// platformView is PlatformPortalAddressResource: an address as staff see it, with its
// account.
type platformView struct {
	UUID                 string           `json:"uuid"`
	Kind                 string           `json:"kind"`
	Host                 string           `json:"host"`
	URL                  string           `json:"url"`
	State                string           `json:"state"`
	Main                 bool             `json:"main"`
	Serving              bool             `json:"serving"`
	BillingAccount       *accountName     `json:"billing_account"`
	ClaimedAt            *string          `json:"claimed_at"`
	ActivatedAt          *string          `json:"activated_at"`
	LastCheckedAt        *string          `json:"last_checked_at"`
	UnreachableSince     *string          `json:"unreachable_since"`
	SuspendedAt          *string          `json:"suspended_at"`
	SuspendedByUserID    *int64           `json:"suspended_by_user_id"`
	Record               *branding.Record `json:"record"`
	LapsesAt             *string          `json:"lapses_at"`
	LapsedAt             *string          `json:"lapsed_at"`
	ReleasesAt           *string          `json:"releases_at"`
	CertificateExpiresAt *string          `json:"certificate_expires_at"`
	CertificateExpiring  bool             `json:"certificate_expiring"`
}

type accountName struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func platformViewOf(ctx context.Context, address *branding.Address) (*platformView, error) {
	var holder *accountName
	if address.BillingAccountID != nil {
		found, err := db.Select[accountName](ctx, `select uuid::text as uuid, name from public.billing_accounts
			where id = ? and deleted_at is null`, *address.BillingAccountID)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			holder = &found[0]
		}
	}
	// An address whose account is gone has no main address and nothing allowed: no
	// account has the id 0.
	holderID := int64(0)
	if holder != nil {
		holderID = *address.BillingAccountID
	}
	views, err := branding.AddressViews(ctx, holderID, []branding.Address{*address})
	if err != nil {
		return nil, err
	}
	view := views[0]
	serving := false
	if holder != nil && address.Serving() {
		allowed, err := branding.AllowsAddress(ctx, address)
		if err != nil {
			return nil, err
		}
		serving = allowed
	}

	return &platformView{
		UUID: view.UUID, Kind: view.Kind, Host: view.Host, URL: view.URL, State: view.State, Main: view.Main, Serving: serving,
		BillingAccount: holder, ClaimedAt: view.ClaimedAt, ActivatedAt: view.ActivatedAt, LastCheckedAt: view.LastCheckedAt,
		UnreachableSince: view.UnreachableSince, SuspendedAt: view.SuspendedAt, SuspendedByUserID: address.SuspendedBy,
		Record: view.Record, LapsesAt: view.LapsesAt, LapsedAt: view.LapsedAt, ReleasesAt: view.ReleasesAt,
		CertificateExpiresAt: view.CertificateExpiresAt, CertificateExpiring: view.CertificateExpiring,
	}, nil
}

func platformAnswer(r *web.Request, address *branding.Address) *web.Response {
	view, err := platformViewOf(r, address)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]*platformView{"data": view})
}

// claimName is PortalAddresses::claimName.
func claimName(r *web.Request, found *account, name string, actor int64) (*branding.Address, error) {
	deployment := settings.From(r)
	if !deployment.AddressesEnabled {
		return nil, input.Refuse(branding.Refusal(http.StatusConflict, "addresses_unavailable", "Portal addresses are not available on this deployment.", ""))
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if !namePattern.MatchString(name) || strings.Contains(name, "--") {
		return nil, input.Refuse(branding.Refusal(http.StatusUnprocessableEntity, "name_invalid",
			"Use 3 to 40 letters, numbers and single hyphens, starting and ending with a letter or number.", "name"))
	}
	if branding.Reserved(name) {
		return nil, input.Refuse(branding.Refusal(http.StatusConflict, "name_reserved", "This name is reserved. Choose another.", ""))
	}
	host := name + "." + deployment.AddressesDomain
	nameTaken := input.Refuse(branding.Refusal(http.StatusConflict, "name_taken", "This name is taken. Choose another.", ""))
	var claimed *branding.Address
	err := db.Transaction(r, func(ctx context.Context) error {
		// The account row serialises its claims; the unique host settles two accounts.
		if _, err := db.Exec(ctx, `select id from public.billing_accounts where id = ? for update`, found.ID); err != nil {
			return err
		}
		current, err := liveAddress(ctx, found.ID, "name")
		if err != nil {
			return err
		}
		if current != nil && current.Host == host {
			claimed = current

			return nil
		}
		if current != nil && current.State == "suspended" {
			return input.Refuse(branding.Refusal(http.StatusConflict, "suspended", "This address is suspended. Contact support to change it.", ""))
		}
		held, err := heldAddress(ctx, host)
		if err != nil {
			return err
		}
		at := now(ctx)
		if held != nil && (held.BillingAccountID == nil || *held.BillingAccountID != found.ID) {
			free := !held.Live() && (held.ReleasedAt == nil || !held.ReleasedAt.After(at.AddDate(0, 0, -branding.HoldDays)))
			if !free {
				return nameTaken
			}
			if _, err := db.Exec(ctx, `delete from public.portal_addresses where id = ?`, held.ID); err != nil {
				return err
			}
			held = nil
		}
		if current != nil {
			// Released before the new row takes the account's one live name.
			if _, err := db.Exec(ctx, `update public.portal_addresses set state = 'released', released_at = ?, redirect_to_id = null, updated_at = ?
				where id = ?`, at, at, current.ID); err != nil {
				return err
			}
		}
		// The account taking back a name it released keeps the row.
		var id int64
		if held != nil {
			id = held.ID
			_, err = db.Exec(ctx, `update public.portal_addresses set billing_account_id = ?, kind = 'name', host = ?, state = 'active', claimed_by = ?,
				claimed_at = ?, activated_at = ?, suspended_at = null, suspended_by = null, released_at = null, allowance_off_since = null,
				redirect_to_id = null, updated_at = ? where id = ?`, found.ID, host, actor, at, at, at, id)
		} else {
			id, err = db.SelectOne[int64](ctx, `insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, claimed_by,
					claimed_at, activated_at, created_at, updated_at)
				values (?, ?, 'name', ?, 'active', ?, ?, ?, ?, ?) returning id`, uuid.Must(uuid.NewV7()).String(), found.ID, host, actor, at, at, at, at)
		}
		if err != nil {
			return err
		}
		details := map[string]any{"host": host, "kind": "name"}
		if current != nil {
			// The old name, and any name renamed before it, now lead to the new one.
			if _, err := db.Exec(ctx, `update public.portal_addresses set redirect_to_id = ?, updated_at = ? where redirect_to_id = ?`, id, at, current.ID); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `update public.portal_addresses set redirect_to_id = ?, updated_at = ? where id = ?`, id, at, current.ID); err != nil {
				return err
			}
			details["replaced"] = current.Host
		}
		if err := ownBrand(ctx, found.ID); err != nil {
			return err
		}
		if claimed, err = addressByID(ctx, id); err != nil {
			return err
		}

		return recordAccount(ctx, "portal_address.claimed", &actor, found, details)
	})
	if uniqueViolation(err) {
		// Two accounts asked for one name at the same moment.
		return nil, nameTaken
	}

	return claimed, err
}

// claimDomain is PortalAddresses::claimDomain.
func claimDomain(r *web.Request, found *account, given string, actor int64) (*branding.Address, error) {
	deployment := settings.From(r)
	if !deployment.AddressesEnabled {
		return nil, input.Refuse(branding.Refusal(http.StatusConflict, "addresses_unavailable", "Portal addresses are not available on this deployment.", ""))
	}
	host, refused := domainHost(deployment, given)
	if refused != nil {
		return nil, input.Refuse(refused)
	}
	hostTaken := input.Refuse(branding.Refusal(http.StatusConflict, "host_taken", "This domain is already in use.", ""))
	var claimed *branding.Address
	err := db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.billing_accounts where id = ? for update`, found.ID); err != nil {
			return err
		}
		current, err := liveAddress(ctx, found.ID, "domain")
		if err != nil {
			return err
		}
		if current != nil && current.Host == host {
			claimed = current

			return nil
		}
		if current != nil {
			return input.Refuse(branding.Refusal(http.StatusConflict, "domain_exists", "This billing account already has a domain. Remove it before adding another.", ""))
		}
		held, err := heldAddress(ctx, host)
		if err != nil {
			return err
		}
		at := now(ctx)
		if held != nil && (held.BillingAccountID == nil || *held.BillingAccountID != found.ID) {
			if held.Live() {
				return hostTaken
			}
			// Only a domain that served is held: a request that never found its record
			// frees the name at once.
			if held.ActivatedAt != nil && held.ReleasedAt != nil && held.ReleasedAt.After(at.AddDate(0, 0, -branding.HoldDays)) {
				return input.Refuse(branding.Refusal(http.StatusConflict, "host_held", "This domain was used by another account recently. Try again later, or contact support.", ""))
			}
			if _, err := db.Exec(ctx, `delete from public.portal_addresses where id = ?`, held.ID); err != nil {
				return err
			}
			held = nil
		}
		token := make([]byte, 10)
		if _, err := rand.Read(token); err != nil {
			return err
		}
		var id int64
		if held != nil {
			id = held.ID
			_, err = db.Exec(ctx, `update public.portal_addresses set billing_account_id = ?, kind = 'domain', host = ?, state = 'waiting_dns',
				claim_token = ?, claimed_by = ?, claimed_at = ?, activated_at = null, last_checked_at = null, last_reachable_at = null,
				failed_checks = 0, unreachable_since = null, suspended_at = null, suspended_by = null, released_at = null,
				allowance_off_since = null, redirect_to_id = null, updated_at = ? where id = ?`, found.ID, host, hex.EncodeToString(token), actor, at, at, id)
		} else {
			id, err = db.SelectOne[int64](ctx, `insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, claim_token,
					claimed_by, claimed_at, failed_checks, created_at, updated_at)
				values (?, ?, 'domain', ?, 'waiting_dns', ?, ?, ?, 0, ?, ?) returning id`, uuid.Must(uuid.NewV7()).String(), found.ID, host,
				hex.EncodeToString(token), actor, at, at, at)
		}
		if err != nil {
			return err
		}
		if err := ownBrand(ctx, found.ID); err != nil {
			return err
		}
		if claimed, err = addressByID(ctx, id); err != nil {
			return err
		}

		return recordAccount(ctx, "portal_address.claimed", &actor, found, map[string]any{"host": host, "kind": "domain"})
	})
	if uniqueViolation(err) {
		return nil, hostTaken
	}

	return claimed, err
}

// domainHost is a custom domain as it is stored, or the refusal that explains what is
// wrong with it.
func domainHost(deployment *settings.Settings, given string) (string, *web.Response) {
	host := branding.Host(schemeAhead.ReplaceAllString(strings.TrimSpace(given), ""))
	host, _, _ = strings.Cut(host, "/")
	if nonASCII.MatchString(host) {
		ascii, err := idnaLookup.ToASCII(host)
		if err != nil {
			ascii = ""
		}
		host = ascii
	}
	if len(host) > 253 || !domainShape.MatchString(host) || net.ParseIP(host) != nil || numericTail.MatchString(host) {
		return "", branding.Refusal(http.StatusUnprocessableEntity, "host_invalid", "Enter a domain name such as portal.example.org.", "host")
	}
	domain := deployment.AddressesDomain
	if host == domain || strings.HasSuffix(host, "."+domain) {
		// Development only: with the DNS check off, a deeper name under the domain stands
		// in for a customer's domain, which no local resolver could find.
		standIn := !deployment.AddressesDNSCheck && host != domain && strings.Count(strings.TrimSuffix(host, "."+domain), ".") >= 1
		if !standIn {
			return "", branding.Refusal(http.StatusUnprocessableEntity, "platform_domain", "This name is under the platform's own domain. Choose a name there instead.", "host")
		}
	}
	if strings.Count(host, ".") < 2 {
		return "", branding.Refusal(http.StatusUnprocessableEntity, "bare_domain", "Use a subdomain such as portal."+host+". A bare domain cannot point here with a CNAME record.", "host")
	}

	return host, nil
}

// check is PortalAddresses::check: looks a custom domain's record up and moves the
// address between its states. An unreachable address keeps serving.
func check(ctx context.Context, address *branding.Address) error {
	if address.Kind != "domain" || !slices.Contains(checked, address.State) {
		return nil
	}
	pointed := pointsHere(ctx, address)
	at := now(ctx)
	before := address.State
	event := ""
	sets := []string{"last_checked_at = ?"}
	args := []any{at}
	address.LastCheckedAt = &at
	switch {
	case pointed:
		sets = append(sets, "last_reachable_at = ?", "failed_checks = 0", "unreachable_since = null", "state = 'active'")
		args = append(args, at)
		address.FailedChecks, address.UnreachableSince, address.State = 0, nil, "active"
		switch before {
		case "waiting_dns":
			// A new activation: sessions from an earlier one do not carry over.
			sets = append(sets, "activated_at = ?")
			args = append(args, at)
			address.ActivatedAt = &at
			event = "portal_address.activated"
		case "unreachable":
			event = "portal_address.recovered"
		}
	case before == "waiting_dns":
		if address.ClaimedAt == nil || !address.ClaimedAt.After(at.AddDate(0, 0, -branding.ClaimDays)) {
			sets = append(sets, "state = 'lapsed'", "released_at = ?")
			args = append(args, at)
			address.State, address.ReleasedAt = "lapsed", &at
			event = "portal_address.lapsed"
		}
	case before == "active":
		address.FailedChecks++
		sets = append(sets, "failed_checks = ?")
		args = append(args, address.FailedChecks)
		if address.FailedChecks >= unreachableAfter {
			sets = append(sets, "state = 'unreachable'", "unreachable_since = ?")
			args = append(args, at)
			address.State, address.UnreachableSince = "unreachable", &at
			event = "portal_address.unreachable"
		}
	default:
		address.FailedChecks++
		sets = append(sets, "failed_checks = ?")
		args = append(args, address.FailedChecks)
	}
	// A serving domain's certificate is read from the proxy on the same run. A read that
	// fails keeps the last known expiry.
	probe := strings.TrimSpace(settings.From(ctx).CertificateProbe)
	if (address.State == "active" || address.State == "unreachable") && probe != "" {
		sets = append(sets, "certificate_checked_at = ?")
		args = append(args, at)
		if expires := certificateExpiry(ctx, probe, address.Host); expires != nil {
			sets = append(sets, "certificate_expires_at = ?")
			args = append(args, *expires)
			address.CertificateExpiresAt = expires
		}
	}
	sets = append(sets, "updated_at = ?")
	args = append(args, at, address.ID, before)

	return db.Transaction(ctx, func(ctx context.Context) error {
		// The lookups take a while: an address suspended or released meanwhile keeps
		// that decision, and what was found is dropped.
		result, err := db.Exec(ctx, `update public.portal_addresses set `+strings.Join(sets, ", ")+` where id = ? and state = ?`, args...)
		if err != nil {
			return err
		}
		if written, err := result.RowsAffected(); err != nil {
			return err
		} else if written == 0 {
			current, err := addressByID(ctx, address.ID)
			if err == nil && current != nil {
				*address = *current
			}

			return err
		}
		if event == "" {
			return nil
		}
		// Recorded with no actor: the scheduled check, or the owner's Check now, only read DNS.
		if err := recordAddress(ctx, event, nil, address, map[string]any{"host": address.Host}); err != nil {
			return err
		}
		// The owners hear of the two changes they must act on.
		switch event {
		case "portal_address.lapsed":
			return tell(ctx, address, "lapsed", at, branding.ClaimDays)
		case "portal_address.unreachable":
			return tell(ctx, address, "unreachable", at, 0)
		}

		return nil
	})
}

// tell mails the account's owners about an address, once for each time it happens.
func tell(ctx context.Context, address *branding.Address, event string, at time.Time, days int) error {
	if address.BillingAccountID == nil {
		return nil
	}
	holder, err := db.Select[accountName](ctx, `select uuid::text as uuid, name from public.billing_accounts where id = ? and deleted_at is null`,
		*address.BillingAccountID)
	if err != nil || len(holder) == 0 {
		return err
	}
	message := billing.BillingMail{Kind: "address_" + event, AccountUUID: holder[0].UUID, AccountName: holder[0].Name, Host: address.Host, Days: days}
	if event == "unreachable" {
		if record := branding.RecordOf(ctx, address); record != nil {
			message.Record = record.Value
		}
	}
	_, err = billing.SendNotice(ctx, *address.BillingAccountID, "address_"+event, address.UUID+":"+strconv.FormatInt(at.Unix(), 10), message)

	return err
}

// pointsHere: the domain's CNAME record names this claim's target.
func pointsHere(ctx context.Context, address *branding.Address) bool {
	// Development has no DNS for a made-up domain.
	if !settings.From(ctx).AddressesDNSCheck {
		return true
	}
	record := branding.RecordOf(ctx, address)
	if record == nil {
		return false
	}
	target, err := net.DefaultResolver.LookupCNAME(ctx, address.Host)
	if err != nil {
		return false
	}

	return strings.TrimRight(strings.ToLower(target), ".") == strings.ToLower(record.Value)
}

// certificateExpiry is ProxyCertificateReader::expiresAt: the expiry of the certificate
// the deployment's proxy serves under the host's name. The certificate is read, not
// trusted. Nil when it cannot be read.
func certificateExpiry(ctx context.Context, probe, host string) *time.Time {
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: certificateProbe},
		Config: &tls.Config{ServerName: host, InsecureSkipVerify: true}} //nolint:gosec // only the expiry is read
	reading, cancel := context.WithTimeout(ctx, certificateProbe)
	defer cancel()
	connection, err := dialer.DialContext(reading, "tcp", probe)
	if err != nil {
		return nil
	}
	defer connection.Close()
	certificates := connection.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certificates) == 0 {
		return nil
	}
	until := certificates[0].NotAfter.UTC().Truncate(time.Second)

	return &until
}

// release is PortalAddresses::release: gives an address up. Its host is held for 30
// days.
func release(ctx context.Context, address *branding.Address, actor *int64, reason string) error {
	if !address.Live() {
		return nil
	}
	at := now(ctx)
	if _, err := db.Exec(ctx, `update public.portal_addresses set state = 'released', released_at = ?, redirect_to_id = null, updated_at = ?
		where id = ?`, at, at, address.ID); err != nil {
		return err
	}
	address.State, address.ReleasedAt = "released", &at

	return recordAddress(ctx, "portal_address.released", actor, address, map[string]any{"host": address.Host, "reason": reason})
}

func liveAddress(ctx context.Context, account int64, kind string) (*branding.Address, error) {
	found, err := db.Select[branding.Address](ctx, `select `+branding.AddressColumns+` from public.portal_addresses
		where billing_account_id = ? and kind = ? and state not in ('released', 'lapsed') for update`, account, kind)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

func heldAddress(ctx context.Context, host string) (*branding.Address, error) {
	found, err := db.Select[branding.Address](ctx, `select `+branding.AddressColumns+` from public.portal_addresses where host = ? for update`, host)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

func addressByID(ctx context.Context, id int64) (*branding.Address, error) {
	found, err := db.SelectOne[branding.Address](ctx, `select `+branding.AddressColumns+` from public.portal_addresses where id = ?`, id)

	return &found, err
}

// qualified is AddressColumns under a table alias.
func qualified(alias string) string {
	columns := strings.Split(branding.AddressColumns, ",")
	for i, column := range columns {
		column = strings.TrimSpace(column)
		if name, _, cast := strings.Cut(column, "::"); cast {
			column = alias + "." + name + "::" + strings.SplitN(column, "::", 2)[1]
		} else {
			column = alias + "." + column
		}
		columns[i] = column
	}

	return strings.Join(columns, ", ")
}

// recordAccount audits an address change on its account.
func recordAccount(ctx context.Context, action string, actor *int64, found *account, details map[string]any) error {
	return audit.Record(ctx, audit.Entry{Action: action, Actor: actor,
		Subject: &audit.Subject{Type: accountClass, ID: found.ID, UUID: found.UUID, Name: found.Name}, Details: details})
}

// recordAddress audits an address change on the address's account, if it still has one.
func recordAddress(ctx context.Context, action string, actor *int64, address *branding.Address, details map[string]any) error {
	entry := audit.Entry{Action: action, Actor: actor, Details: details}
	if address.BillingAccountID != nil {
		holder, err := db.Select[account](ctx, `select id, uuid::text as uuid, name from public.billing_accounts where id = ? and deleted_at is null`,
			*address.BillingAccountID)
		if err != nil {
			return err
		}
		if len(holder) > 0 {
			entry.Subject = &audit.Subject{Type: accountClass, ID: holder[0].ID, UUID: holder[0].UUID, Name: holder[0].Name}
		}
	}

	return audit.Record(ctx, entry)
}

// now is the moment a change is stamped with, to the second as the columns keep it.
func now(ctx context.Context) time.Time {
	return date.Now(ctx).UTC().Truncate(time.Second)
}

// uniqueViolation is whether the database refused a row it already has.
func uniqueViolation(err error) bool {
	var coded interface{ SQLState() string }

	return errors.As(err, &coded) && coded.SQLState() == "23505"
}

// queryObject is the query string as validation reads it: an empty value is null, as
// Laravel's ConvertEmptyStringsToNull leaves it.
func queryObject(query map[string]any) *php.Object {
	object := php.NewObject()
	for key, value := range query {
		switch value := value.(type) {
		case string:
			if value == "" {
				object.Set(key, nil)
			} else {
				object.Set(key, value)
			}
		case []any:
			list := make(php.List, len(value))
			for i, item := range value {
				list[i] = item
			}
			object.Set(key, list)
		default:
			object.Set(key, value)
		}
	}

	return object
}

// phpInt is PHP's `(int)` of a query value: the leading whole number, else 0.
func phpInt(value any) int {
	text, _ := value.(string)
	text = strings.TrimLeft(text, " \t\n\r\v\f")
	end := 0
	for end < len(text) && (text[end] >= '0' && text[end] <= '9' || end == 0 && (text[end] == '-' || text[end] == '+')) {
		end++
	}
	number, _ := strconv.Atoi(text[:end])

	return number
}
