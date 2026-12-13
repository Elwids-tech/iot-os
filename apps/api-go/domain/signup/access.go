package signup

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/mailmessage"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// AccessRequestLimiter is the `access-request` limiter: five an hour from one address.
var AccessRequestLimiter = api.Throttle{
	Name:    "access-request",
	Rules:   []api.Rule{{Max: 5, Every: time.Hour, By: "ip", Key: ipKey("access-request-ip:")}},
	TooMany: tooMany("Too many requests. Try again in %d seconds."),
}

// StoreAccessRequest answers `POST /site/access-requests` (`api.site.access-requests.store`):
// the public site's form asking for access, mailed to the platform's people. A form a
// bot filled (the hidden `website` field) is answered as sent and mailed to nobody. A
// browser posting the form goes back to the site, with `?sent=1` or `?error=1`.
func StoreAccessRequest(r *web.Request) *web.Response {
	deployment := settings.From(r)
	to := deployment.AccessRequestTo
	browser := !expectsJSON(r) && deployment.AccessRequestReturn != ""
	fields := input.Form(r)
	if invalid := checkAccessRequest(fields); invalid.Any() {
		if browser {
			return backToSite(deployment.AccessRequestReturn, "error=1")
		}

		return invalid.Response()
	}
	if to == "" {
		return api.Message(http.StatusNotFound, "")
	}
	if text(fields, "website") == "" {
		details := accessDetails{Name: text(fields, "name"), Email: text(fields, "email"), Company: text(fields, "company"),
			Phone: text(fields, "phone"), Message: text(fields, "message")}
		if err := notification.OnQueue("alerts").Queue(r, accessRequestedMail(appOf(r), details), notification.Routes{"mail": mail.Address{Email: to}}); err != nil {
			return web.Fail(err)
		}
	}
	if browser {
		return backToSite(deployment.AccessRequestReturn, "sent=1")
	}

	return web.JSON(map[string]string{"status": "sent"}).WithStatus(http.StatusAccepted)
}

// expectsJSON is Laravel's `$request->expectsJson()`, which reads the request alone:
// JSON first in its Accept header, or an AJAX request (not PJAX) that accepts anything.
// The framework's ExpectsJSON is also true on every route that answers in JSON.
func expectsJSON(r *web.Request) bool {
	if r.WantsJSON() {
		return true
	}
	if !r.IsAJAX() || r.Header.Get("X-PJAX") != "" {
		return false
	}
	first, _, _ := strings.Cut(r.Header.Get("Accept"), ",")
	first, _, _ = strings.Cut(first, ";")

	first = strings.TrimSpace(first)

	return first == "" || first == "*/*" || first == "*"
}

// backToSite is `redirect()->away()` with a 303: the site's page, told how it went.
func backToSite(page, outcome string) *web.Response {
	separator := "?"
	if strings.Contains(page, "?") {
		separator = "&"
	}

	return redirectPage(page + separator + outcome)
}

func text(fields *php.Object, name string) string {
	value, _ := fields.Get(name)
	written, _ := value.(string)

	return written
}

// checkAccessRequest is StoreAccessRequestRequest's rules, with Laravel's messages.
func checkAccessRequest(fields *php.Object) *api.Invalid {
	invalid := &api.Invalid{}
	one := func(name, written string) {
		for _, message := range rules.Validate(fields, [][2]string{{name, written}}).Messages(name) {
			invalid.Add(name, message)
		}
	}
	one("name", "required|string|max:120")
	one("email", "required|string")
	if value, present := fields.Get("email"); present && value != nil && value != "" {
		if address, isText := value.(string); !isText || !authentication.ValidEmail(address) {
			invalid.Add("email", "The email field must be a valid email address.")
		}
	}
	one("email", "max:190")
	one("company", "nullable|string|max:160")
	one("phone", "nullable|string|max:40")
	one("message", "nullable|string|max:2000")
	one("website", "nullable|string|max:500")

	return invalid
}

type accessDetails struct {
	Name, Email, Company, Phone, Message string
}

// accessRequested is AccessRequested: one message, answered by replying to it.
type accessRequested struct {
	mailed
	ReplyTo mail.Address
}

// Messages renders the mail, its Reply-To the person who asked.
func (n accessRequested) Messages(routes notification.Routes) (notification.Messages, error) {
	messages, err := n.mailed.Messages(routes)
	if err != nil {
		return messages, err
	}
	message := messages.Mail.(mail.Message)
	message.ReplyTo = []mail.Address{n.ReplyTo}
	messages.Mail = message

	return messages, nil
}

var lineBreaks = regexp.MustCompile(`\r\n|\r|\n`)

// line is MailMessage's formatLine: a line's own lines joined by spaces, each trimmed.
func line(written string) string {
	parts := lineBreaks.Split(written, -1)
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
	}

	return strings.TrimSpace(strings.Join(parts, " "))
}

// AccessRequestedMail is the mail an access request sends the platform's people.
func AccessRequestedMail(app mailmessage.App, name, email, company, phone, message string) accessRequested {
	return accessRequestedMail(app, accessDetails{name, email, company, phone, message})
}

func accessRequestedMail(app mailmessage.App, details accessDetails) accessRequested {
	subject := "Access request: " + details.Name
	if details.Company != "" {
		subject += " (" + details.Company + ")"
	}
	lines := []string{"Someone asked for access on the public site. Reply to this email to answer them.",
		line("Name: " + details.Name), line("Email: " + details.Email)}
	if details.Company != "" {
		lines = append(lines, line("Company: "+details.Company))
	}
	if details.Phone != "" {
		lines = append(lines, line("Phone: "+details.Phone))
	}
	if details.Message != "" {
		lines = append(lines, "Message:", line(details.Message))
	}

	return accessRequested{
		mailed:  mailed{App: app, Message: mailmessage.Message{Subject: subject, Intro: lines}},
		ReplyTo: mail.Address{Email: details.Email, Name: details.Name},
	}
}

// redirectPage is Symfony's RedirectResponse with a 303: the page it carries besides
// the Location header.
func redirectPage(location string) *web.Response {
	// htmlspecialchars with ENT_QUOTES.
	escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace(location)

	return web.Text(`<!DOCTYPE html>
<html>
    <head>
        <meta charset="UTF-8" />
        <meta http-equiv="refresh" content="0;url='`+escaped+`'" />

        <title>Redirecting to `+escaped+`</title>
    </head>
    <body>
        Redirecting to <a href="`+escaped+`">`+escaped+`</a>.
    </body>
</html>`).WithStatus(http.StatusSeeOther).WithHeader("Location", location).WithHeader("Content-Type", "text/html; charset=utf-8")
}
