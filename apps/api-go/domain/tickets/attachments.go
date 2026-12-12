package tickets

import (
	"bytes"
	"context"
	"strconv"
	"strings"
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
	attachmentName = "attachment"
)

// extensions are the accepted content types, each with the extension it is stored under.
var extensions = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "application/pdf": "pdf"}

// fileRules are TicketAttachments::rules().
var fileRules = [][2]string{
	{"files", "sometimes|array|max:" + strconv.Itoa(perMessage)},
	{"files.*", "file|max:" + strconv.Itoa(maxKilobytes)},
}

// fieldsOf are a request's fields as the PHP controller validates them, and the files
// under `files` (`$request->file('files', [])`).
func fieldsOf(r *web.Request) (*php.Object, []*rules.Upload) {
	fields := input.Form(r)
	var uploads []*rules.Upload
	if listed, isArray := php.ObjectOf(fields.Values["files"]); isArray {
		for _, key := range listed.Keys {
			if upload, isFile := listed.Values[key].(*rules.Upload); isFile {
				uploads = append(uploads, upload)
			}
		}
	}

	return fields, uploads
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
	name := strings.Trim(php.Basename(strings.ReplaceAll(file.Name, `\`, "/")), " \t\n\r\x00\x0B")
	if name == "" {
		name = attachmentName
	}
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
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
		WithHeader("Content-Disposition", api.Disposition(disposition, name)).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Cache-Control", "max-age=300, private").
		WithHeader("Content-Security-Policy", "default-src 'none'; sandbox"), nil
}
