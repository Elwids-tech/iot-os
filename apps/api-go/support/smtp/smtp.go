// Package smtp is the mailer the PHP application calls `smtp` (spec 041, research R14):
// Laravel Go ships no SMTP mailer, and the development stack and the release send
// through one. It reads the PHP application's settings with its defaults, so the same
// environment sends mail the same way whichever build runs.
package smtp

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/mail"
)

// Settings are the PHP application's `mail.mailers.smtp`.
type Settings struct {
	// Host and Port: MAIL_HOST (127.0.0.1) and MAIL_PORT (2525).
	Host string
	Port int
	// Username and Password: MAIL_USERNAME and MAIL_PASSWORD. No username, no sign-in.
	Username, Password string
	// Scheme: MAIL_SCHEME, `smtps` for TLS from the start. Unset, port 465 starts in
	// TLS too, as Symfony's mailer does.
	Scheme string
	// LocalDomain is the name the client gives in EHLO: MAIL_EHLO_DOMAIN, else the
	// host of APP_URL.
	LocalDomain string
	// Timeout bounds the whole conversation. Zero means 30 seconds.
	Timeout time.Duration
}

// FromEnvironment reads the settings the PHP application reads.
func FromEnvironment() Settings {
	port, err := strconv.Atoi(cmp.Or(os.Getenv("MAIL_PORT"), "2525"))
	if err != nil {
		port = 2525
	}
	local := os.Getenv("MAIL_EHLO_DOMAIN")
	if local == "" {
		if parsed, err := url.Parse(cmp.Or(os.Getenv("APP_URL"), "http://localhost")); err == nil {
			local = parsed.Hostname()
		}
	}

	return Settings{
		Host:        cmp.Or(os.Getenv("MAIL_HOST"), "127.0.0.1"),
		Port:        port,
		Username:    os.Getenv("MAIL_USERNAME"),
		Password:    os.Getenv("MAIL_PASSWORD"),
		Scheme:      strings.ToLower(os.Getenv("MAIL_SCHEME")),
		LocalDomain: cmp.Or(local, "localhost"),
	}
}

// MessageID names an email as a PHP mailable names it with its own Message-ID
// (Mailable::headers): the framework derives the header from its id and the sender's
// domain, and a header of that name cannot be set otherwise.
type MessageID struct {
	ID string `json:"id"`
}

func (MessageID) TransportOption() string { return "smtp.message_id" }

func (m MessageID) rewrite(message []byte) []byte {
	const name = "Message-ID: "
	start := bytes.Index(message, []byte(name))
	if start < 0 || m.ID == "" {
		return message
	}
	end := bytes.Index(message[start:], []byte("\r\n"))
	if end < 0 {
		return message
	}

	return slices.Concat(message[:start+len(name)], []byte("<"+m.ID+">"), message[start+end:])
}

// ErrUnconfirmed is in the error of an email whose server got the whole message and did not say
// what became of it. It may have gone out. Every other error is of one that did not.
var ErrUnconfirmed = errors.New("the server did not confirm the message")

// Transport sends each email in one SMTP conversation. Settings is read for each
// email; nil reads the environment.
type Transport struct {
	Settings func() Settings
	// TLS is the client's TLS configuration; nil verifies the server's certificate for
	// Host.
	TLS *tls.Config
}

var _ mail.Transport = (*Transport)(nil)

// Send delivers the email to every recipient, Bcc included; the message itself names
// no Bcc.
func (t *Transport) Send(ctx context.Context, email *mail.Email) error {
	settings := FromEnvironment()
	if t.Settings != nil {
		settings = t.Settings()
	}
	message, err := email.MIME(ctx)
	if err != nil {
		return err
	}
	if named, has, err := email.Option[MessageID](); err != nil {
		return err
	} else if has {
		message = named.rewrite(message)
	}
	var recipients []string
	for _, list := range [][]mail.Address{email.To, email.CC, email.BCC} {
		for _, address := range list {
			recipients = append(recipients, address.Email)
		}
	}
	if len(recipients) == 0 {
		return errors.New("smtp: the email has no recipients")
	}

	ctx, cancel := context.WithTimeout(ctx, cmp.Or(settings.Timeout, 30*time.Second))
	defer cancel()
	address := net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port))
	tlsConfig := t.TLS
	if tlsConfig == nil {
		tlsConfig = &tls.Config{ServerName: settings.Host, MinVersion: tls.VersionTLS12}
	}

	var conn net.Conn
	implicit := settings.Scheme == "smtps" || (settings.Scheme == "" && settings.Port == 465)
	if implicit {
		conn, err = (&tls.Dialer{Config: tlsConfig}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	client, err := smtp.NewClient(conn, settings.Host)
	if err != nil {
		conn.Close()

		return fmt.Errorf("smtp: %w", err)
	}
	defer client.Close()

	if err := client.Hello(settings.LocalDomain); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	// Encrypt whenever the server offers it, as Symfony's mailer does.
	if !implicit {
		if offered, _ := client.Extension("STARTTLS"); offered {
			if err := client.StartTLS(tlsConfig); err != nil {
				return fmt.Errorf("smtp: %w", err)
			}
		}
	}
	if settings.Username != "" {
		// net/smtp refuses to send a password unencrypted except to localhost.
		if err := client.Auth(smtp.PlainAuth("", settings.Username, settings.Password, settings.Host)); err != nil {
			return fmt.Errorf("smtp: %w", err)
		}
	}
	if err := client.Mail(email.From.Email); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient); err != nil {
			return fmt.Errorf("smtp: %w", err)
		}
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if _, err := writer.Write(message); err != nil {
		writer.Close()

		return fmt.Errorf("smtp: %w", err)
	}
	if err := writer.Close(); err != nil {
		var refused *textproto.Error
		if !errors.As(err, &refused) {
			return fmt.Errorf("smtp: %w: %w", ErrUnconfirmed, err)
		}

		return fmt.Errorf("smtp: %w", err)
	}
	// The server has the message: how the conversation ends does not change that.
	_ = client.Quit()

	return nil
}
