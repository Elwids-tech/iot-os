package smtp

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"go.laravel.com/mail"
)

// server is a one-conversation SMTP server that records what it was told.
type server struct {
	listener net.Listener
	said     chan []string
	// after is what it says to a whole message, and then it hangs up; empty for one that goes on.
	after *string
}

func listen(t *testing.T) *server {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{listener: listener, said: make(chan []string, 1)}
	go s.serve()
	t.Cleanup(func() { listener.Close() })

	return s
}

func (s *server) serve() {
	conn, err := s.listener.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	reply := func(line string) { conn.Write([]byte(line + "\r\n")) }
	var lines []string
	reply("220 test ESMTP")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			s.said <- lines
			return
		}
		line = strings.TrimRight(line, "\r\n")
		lines = append(lines, line)
		switch command := strings.ToUpper(strings.SplitN(line, " ", 2)[0]); command {
		case "EHLO":
			reply("250-test")
			reply("250 AUTH PLAIN")
		case "AUTH":
			reply("235 welcome")
		case "MAIL", "RCPT":
			reply("250 ok")
		case "DATA":
			reply("354 go on")
			for {
				data, err := reader.ReadString('\n')
				if err != nil {
					s.said <- lines
					return
				}
				data = strings.TrimRight(data, "\r\n")
				if data == "." {
					break
				}
				lines = append(lines, "| "+data)
			}
			if s.after != nil {
				if *s.after != "" {
					reply(*s.after)
				}

				return
			}
			reply("250 queued")
		case "QUIT":
			reply("221 bye")
			s.said <- lines
			return
		default:
			reply("502 not here")
		}
	}
}

func TestAnEmailGoesToEveryRecipientWithoutNamingBcc(t *testing.T) {
	s := listen(t)
	port := s.listener.Addr().(*net.TCPAddr).Port
	transport := &Transport{Settings: func() Settings {
		return Settings{Host: "127.0.0.1", Port: port, LocalDomain: "iot-os.test"}
	}}
	email := &mail.Email{
		ID:      "0190",
		From:    mail.Addr("no-reply@iot-os.test", "IoT OS"),
		To:      []mail.Address{mail.Addr("asha@example.test")},
		CC:      []mail.Address{mail.Addr("copy@example.test")},
		BCC:     []mail.Address{mail.Addr("hidden@example.test")},
		Subject: "Your sign-in security changed",
		Text:    "A recovery code was used.",
		HTML:    "<p>A recovery code was used.</p>",
	}
	if err := transport.Send(context.Background(), email); err != nil {
		t.Fatal(err)
	}
	said := strings.Join(<-s.said, "\n")
	for _, want := range []string{
		"EHLO iot-os.test",
		"MAIL FROM:<no-reply@iot-os.test>",
		"RCPT TO:<asha@example.test>",
		"RCPT TO:<copy@example.test>",
		"RCPT TO:<hidden@example.test>",
		"| Subject: Your sign-in security changed",
		"| A recovery code was used.",
		"QUIT",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("the server was not told %q:\n%s", want, said)
		}
	}
	if strings.Contains(said, "| Bcc:") || strings.Contains(said, "hidden@example.test>,") {
		t.Errorf("the message names its Bcc:\n%s", said)
	}
}

func TestOnlyAMessageWithoutAnAnswerMayHaveGoneOut(t *testing.T) {
	for _, one := range []struct {
		name, after     string
		sent, uncertain bool
	}{
		{"accepted, and the server hangs up before the goodbye", "250 queued", true, false},
		{"no answer to the whole message", "", false, true},
		{"refused after the whole message", "554 not wanted", false, false},
	} {
		s := &server{said: make(chan []string, 1), after: &one.after}
		var err error
		if s.listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		go s.serve()
		transport := &Transport{Settings: func() Settings {
			return Settings{Host: "127.0.0.1", Port: s.listener.Addr().(*net.TCPAddr).Port, LocalDomain: "iot-os.test"}
		}}
		err = transport.Send(context.Background(), &mail.Email{From: mail.Addr("no-reply@iot-os.test", ""), To: []mail.Address{mail.Addr("asha@example.test")}, Subject: "A report", Text: "It is ready."})
		if (err == nil) != one.sent || errors.Is(err, ErrUnconfirmed) != one.uncertain {
			t.Errorf("%s: %v", one.name, err)
		}
		s.listener.Close()
	}
	// Nothing listens there: nothing went out.
	transport := &Transport{Settings: func() Settings { return Settings{Host: "127.0.0.1", Port: 1, LocalDomain: "iot-os.test"} }}
	if err := transport.Send(context.Background(), &mail.Email{From: mail.Addr("no-reply@iot-os.test", ""), To: []mail.Address{mail.Addr("asha@example.test")}, Text: "It is ready."}); err == nil || errors.Is(err, ErrUnconfirmed) {
		t.Errorf("without a server: %v", err)
	}
}

func TestAUsernameSignsIn(t *testing.T) {
	s := listen(t)
	port := s.listener.Addr().(*net.TCPAddr).Port
	transport := &Transport{Settings: func() Settings {
		return Settings{Host: "127.0.0.1", Port: port, Username: "user", Password: "pass", LocalDomain: "iot-os.test"}
	}}
	email := &mail.Email{ID: "1", From: mail.Addr("no-reply@iot-os.test"), To: []mail.Address{mail.Addr("a@example.test")}, Text: "x"}
	if err := transport.Send(context.Background(), email); err != nil {
		t.Fatal(err)
	}
	// PLAIN carries "\x00user\x00pass".
	if said := strings.Join(<-s.said, "\n"); !strings.Contains(said, "AUTH PLAIN AHVzZXIAcGFzcw==") {
		t.Errorf("no sign-in:\n%s", said)
	}
}

func TestTheSettingsAreThePHPApplications(t *testing.T) {
	for _, name := range []string{"MAIL_HOST", "MAIL_PORT", "MAIL_USERNAME", "MAIL_PASSWORD", "MAIL_SCHEME", "MAIL_EHLO_DOMAIN"} {
		t.Setenv(name, "")
	}
	t.Setenv("APP_URL", "https://portal.example.test/x")
	got := FromEnvironment()
	if got.Host != "127.0.0.1" || got.Port != 2525 || got.LocalDomain != "portal.example.test" || got.Username != "" {
		t.Errorf("defaults: %+v", got)
	}
	t.Setenv("MAIL_HOST", "mailpit")
	t.Setenv("MAIL_PORT", "1025")
	t.Setenv("MAIL_EHLO_DOMAIN", "api.example.test")
	got = FromEnvironment()
	if got.Host != "mailpit" || got.Port != 1025 || got.LocalDomain != "api.example.test" {
		t.Errorf("set: %+v", got)
	}
}

// A mail named as a PHP mailable names it keeps that Message-ID and every other line.
func TestMessageIDReplacesTheFrameworksOwn(t *testing.T) {
	message := []byte("Message-ID: <0190aaaa-bbbb@example.com>\r\nDate: now\r\nSubject: hi\r\n\r\nMessage-ID: <body>\r\n")
	got := string(MessageID{ID: "delivery@alerts.iot-os.local"}.rewrite(message))
	want := "Message-ID: <delivery@alerts.iot-os.local>\r\nDate: now\r\nSubject: hi\r\n\r\nMessage-ID: <body>\r\n"
	if got != want {
		t.Errorf("rewritten as %q", got)
	}
	if same := string(MessageID{}.rewrite(message)); same != string(message) {
		t.Errorf("an empty name changed the message to %q", same)
	}
}
