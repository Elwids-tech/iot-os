package assistant

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/finfo"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// A profile conversation's sources: files the person gives the assistant to read, kept
// on the private disk under `assistant/<conversation>/` (AssistantController::upload and
// ::source, spec 010).

// The limits of `config/assistant.php` a source is held to.
const (
	maxFileKilobytes = 10240
	maxPDFPages      = 100
	sourcesDisk      = "local"
	sourceClass      = `App\Domain\Assistant\Models\AssistantSource`
)

// sourceTypes are the types taken for each extension, as finfo names the content.
var sourceTypes = map[string][]string{
	"pdf": {"application/pdf"}, "png": {"image/png"}, "jpg": {"image/jpeg"}, "jpeg": {"image/jpeg"}, "webp": {"image/webp"},
	"txt": {"text/plain"}, "md": {"text/plain", "text/markdown"}, "json": {"text/plain", "application/json"},
	"csv": {"text/plain", "text/csv", "application/csv"},
}

var uploadRules = [][2]string{{"file", "required|file|max:" + strconv.Itoa(maxFileKilobytes)}}

// readsSources is the scope that takes sources.
func readsSources(c *conversation) bool {
	return c.Scope == "profile" || c.Scope == "onboarding"
}

// Upload keeps a file for a profile conversation. Its content must be the type its
// extension says, and a PDF must be one pdfinfo can read, of 100 pages at most.
func Upload(r *web.Request) *web.Response {
	_, c, refused := pathConversation(r)
	if refused != nil {
		return refused
	}
	if !readsSources(c) {
		return api.Message(http.StatusUnprocessableEntity, "")
	}
	fields := input.Form(r)
	if invalid := rules.Validate(fields, uploadRules); invalid.Any() {
		return invalid.Response()
	}
	file := fields.Values["file"].(*rules.Upload)
	name := clientName(file.Name)
	extension := strings.ToLower(extensionOf(name))
	mime, err := finfo.MimeType(r, file.Content)
	if err != nil {
		return failed(r, err)
	}
	accepted := false
	for _, kind := range sourceTypes[extension] {
		accepted = accepted || kind == mime
	}
	if !accepted {
		return refuseFile("Use a PDF, PNG, JPEG, WebP, text, Markdown, JSON, or CSV file with matching content.")
	}
	var pages *int64
	if extension == "pdf" {
		counted, readable, err := finfo.PDFPages(r, file.Content)
		if errors.Is(err, finfo.ErrNoPDFInfo) {
			r.Report(err)
		} else if err != nil {
			return failed(r, err)
		}
		if !readable {
			return refuseFile("This PDF cannot be read. Supply an unlocked PDF or images of the relevant pages.")
		}
		if counted > maxPDFPages {
			return refuseFile("Please provide the relevant pages in a PDF of 100 pages or fewer.")
		}
		kept := int64(counted)
		pages = &kept
	}
	stored := "assistant/" + c.ID + "/" + uuid.NewString() + "." + extension
	if err := storage.Use(sourcesDisk).Put(r, stored, file.Content); err != nil {
		return failed(r, err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return failed(r, err)
	}
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
	}
	sum := sha256.Sum256(file.Content)
	now := date.Now(r.Context()).UTC().Truncate(time.Second)
	if _, err := db.Exec(r, `insert into public.assistant_sources (id, conversation_id, name, mime, path, size, sha256, pages, created_at, updated_at)
		values (?::uuid, ?::uuid, ?, ?, ?, ?, ?, ?, ?, ?)`, id.String(), c.ID, name, mime, stored, file.Size(), hex.EncodeToString(sum[:]), pages, now, now); err != nil {
		_ = storage.Use(sourcesDisk).Delete(r, stored)

		return failed(r, err)
	}

	return respondData(object("id", id.String(), "name", name, "mime", mime, "size", file.Size(), "pages", pages), http.StatusCreated)
}

// refuseFile is a ValidationException on `file`.
func refuseFile(message string) *web.Response {
	return input.AnswerOf(input.Refuse(api.Refused("file", message)))
}

// clientName is UploadedFile::getClientOriginalName: the browser's name without its
// folders.
func clientName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if at := strings.LastIndex(name, "/"); at >= 0 {
		name = name[at+1:]
	}

	return php.Basename(name)
}

// extensionOf is pathinfo's PATHINFO_EXTENSION: what follows the last dot.
func extensionOf(name string) string {
	if at := strings.LastIndex(name, "."); at >= 0 {
		return name[at+1:]
	}

	return ""
}

// Source sends a profile conversation's source back as a download.
func Source(r *web.Request) *web.Response {
	in := access.In(r.Context())
	c, err := conversationByID(r, r.PathValue("conversation"))
	if err != nil {
		return failed(r, err)
	}
	if c == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+conversationClass+"] "+r.PathValue("conversation"))
	}
	found, err := db.Select[struct {
		ConversationID string
		Name           string
		Mime           string
		Path           string
	}](r, `select conversation_id::text as conversation_id, name, mime, path from public.assistant_sources where id = ?::uuid`, r.PathValue("source"))
	if err != nil {
		return failed(r, err)
	}
	if len(found) == 0 {
		// Route model binding refuses it before the no-store middleware.
		return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+sourceClass+"] "+r.PathValue("source")))
	}
	// A file is read by the subjects that take files, whatever was last worked on.
	views, err := throughEach(r, c.ID)
	if err != nil {
		return failed(r, err)
	}
	for i := range views {
		if readsSources(&views[i]) && !readsSources(c) {
			c = &views[i]
		}
	}
	refused, err := allowed(r, in, c)
	if err != nil {
		return failed(r, err)
	}
	if refused != nil {
		return refused
	}
	if !readsSources(c) {
		return api.Message(http.StatusUnprocessableEntity, "")
	}
	source := found[0]
	if source.ConversationID != c.ID {
		return api.Message(http.StatusNotFound, "")
	}
	content, err := storage.Use(sourcesDisk).Get(r, source.Path)
	if err != nil {
		return failed(r, err)
	}

	return web.Text(string(content)).
		WithHeader("Content-Type", contentType(downloadType(source.Mime, source.Path))).
		WithHeader("Content-Length", strconv.Itoa(len(content))).
		WithHeader("Content-Disposition", api.Disposition("attachment", source.Name)).
		WithHeader("X-Content-Type-Options", "nosniff")
}

// downloadType is the type the local disk gives a file (Flysystem's
// FallbackMimeTypeDetector): finfo's, which is the one read when it was kept, or for
// plain text the type of its extension.
func downloadType(mime, path string) string {
	if mime != "text/plain" {
		return mime
	}
	byExtension := map[string]string{"txt": "text/plain", "md": "text/markdown", "json": "application/json", "csv": "text/csv"}
	if kind, known := byExtension[extensionOf(path)]; known {
		return kind
	}

	return mime
}

// contentType is the type Symfony's Response::prepare sends: text with a character set.
func contentType(mime string) string {
	if strings.HasPrefix(mime, "text/") {
		return mime + "; charset=utf-8"
	}

	return mime
}
