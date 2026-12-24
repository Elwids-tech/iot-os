package authentication

import (
	"context"
	"strconv"

	"go.laravel.com/date"
	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/domain/audit"
	"app/domain/branding"
	"app/support/mailmessage"
	"app/support/php"
	"app/support/settings"
)

// The changes to a person's sign-in security that are recorded and mailed to them
// (spec 034, FR-027, FR-028): the PHP application's SecurityChanged event codes.
const (
	TwoStepEnabled           = "person.two_step_enabled"
	TwoStepDisabled          = "person.two_step_disabled"
	RecoveryCodesRegenerated = "person.recovery_codes_regenerated"
	RecoveryCodeUsed         = "person.recovery_code_used"
	PasskeyAdded             = "person.passkey_added"
	PasskeyRemoved           = "person.passkey_removed"
	TwoStepReset             = "person.two_step_reset"
)

// SecurityDetails describe a change. Each is recorded only when set.
type SecurityDetails struct {
	// Remaining recovery codes, after one was used.
	Remaining *int
	// Name of the passkey added or removed.
	Name string
	// Source of a reset: "console" for the server operator.
	Source string
	// Reason and PasskeysRemoved are recorded, never mailed.
	Reason          string
	PasskeysRemoved *int
}

func (d SecurityDetails) recorded() map[string]any {
	details := map[string]any{}
	if d.Remaining != nil {
		details["remaining"] = *d.Remaining
	}
	if d.Name != "" {
		details["name"] = d.Name
	}
	if d.Reason != "" {
		details["reason"] = d.Reason
	}
	if d.Source != "" {
		details["source"] = d.Source
	}
	if d.PasskeysRemoved != nil {
		details["passkeys_removed"] = *d.PasskeysRemoved
	}

	return details
}

// RecordSecurityChange records a change to the person's sign-in security and mails
// them, as the PHP application's SecurityAudit does: an activity entry of no
// organization with the person as its subject, and the SecurityChanged mail on the
// `alerts` queue, sent once the change is committed. actor is the person themself, an
// administrator, or nil for the server.
func RecordSecurityChange(ctx context.Context, person *User, event string, actor *int64, details SecurityDetails) error {
	if err := audit.Record(ctx, audit.Entry{
		Action:  event,
		Actor:   actor,
		Subject: &audit.Subject{Type: php.User, ID: person.ID, Name: person.Name},
		Details: details.recorded(),
	}); err != nil {
		return err
	}

	// A change made at a portal address is told in its brand, with a link there (spec
	// 036, FR-029); one the server made has no address, and is the platform's.
	deployment := settings.From(ctx)
	brand, err := branding.MailBrandAt(ctx)
	if err != nil {
		return err
	}
	changed := SecurityChanged{
		Event:   event,
		Details: details,
		App:     mailmessage.App{Name: deployment.AppName, URL: deployment.AppURL, Year: date.Now(ctx).Year(), Brand: brand},
		Portal:  branding.PortalAt(ctx),
		From:    branding.MailSender(ctx, brand),
	}

	return notification.OnQueue("alerts").Queue(ctx, changed, person)
}

// SecurityChanged is the PHP application's mail of the same name, in the brand of the
// portal address the change was made at (App.Brand, and From for who it is from).
type SecurityChanged struct {
	Event   string
	Details SecurityDetails
	App     mailmessage.App
	// Portal is the portal the mail links to the security settings of: the address the
	// change was made at, else the platform's.
	Portal string
	From   mail.Address
}

// MailAddress is where a person's mail goes: their address alone, as the PHP
// application sends it.
func (u *User) MailAddress() mail.Address {
	return mail.Address{Email: u.Email}
}

// Messages renders the mail.
func (n SecurityChanged) Messages(_ context.Context, person *User) (notification.Messages, error) {
	subject, lines := n.words()
	message := mailmessage.Message{
		Subject:    subject,
		Greeting:   "Hello " + person.Name + ",",
		Intro:      lines,
		ActionText: "Review your security settings",
		ActionURL:  n.Portal + "/account/security",
		Outro:      []string{"If you did not make this change, reset your password now and contact your administrator."},
	}
	html, text, err := message.Render(n.App)
	if err != nil {
		return notification.Messages{}, err
	}

	return notification.Messages{Mail: mail.Message{From: n.From, Subject: subject, HTML: html, Text: text}}, nil
}

// words are the subject and the lines for the event, word for word the PHP
// application's.
func (n SecurityChanged) words() (string, []string) {
	name := "a passkey"
	if n.Details.Name != "" {
		name = `"` + n.Details.Name + `"`
	}
	remaining := 0
	if n.Details.Remaining != nil {
		remaining = *n.Details.Remaining
	}

	switch n.Event {
	case TwoStepEnabled:
		return "Two-step sign-in is on", []string{"Two-step sign-in was turned on for your account. Every sign-in now asks for a code from your authenticator app after your password."}
	case TwoStepDisabled:
		return "Two-step sign-in is off", []string{"Two-step sign-in was turned off for your account. Your password alone now signs you in."}
	case RecoveryCodesRegenerated:
		return "New recovery codes", []string{"New recovery codes were created for your account. Your earlier recovery codes no longer work."}
	case RecoveryCodeUsed:
		left := "You have no recovery codes left. Create new ones in your security settings."
		if remaining == 1 {
			left = "You have 1 recovery code left."
		} else if remaining != 0 {
			left = "You have " + strconv.Itoa(remaining) + " recovery codes left."
		}

		return "A recovery code was used", []string{"A recovery code was used to sign in to your account.", left}
	case PasskeyAdded:
		return "A passkey was added", []string{"The passkey " + name + " was added to your account. It can now sign you in."}
	case PasskeyRemoved:
		return "A passkey was removed", []string{"The passkey " + name + " was removed from your account. It no longer signs you in."}
	case TwoStepReset:
		by := "Your two-step sign-in was reset by an administrator."
		if n.Details.Source == "console" {
			by = "Your two-step sign-in was reset by the server operator."
		}

		return "Your two-step sign-in was reset", []string{by, "Your authenticator app, recovery codes and passkeys no longer work, and you were signed out everywhere. Sign in with your password and set up two-step sign-in again."}
	}

	return "Your sign-in security changed", []string{"A security setting on your account changed."}
}
