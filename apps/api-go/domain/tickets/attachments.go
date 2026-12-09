package tickets

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Screenshots and PDFs on ticket messages (the PHP TicketAttachments, spec 015 FR-008).
// The type comes from the content, never the name or the browser, and files are only
// ever served through an authorized download.

const (
	disk           = "local"
	maxKilobytes   = 10240
	perMessage     = 5
	perTicket      = 50
	uploadsLimit   = 26 << 20 // the PHP image's post_max_size
	attachmentName = "attachment"
)

// extensions are the accepted content types, each with the extension it is stored under.
var extensions = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "application/pdf": "pdf"}

// fileRules are TicketAttachments::rules().
var fileRules = [][2]string{
	{"files", "sometimes|array|max:" + strconv.Itoa(perMessage)},
	{"files.*", "file|max:" + strconv.Itoa(maxKilobytes)},
}

// Uploads marks a route whose handler reads a form with files itself, as PHP does,
// field names with brackets included. UnreadUploads acts on the mark.
func Uploads(r *web.Request, next web.Next) *web.Response {
	return next(r)
}

// uploadsMark is the name Uploads goes by in a route's middleware.
var uploadsMark = (web.Stack{web.MiddlewareFunc(Uploads)}).Names()[0]

// UnreadUploads leaves the body of a route marked with Uploads unread, with room for
// its files. It comes first in the API stack: the session stack's CSRF check reads
// the body before a route's own middleware runs.
type UnreadUploads struct{}

// Handle leaves a marked route's body for its handler.
func (UnreadUploads) Handle(r *web.Request, next web.Next) *web.Response {
	route := r.Route()
	if !slices.Contains(route.Middleware, uploadsMark) {
		return next(r)
	}
	route.Standard = true
	r.SetRoute(route)
	limits := r.Limits()
	limits.Uploads = uploadsLimit
	r.SetLimits(limits)

	return next(r)
}

// fieldsOf are a request's fields as the PHP controller validates them: a form's text
// with its files beside it (`$request->all()`), or a JSON body; and the files under
// `files` (`$request->file('files', [])`).
func fieldsOf(r *web.Request) (*php.Object, []*rules.Upload) {
	kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		return input.JSON(r), nil
	}
	text, files := php.NewObject(), php.NewObject()
	reader := multipart.NewReader(r.Body, params["boundary"])
	for {
		part, err := reader.NextRawPart()
		if err != nil {
			break
		}
		_, disposition, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name := disposition["name"]
		content, err := io.ReadAll(part)
		if err != nil {
			break
		}
		if filename, isFile := disposition["filename"]; isFile {
			var value php.Value
			if filename != "" {
				value = &rules.Upload{Name: filename, Content: content}
			}
			place(files, name, value)

			continue
		}
		place(text, name, input.Trimmed(string(content)))
	}
	merge(text, files)
	var uploads []*rules.Upload
	if listed, isArray := php.ObjectOf(files.Values["files"]); isArray {
		for _, key := range listed.Keys {
			if upload, isFile := listed.Values[key].(*rules.Upload); isFile {
				uploads = append(uploads, upload)
			}
		}
	}

	return text, uploads
}

// place sets a form field by its PHP name: `a[b][]` is a's b, appended to.
func place(fields *php.Object, name string, value php.Value) {
	base, rest, nested := strings.Cut(name, "[")
	if !nested || base == "" {
		fields.Set(name, value)

		return
	}
	keys := []string{base}
	for rest != "" {
		key, after, closed := strings.Cut(rest, "]")
		if !closed {
			break
		}
		keys = append(keys, key)
		if !strings.HasPrefix(after, "[") {
			break
		}
		rest = after[1:]
	}
	at := fields
	for i, key := range keys {
		if key == "" {
			key = strconv.Itoa(nextIndex(at))
		}
		if i == len(keys)-1 {
			at.Set(key, value)

			return
		}
		inner, isArray := at.Values[key].(*php.Object)
		if !isArray {
			inner = php.NewObject()
			at.Set(key, inner)
		}
		at = inner
	}
}

func nextIndex(array *php.Object) int {
	next := 0
	for _, key := range array.Keys {
		if n, err := strconv.Atoi(key); err == nil && n >= next {
			next = n + 1
		}
	}

	return next
}

