package adapters

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/branding"
	"app/support/mailmessage"
	"app/support/php"
	"app/support/settings"
)

// CertificateDays is how far ahead adapters:check-certificates looks
// (CheckConnectionCertificates::DAYS).
const CertificateDays = 30

type certificateConnection struct {
	ID              int64
	UUID            string
	OrganizationID  int64
	Name            string
	ServerCert      *string
	ClientCert      *string
	ClientExpiresAt *time.Time
	Notices         *string
}

// CheckCertificates is `adapters:check-certificates` (spec 038 FR-043): it marks OPC UA
// connections whose certificates, the server's or the platform's for that connection,
// expire within 30 days, and tells the organization's people with Device.manage once
// per certificate. A renewed certificate clears its notice; an expired one keeps it. It
// answers how many certificates people were told about.
func CheckCertificates(ctx context.Context, now time.Time) (int, error) {
	connections, err := db.Select[certificateConnection](ctx, `select id, uuid::text as uuid, organization_id, name,
			server_certificate::text as server_cert, client_certificate as client_cert,
			client_certificate_expires_at as client_expires_at, certificate_notices::text as notices
		from public.adapter_connections order by id`)
	if err != nil {
		return 0, err
	}
	told := 0
	for _, connection := range connections {
		earlier, _ := php.ObjectOf(decoded(connection.Notices))
		notices := php.NewObject()
		for _, which := range []string{"server", "platform"} {
			print, expires := connection.certificate(which)
			if print == "" || expires == nil || expires.After(now.AddDate(0, 0, CertificateDays)) {
				continue
			}
			var notified php.Value
			if earlier != nil {
				if before, _ := php.ObjectOf(earlier.Values[which]); before != nil && before.Values["fingerprint"] == print {
					notified = before.Values["notified_at"]
				}
			}
			notice := php.NewObject()
			notice.Set("certificate", which)
			notice.Set("fingerprint", print)
			notice.Set("expires_at", expires.Format("2006-01-02T15:04:05-07:00"))
			notice.Set("notified_at", notified)
			notices.Set(which, php.Array(notice))
		}
		for _, which := range notices.Keys {
			notice, _ := php.ObjectOf(notices.Values[which])
			if notice.Values["notified_at"] != nil {
				continue
			}
			if err := tellCertificate(ctx, connection, which, notice); err != nil {
				return told, err
			}
			notice.Set("notified_at", now.UTC().Format("2006-01-02T15:04:05+00:00"))
			notices.Set(which, php.Array(notice))
			told++
		}
		// PHP's `($connection->certificate_notices ?? []) !== $notices`.
		before := decoded(connection.Notices)
		if before == nil {
			before = php.Array(php.NewObject())
		}
		if php.Identical(before, php.Array(notices)) {
			continue
		}
		var column any
		if len(notices.Keys) > 0 {
			column = string(php.Encode(php.Array(notices)))
		}
		if _, err := db.Exec(ctx, `update public.adapter_connections set certificate_notices = ?::json, updated_at = ? where id = ?`,
			column, date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime), connection.ID); err != nil {
			return told, err
		}
	}
	return told, nil
}

// certificate is CheckConnectionCertificates::certificates for one certificate: its
// fingerprint and when it expires.
func (c certificateConnection) certificate(which string) (string, *time.Time) {
	if which == "platform" {
		print, _ := fingerprint(textOf(c.ClientCert)).(string)
		if c.ClientExpiresAt == nil {
			return print, nil
		}
		at := time.Date(c.ClientExpiresAt.Year(), c.ClientExpiresAt.Month(), c.ClientExpiresAt.Day(), c.ClientExpiresAt.Hour(),
			c.ClientExpiresAt.Minute(), c.ClientExpiresAt.Second(), c.ClientExpiresAt.Nanosecond(), time.UTC)

		return print, &at
	}
	server, _ := php.ObjectOf(decoded(c.ServerCert))
	if server == nil {
		return "", nil
	}
	print, _ := server.Values["fingerprint"].(string)
	validTo, _ := server.Values["valid_to"].(string)
	if strings.TrimSpace(validTo) == "" {
		return print, nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if at, err := time.ParseInLocation(layout, validTo, time.UTC); err == nil {
			return print, &at
		}
	}

	return print, nil
}

func textOf(text *string) string {
	if text == nil {
		return ""
	}

	return *text
}

