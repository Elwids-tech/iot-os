package signup

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/support/mailmessage"
	"app/support/settings"
)

// mailed is a notification of one mail message.
type mailed struct {
	Message mailmessage.Message
	App     mailmessage.App
}

// Messages renders the mail.
func (n mailed) Messages(_ context.Context, _ notification.Routes) (notification.Messages, error) {
	html, text, err := n.Message.Render(n.App)
	if err != nil {
		return notification.Messages{}, err
	}

	return notification.Messages{Mail: mail.Message{Subject: n.Message.Subject, HTML: html, Text: text}}, nil
}

func appOf(ctx context.Context) mailmessage.App {
	deployment := settings.From(ctx)

	return mailmessage.App{Name: deployment.AppName, URL: deployment.AppURL, Year: date.Now(ctx).Year()}
}

// platformLink is PortalLinks::platform: a page of the platform's own portal.
func platformLink(ctx context.Context, path string) string {
	base := strings.TrimRight(settings.From(ctx).Portal, "/")
	if path == "" {
		return base
	}

	return base + "/" + strings.TrimLeft(path, "/")
}

// ConfirmationMail is SignUpConfirmation: the single-use link that confirms a sign-up's
// email (FR-007), sent to an address before any account exists.
func ConfirmationMail(portal string, app mailmessage.App, name, token string) mailed {
	return mailed{App: app, Message: mailmessage.Message{
		Subject:    "Confirm your email to finish signing up",
		Greeting:   fmt.Sprintf("Hello %s,", name),
		Intro:      []string{"Confirm your email address to create your organization. Nothing is set up until you do."},
		ActionText: "Confirm my email",
		ActionURL:  portal + "/sign-up/confirm#token=" + url.QueryEscape(token),
		Outro: []string{fmt.Sprintf("The link works once and expires in %d hours. If you did not sign up, ignore this email and nothing will be created.",
			int(linkLifetime.Hours()))},
	}}
}

func confirmationMail(ctx context.Context, name, token string) mailed {
	return ConfirmationMail(platformLink(ctx, ""), appOf(ctx), name, token)
}

// AccountExistsMail is SignUpAccountExists: someone signed up with an address that has
// an account (FR-014). The page answered as for a new address; this tells its owner.
func AccountExistsMail(portal string, app mailmessage.App) mailed {
	return mailed{App: app, Message: mailmessage.Message{
		Subject:    "You already have an account",
		Intro:      []string{"Someone, probably you, tried to sign up with this email address. It already has an account, so nothing new was created."},
		ActionText: "Sign in",
		ActionURL:  portal + "/",
		Outro: []string{
			fmt.Sprintf("Forgot your password? Reset it at %s/forgot-password.", portal),
			"If this was not you, you can ignore this email. Your account has not changed.",
		},
	}}
}

func accountExistsMail(ctx context.Context) mailed {
	return AccountExistsMail(platformLink(ctx, ""), appOf(ctx))
}

// welcomeMail is SignUpWelcome, sent once a sign-up has created its organization
// (FR-019).
type welcomeMail = mailed

// WelcomeMail writes the welcome: where to start, and what the beta means while the
// deployment is marked as a free beta. portal is where the organization's links open.
func WelcomeMail(portal string, app mailmessage.App, person, organization, uuid string, freeBeta bool) mailed {
	intro := []string{
		fmt.Sprintf("Your organization %s is ready, and you are its administrator.", organization),
		"**Connect your first device.** Open **Devices → Add device** and follow the steps. Readings appear as soon as the device reports.",
		"**Invite your team.** Add colleagues and give them roles in **Settings → Members**.",
		"**Get help.** Every page has a step-by-step guide behind its **Help** button.",
	}
	if freeBeta {
		intro = append(intro, "**Free during the beta.** Nothing is charged and no card is needed. Plans will later set limits on devices, stored readings, history, alerts and SMS, and you will hear from us before anything is charged.")
	} else {
		intro = append(intro, "**Plans.** Your account starts without a plan. We will agree a plan with you before anything is charged.")
	}

	return mailed{App: app, Message: mailmessage.Message{
		Subject:    fmt.Sprintf("%s is ready", organization),
		Greeting:   fmt.Sprintf("Welcome, %s", person),
		Intro:      intro,
		ActionText: fmt.Sprintf("Open %s", organization),
		ActionURL:  portal + "/organizations/" + uuid + "/home",
		Outro:      []string{"You receive this because you signed up with this email address."},
	}}
}