// merge is array_replace_recursive of the files over the text.
func merge(into, from *php.Object) {
	for _, key := range from.Keys {
		inner, isArray := from.Values[key].(*php.Object)
		existing, wasArray := into.Values[key].(*php.Object)
		if isArray && wasArray {
			merge(existing, inner)

			continue
		}
		into.Set(key, from.Values[key])
	}
}

// checked is a file whose content is an accepted type.
type checked struct {
	upload *rules.Upload
	mime   string
}

// contentType is what finfo calls the content, for the types accepted.
func contentType(content []byte) string {
	switch {
	case bytes.HasPrefix(content, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(content, []byte{0xff, 0xd8}):
		return "image/jpeg"
	case len(content) >= 12 && bytes.HasPrefix(content, []byte("RIFF")) && string(content[8:12]) == "WEBP":
		return "image/webp"
	case bytes.HasPrefix(content, []byte("%PDF-")):
		return "application/pdf"
	}

	return ""
}

// check is TicketAttachments::check: a file whose content is not an accepted type is
// refused by name.
func check(files []*rules.Upload) ([]checked, error) {
	var accepted []checked
	for i, file := range files {
		kind := contentType(file.Content)
		if _, known := extensions[kind]; !known {
			return nil, input.Refuse(api.Refused("files."+strconv.Itoa(i), nameOf(file)+" is not a PNG, JPEG, WebP or PDF file."))
		}
		accepted = append(accepted, checked{upload: file, mime: kind})
	}

	return accepted, nil
}

// nameOf is the name a file is kept under: the browser's, without folders, 255
// characters at most.
func nameOf(file *rules.Upload) string {
	name := strings.Trim(basename(strings.ReplaceAll(file.Name, `\`, "/")), " \t\n\r\x00\x0B")
	if name == "" {
		name = attachmentName
	}
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
	}

	return name
}

// basename is PHP's basename: the part after the last slash, trailing slashes ignored.
func basename(name string) string {
	name = strings.TrimRight(name, "/")
	if at := strings.LastIndex(name, "/"); at >= 0 {
		name = name[at+1:]
	}

	return name
}

// ensureRoom is TicketAttachments::ensureRoom: fifty a ticket.
func ensureRoom(ctx context.Context, t *ticket, adding int) error {
	if adding == 0 {
		return nil
	}
	held, err := db.Select[int](ctx, `select count(*) from public.support_ticket_attachments where ticket_id = ?`, t.ID)
	if err != nil {
		return err
	}
	if held[0]+adding > perTicket {
		return input.Refuse(api.Refused("files", "A ticket can hold "+strconv.Itoa(perTicket)+" attachments. Link to larger material instead."))
	}

	return nil
}

// storeAttachments writes a message's files to `support/<ticket>/<uuid>.<ext>` on the
// private disk. The paths written are added to written, so the caller removes them if
// its transaction fails.
func storeAttachments(ctx context.Context, t *ticket, m *message, files []checked, written *[]string) error {
	for _, file := range files {
		made, err := db.Select[string](ctx, `select gen_random_uuid()::text`)
		if err != nil {
			return err
		}
		uuid := made[0]
		stored := "support/" + t.UUID + "/" + uuid + "." + extensions[file.mime]
		if err := storage.Use(disk).Put(ctx, stored, file.upload.Content); err != nil {
			return err
		}
		*written = append(*written, stored)
		if _, err := db.Exec(ctx, `insert into public.support_ticket_attachments (uuid, ticket_id, message_id, name, mime, size, path, created_at)
			values (?::uuid, ?, ?, ?, ?, ?, ?, ?)`, uuid, t.ID, m.ID, nameOf(file.upload), file.mime, file.upload.Size(), stored, now(ctx)); err != nil {
			return err
		}
	}

	return nil
}

// discard removes files written for an action that did not happen.
func discard(ctx context.Context, written []string) {
	for _, stored := range written {
		_ = storage.Use(disk).Delete(ctx, stored)
	}
}

// deleteAll removes a ticket's folder of files.
func deleteAll(ctx context.Context, t *ticket) error {
	return storage.Use(disk).DeleteDirectory(ctx, "support/"+t.UUID)
}

// serve is TicketAttachments::response: images open in the browser, PDFs download,
// and neither may run anything.
func serve(ctx context.Context, stored, name, kind string) (*web.Response, error) {
	content, err := storage.Use(disk).Get(ctx, stored)
	if err != nil {
		return nil, err
	}
	disposition := "attachment"
	if strings.HasPrefix(kind, "image/") {
		disposition = "inline"
	}

	return web.Text(string(content)).
		WithHeader("Content-Type", kind).
		WithHeader("Content-Length", strconv.Itoa(len(content))).
		WithHeader("Content-Disposition", makeDisposition(disposition, name, fallbackName(name))).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Cache-Control", "max-age=300, private").
		WithHeader("Content-Security-Policy", "default-src 'none'; sandbox"), nil
}

// makeDisposition is Symfony's HeaderUtils::makeDisposition.
func makeDisposition(disposition, filename, fallback string) string {
	params := disposition + "; filename=" + quote(fallback)
	if filename != fallback {
		params += "; filename*=" + quote("utf-8''"+rawURLEncode(filename))
	}

	return params
}

// quote is HeaderUtils::quote: a token as it is, anything else in double quotes.
func quote(text string) string {
	token := text != ""
	for _, c := range text {
		if !(c < utf8.RuneSelf && (unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune("!#$%&'*.^_`|~-", c))) {
			token = false

			break
		}
	}
	if token {
		return text
	}

	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// rawURLEncode is PHP's rawurlencode.
func rawURLEncode(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0 {
			out.WriteByte(c)

			continue
		}
		out.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c)|0x100, 16)[1:]))
	}

	return out.String()
}

