// Package mailmessage renders a notification mail as the PHP application's Laravel
// renders a `MailMessage` (spec 041, T047): a greeting, lines, an optional button,
// more lines and a salutation, in Laravel's default mail theme with its styles
// inlined. The HTML template is PHP's own rendering with the values taken out
// (tooling/api-go/render-mail.php renders it); the tests compare both forms with PHP's
// for each kind of message.
//
// A mail about an organization whose billing account has a brand in effect goes out in
// the brand's template (spec 036, research R11): the brand's name titles and signs it,
// its logo (or name) heads it and links to its portal, and its footer carries the
// brand's support link. Without a brand the mail is the platform's, as before.
//
// Lines are text with one piece of Markdown: `**strong**`, which the HTML writes as
// Laravel's theme does. Laravel reads the rest of Markdown too, so a line with other
// Markdown in it (a lone `*`, a `_`, a backtick, brackets) renders differently here;
// no line this build sends has any. Laravel also puts the button's text in the
// subcopy unescaped; it is escaped here.
package mailmessage

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"
	"text/template"
)

// Message is a notification mail's content.
type Message struct {
	Subject string
	// Greeting is the heading; empty is Laravel's "Hello!".
	Greeting string
	// Intro comes before the button, Outro after it.
	Intro, Outro []string
	// ActionText and ActionURL are the button; no text, no button.
	ActionText, ActionURL string
	// Salutation closes the mail; empty is "Regards," and the application's name.
	Salutation string
}

// App is what the theme shows of the application: APP_NAME and APP_URL, and the year
// in the footer. Brand, when set, takes their place.
type App struct {
	Name, URL string
	Year      int
	Brand     *Brand
}

// Brand is the PHP application's MailBrand while a brand is in effect: the name that
// titles and signs the mail, the portal its header links to, and the logo and support
// link when the brand has them.
type Brand struct {
	Name, Home       string
	Logo, SupportURL string
}

type data struct {
	Message
	App  App
	Year int
	// Signer names the mail in its title, header, salutation and footer; Home is where
	// its header links; Logo heads it when set; Support is the footer's link.
	Signer, Home, Logo, Support string
}

var (
	//go:embed notification.html.tmpl
	htmlSource string
	//go:embed notification.text.tmpl
	textSource string

	// The HTML is what PHP's DOM (libxml) writes back after inlining the styles: text
	// escapes `&`, `<` and `>`; a link's address has spaces and anything beyond ASCII
	// percent-encoded, and `&` and `"` escaped.
	htmlTemplate = template.Must(template.New("html").Funcs(template.FuncMap{
		"e": escape,
		"md": func(line string) string {
			return strong.ReplaceAllString(escape(line), `<strong style="`+strongStyle+`">$1</strong>`)
		},
		"href": func(url string) string {
			return attribute(encode(url, func(c byte) bool { return c > ' ' && c < 0x80 }))
		},
		"link": func(url string) string { return attribute(link(url)) },
		"alt":  textAttribute,
	}).Parse(htmlSource))
	// The text is Laravel's with tags taken out and entities decoded: as written.
	textTemplate = template.Must(template.New("text").Funcs(template.FuncMap{
		"e":  func(s string) string { return s },
		"md": func(s string) string { return s },
	}).Parse(textSource))
)

// Render returns the mail's HTML and text.
func (m Message) Render(app App) (html, text string, err error) {
	values := data{Message: m, App: app, Year: app.Year, Signer: app.Name, Home: app.URL}
	if brand := app.Brand; brand != nil {
		values.Signer, values.Home, values.Logo, values.Support = brand.Name, brand.Home, brand.Logo, brand.SupportURL
	}
	var out strings.Builder
	if err := htmlTemplate.Execute(&out, values); err != nil {
		return "", "", err
	}
	html = out.String()
	out.Reset()
	if err := textTemplate.Execute(&out, values); err != nil {
		return "", "", err
	}

	return html, out.String(), nil
}

var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

// strong is `**text**` in a line; strongStyle is what the theme inlines on it.
var strong = regexp.MustCompile(`\*\*([^*]+)\*\*`)

const strongStyle = "box-sizing: border-box; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif, 'Apple Color Emoji', 'Segoe UI Emoji', 'Segoe UI Symbol'; position: relative;"

var attribute = strings.NewReplacer("&", "&amp;", "\"", "&quot;").Replace

// textAttribute is text in an attribute, as Blade escapes it and libxml writes it back.
var textAttribute = strings.NewReplacer("&", "&amp;", "\"", "&quot;", "<", "&lt;", ">", "&gt;").Replace

// link is a Markdown link's destination as CommonMark writes it: every byte
// percent-encoded but letters, digits, the characters a URL may hold as they are and
// an escape already written (`%2F`).
func link(url string) string {
	const kept = ";/?:@&=+$,-_.!~*'()#"
	var out strings.Builder
	for i := 0; i < len(url); i++ {
		c := url[i]
		if c == '%' && i+2 < len(url) && isHex(url[i+1]) && isHex(url[i+2]) {
			out.WriteString(url[i : i+3])
			i += 2

			continue
		}
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte(kept, c) >= 0 {
			out.WriteByte(c)
		} else {
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}

	return out.String()
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// encode percent-encodes each byte not kept.
func encode(url string, kept func(byte) bool) string {
	var out strings.Builder
	for i := 0; i < len(url); i++ {
		if c := url[i]; kept(c) {
			out.WriteByte(c)
		} else {
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}

	return out.String()
}
