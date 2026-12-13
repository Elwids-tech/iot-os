package api

import (
	"encoding/base64"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/support/php"
)

// Cursor is where a page of a cursor-paginated list starts, as Laravel's Cursor holds
// it for a list ordered by id: the id of the row it was taken from, and whether it
// points to the rows after that one (the next page) or before it (the previous page).
type Cursor struct {
	ID   int64
	Next bool
}

// Encode is Cursor::encode: base64 of its JSON, URL-safe and unpadded.
func (c Cursor) Encode() string {
	text := `{"id":` + strconv.FormatInt(c.ID, 10) + `,"_pointsToNextItems":` + strconv.FormatBool(c.Next) + `}`

	return strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(base64.StdEncoding.EncodeToString([]byte(text))), "=")
}

// CursorOf is CursorPaginator::resolveCurrentCursor for the `cursor` parameter: nil
// when it is missing or does not decode.
func CursorOf(r *web.Request) *Cursor {
	encoded, _ := Query(r)["cursor"].(string)
	if encoded == "" {
		return nil
	}
	// base64_decode without strict mode skips what is not in its alphabet.
	var kept strings.Builder
	for _, c := range strings.NewReplacer("-", "+", "_", "/").Replace(encoded) {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' {
			kept.WriteRune(c)
		}
	}
	decoded, err := base64.RawStdEncoding.DecodeString(kept.String())
	if err != nil {
		return nil
	}
	value, isJSON := php.Decode(decoded)
	if !isJSON {
		return nil
	}
	fields, isArray := php.ObjectOf(value)
	if !isArray {
		return nil
	}
	cursor := &Cursor{}
	switch id := fields.Values["id"].(type) {
	case php.Int:
		cursor.ID = int64(id)
	case string:
		number, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return nil
		}
		cursor.ID = number
	default:
		return nil
	}
	next, _ := fields.Values["_pointsToNextItems"].(bool)
	cursor.Next = next

	return cursor
}

// CursorPaginated is a page of a cursor-paginated list as a Laravel resource collection
// writes it.
type CursorPaginated[T any] struct {
	Data  []T         `json:"data"`
	Links CursorLinks `json:"links"`
	Meta  CursorMeta  `json:"meta"`
}

// CursorLinks are the addresses around a cursor page: never a first or last page.
type CursorLinks struct {
	First *string `json:"first"`
	Last  *string `json:"last"`
	Prev  *string `json:"prev"`
	Next  *string `json:"next"`
}

// CursorMeta is CursorPaginator::toArray without the items and the addresses.
type CursorMeta struct {
	Path       string  `json:"path"`
	PerPage    int     `json:"per_page"`
	NextCursor *string `json:"next_cursor"`
	PrevCursor *string `json:"prev_cursor"`
}

// CursorPage is how a list ordered by id descending is read for a cursor: the
// condition on id (empty for the first page), the order, and whether the rows read
// must be turned around after.
func CursorPage(cursor *Cursor) (condition string, args []any, order string, reverse bool) {
	switch {
	case cursor == nil:
		return "", nil, "desc", false
	case cursor.Next:
		return "id < ?", []any{cursor.ID}, "desc", false
	default:
		return "id > ?", []any{cursor.ID}, "asc", true
	}
}

// CursorPaginate is the page of up to perPage items out of read, which were read with
// CursorPage's condition and order and a limit of perPage + 1; ids are read's ids. Every
// query value but the cursor carries over to the links, as `withQueryString` does.
func CursorPaginate[T any](r *web.Request, read []T, ids []int64, perPage int, cursor *Cursor) CursorPaginated[T] {
	hasMore := len(read) > perPage
	if hasMore {
		read, ids = read[:perPage], ids[:perPage]
	}
	if cursor != nil && !cursor.Next {
		read, ids = reversed(read), reversed(ids)
	}
	if read == nil {
		read = []T{}
	}
	path := strings.TrimSuffix(r.Root()+r.URL.Path, "/")
	query := carriedQuery(r, "cursor")
	url := func(c Cursor) *string {
		separator := "?"
		if strings.Contains(path, "?") {
			separator = "&"
		}
		address := path + separator + query + "cursor=" + rawURLEncode(c.Encode())

		return &address
	}

	page := CursorPaginated[T]{Data: read, Meta: CursorMeta{Path: path, PerPage: perPage}}
	noNext := (cursor == nil && !hasMore) || (cursor != nil && cursor.Next && !hasMore)
	if !noNext && len(ids) > 0 {
		next := Cursor{ID: ids[len(ids)-1], Next: true}
		encoded := next.Encode()
		page.Meta.NextCursor, page.Links.Next = &encoded, url(next)
	}
	noPrev := cursor == nil || (!cursor.Next && !hasMore)
	if !noPrev && len(ids) > 0 {
		prev := Cursor{ID: ids[0], Next: false}
		encoded := prev.Encode()
		page.Meta.PrevCursor, page.Links.Prev = &encoded, url(prev)
	}

	return page
}

func reversed[T any](items []T) []T {
	turned := make([]T, len(items))
	for i, item := range items {
		turned[len(items)-1-i] = item
	}

	return turned
}