// fallbackName is the filesystem adapter's fallback: the name in ASCII (Str::ascii),
// without percent signs.
func fallbackName(name string) string {
	if fallback := strings.ReplaceAll(ascii(name), "%", ""); fallback != "" {
		return fallback
	}

	return strings.Repeat("_", utf8.RuneCountInString(name))
}

// transliterated are the characters Str::ascii writes in other letters, for the
// punctuation names commonly carry; a letter with a mark loses the mark.
var transliterated = map[rune]string{
	'–': "-", '—': "-", '‐': "-", '‑': "-", '‒': "-", '―': "-", '−': "-",
	'‘': "'", '’': "'", '‚': "'", '‛': "'", '“': `"`, '”': `"`, '„': `"`, '‟': `"`,
	'…': "...", ' ': " ", '«': "<<", '»': ">>", '×': "x", 'ß': "ss", 'æ': "ae", 'Æ': "AE", 'ø': "o", 'Ø': "O",
	'œ': "oe", 'Œ': "OE", 'đ': "d", 'Đ': "D", 'ł': "l", 'Ł': "L", 'þ': "th", 'Þ': "TH", 'ð': "d", 'Ð': "D",
}

// unmarked are Latin letters with a mark, by the letter without it.
var unmarked = map[string]string{
	"a": "àáâãäåāăą", "A": "ÀÁÂÃÄÅĀĂĄ", "c": "çćĉċč", "C": "ÇĆĈĊČ", "e": "èéêëēĕėęě", "E": "ÈÉÊËĒĔĖĘĚ",
	"i": "ìíîïĩīĭįı", "I": "ÌÍÎÏĨĪĬĮİ", "n": "ñńņňŉ", "N": "ÑŃŅŇ", "o": "òóôõöōŏő", "O": "ÒÓÔÕÖŌŎŐ",
	"u": "ùúûüũūŭůűų", "U": "ÙÚÛÜŨŪŬŮŰŲ", "y": "ýÿŷ", "Y": "ÝŸŶ", "s": "śŝşš", "S": "ŚŜŞŠ", "z": "źżž", "Z": "ŹŻŽ",
	"g": "ĝğġģ", "G": "ĜĞĠĢ", "r": "ŕŗř", "R": "ŔŖŘ", "t": "ţťŧ", "T": "ŢŤŦ", "l": "ĺļľŀ", "L": "ĹĻĽĿ", "d": "ď", "D": "Ď",
}

func ascii(text string) string {
	var out strings.Builder
	for _, c := range text {
		if c < utf8.RuneSelf {
			out.WriteRune(c)

			continue
		}
		if written, known := transliterated[c]; known {
			out.WriteString(written)

			continue
		}
		for letter, marked := range unmarked {
			if strings.ContainsRune(marked, c) {
				out.WriteString(letter)

				break
			}
		}
	}

	return out.String()
}