// tellCertificate is CheckConnectionCertificates::tell: the organization's managers
// get the mail, in the organization's brand when one is in effect, and the log records
// it.
func tellCertificate(ctx context.Context, connection certificateConnection, which string, notice *php.Object) error {
	organizations, err := db.Select[struct {
		UUID           string
		Name           string
		BillingAccount *int64
	}](ctx, `select uuid::text as uuid, name, billing_account_id as billing_account from public.organizations where id = ? and deleted_at is null`,
		connection.OrganizationID)
	if err != nil || len(organizations) == 0 {
		return err
	}
	organization := organizations[0]
	sources, err := db.Select[string](ctx, `select uuid::text from public.device_adapters where adapter_connection_id = ? order by name limit 1`, connection.ID)
	if err != nil {
		return err
	}
	members, err := db.Select[struct {
		ID    int64
		Email string
	}](ctx, `select users.id, users.email from public.users join public.organization_user membership on membership.user_id = users.id
		where membership.organization_id = ? order by users.id`, connection.OrganizationID)
	if err != nil {
		return err
	}
	expiresText, _ := notice.Values["expires_at"].(string)
	expires, _ := time.Parse(time.RFC3339, expiresText)
	path := "organizations/" + organization.UUID + "/device-adapters"
	if len(sources) > 0 {
		path += "/" + sources[0]
	}
	link, err := organizationLink(ctx, organization.BillingAccount, path)
	if err != nil {
		return err
	}
	brand, err := branding.MailBrand(ctx, connection.OrganizationID)
	if err != nil {
		return err
	}
	deployment := settings.From(ctx)
	message := CertificateMail(mailmessage.App{Name: deployment.AppName, URL: deployment.AppURL, Year: date.Now(ctx).Year(), Brand: brand},
		organization.Name, connection.Name, which, expires, date.Now(ctx), link)
	message.From = branding.MailSender(ctx, brand)
	told := 0
	for _, member := range members {
		held, err := authorization.HeldBy(ctx, member.ID)
		if err != nil {
			return err
		}
		if !held.In(connection.OrganizationID, "Device.manage") {
			continue
		}
		if err := notification.Send(ctx, message, notification.Routes{"mail": mail.Address{Email: member.Email}}); err != nil {
			return err
		}
		told++
	}
	organizationID := connection.OrganizationID

	return audit.Record(ctx, audit.Entry{Action: "device.adapter_connection.certificate_expiring", Organization: &organizationID,
		SubjectUUID: connection.UUID, Details: map[string]any{"name": connection.Name, "certificate": which, "expires_at": expiresText, "told": told}})
}

// organizationLink is PortalLinks::forOrganization: the account's main portal address,
// or the platform's portal.
func organizationLink(ctx context.Context, account *int64, path string) (string, error) {
	base, err := branding.MainURL(ctx, account)
	if err != nil {
		return "", err
	}
	root := strings.TrimRight(settings.From(ctx).Portal, "/")
	if base != nil {
		root = strings.TrimRight(*base, "/")
	}

	return root + "/" + strings.TrimLeft(path, "/"), nil
}

// certificateMail is a CertificateExpiringNotification; From carries a brand's name.
type certificateMail struct {
	Message mailmessage.Message
	App     mailmessage.App
	From    mail.Address
}

// Messages renders the mail.
func (n certificateMail) Messages(_ context.Context, _ notification.Routes) (notification.Messages, error) {
	html, text, err := n.Message.Render(n.App)
	if err != nil {
		return notification.Messages{}, err
	}

	return notification.Messages{Mail: mail.Message{From: n.From, Subject: n.Message.Subject, HTML: html, Text: text}}, nil
}

// CertificateMail is CertificateExpiringNotification::toMail: the server's or the
// platform's certificate of a connection expires soon, or has, in app's brand if any.
func CertificateMail(app mailmessage.App, organization, connection, which string, expires, now time.Time, link string) certificateMail {
	expired := expires.Before(now)
	when := expires.Format("Mon, Jan 2, 2006")
	whose := "The platform's certificate"
	next := "The server will refuse the connection once it expires. Ask your platform operator for a new one, which then goes on the server's trusted list."
	if which == "server" {
		whose = "The server's certificate"
		next = "Ask the site to renew it. When the server presents the new certificate, collecting stops until someone accepts it on the data source."
	}
	subject := fmt.Sprintf("%s for \"%s\" expires on %s", whose, connection, when)
	greeting := "A connection certificate expires soon"
	state := "expires on " + when
	if expired {
		subject = fmt.Sprintf("%s for \"%s\" has expired", whose, connection)
		greeting = "A connection certificate has expired"
		state = "expired on " + when
	}

	return certificateMail{App: app, Message: mailmessage.Message{
		Subject:    subject,
		Greeting:   greeting,
		Intro:      []string{fmt.Sprintf("%s for the OPC UA connection \"%s\" in %s %s.", whose, connection, organization, state), next},
		ActionText: "Open the data source",
		ActionURL:  link,
	}}
}
