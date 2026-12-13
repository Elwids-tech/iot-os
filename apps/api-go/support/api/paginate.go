package api

import (
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// Paginated is a page of a list as a Laravel resource collection writes one that was
// paginated: the items, the links to the first, last, previous and next pages, and
// the paginator's own description of the page.
type Paginated[T any] struct {
	Data  []T            `json:"data"`
	Links PageLinks      `json:"links"`
	Meta  PaginationMeta `json:"meta"`
}

// PageLinks are the addresses of the pages around this one.
type PageLinks struct {
	First string  `json:"first"`
	Last  string  `json:"last"`
	Prev  *string `json:"prev"`
	Next  *string `json:"next"`
}

// PaginationMeta is LengthAwarePaginator::toArray without the items and the addresses
// already in the links.
type PaginationMeta struct {
	CurrentPage int        `json:"current_page"`
	From        *int       `json:"from"`
	LastPage    int        `json:"last_page"`
	Links       []PageLink `json:"links"`
	Path        string     `json:"path"`
	PerPage     int        `json:"per_page"`
	To          *int       `json:"to"`
	Total       int        `json:"total"`
}

// PageLink is one entry of the paginator's link list: the previous page, a page by
// number, a gap ("...") or the next page.
type PageLink struct {
	URL    *string `json:"url"`
	Label  string  `json:"label"`
	Page   *int    `json:"page,omitempty"`
	Active bool    `json:"active"`
	// gap is "...", which has no page at all, not even a null one.
	gap bool
}

// MarshalJSON writes a gap without its page, as Laravel does.
func (l PageLink) MarshalJSON() ([]byte, error) {
	if l.gap {
		return []byte(`{"url":null,"label":"...","active":false}`), nil
	}
	page := "null"
	if l.Page != nil {
		page = strconv.Itoa(*l.Page)
	}
	url := "null"
	if l.URL != nil {
		url = strconv.Quote(*l.URL)
	}

	return []byte(fmt.Sprintf(`{"url":%s,"label":%s,"page":%s,"active":%t}`, url, strconv.Quote(l.Label), page, l.Active)), nil
}

// PageNumber is the page a request asks for, as Laravel's paginator resolves it: a
// whole number of at least one, else the first page.
func PageNumber(r *web.Request) int {
	raw, ok := rawQuery(r)["page"]
	if !ok {
		return 1
	}
	text, isText := raw.(string)
	if !isText {
		return 1
	}
	text = strings.Trim(text, " \t\n\r\v")
	if !IsInteger(text) {
		return 1
	}
	page, err := strconv.Atoi(text)
	if err != nil || page < 1 {
		return 1
	}

	return page
}

// Paginate writes a page of items found among total, for the request's own address and
// query: every query value but the page carries over to the links.
func Paginate[T any](r *web.Request, items []T, total, page, perPage int) Paginated[T] {
	return paginate(r, items, total, page, perPage, carriedQuery(r, "page"))
}

// PaginateBare is Paginate for a paginator the PHP application did not give the
// request's query (no `withQueryString`): the links name the page alone.
func PaginateBare[T any](r *web.Request, items []T, total, page, perPage int) Paginated[T] {
	return paginate(r, items, total, page, perPage, "")
}

func paginate[T any](r *web.Request, items []T, total, page, perPage int, query string) Paginated[T] {
	if items == nil {
		items = []T{}
	}
	path := strings.TrimSuffix(r.Root()+r.URL.Path, "/")
	url := func(page int) string {
		if page <= 0 {
			page = 1
		}
		separator := "?"
		if strings.Contains(path, "?") {
			separator = "&"
		}

		return path + separator + query + "page=" + strconv.Itoa(page)
	}
	lastPage := max((total+perPage-1)/perPage, 1)

	result := Paginated[T]{Data: items}
	result.Links.First = url(1)
	result.Links.Last = url(lastPage)
	if page > 1 {
		prev := url(page - 1)
		result.Links.Prev = &prev
	}
	if page < lastPage {
		next := url(page + 1)
		result.Links.Next = &next
	}

	meta := &result.Meta
	meta.CurrentPage, meta.LastPage, meta.Path, meta.PerPage, meta.Total = page, lastPage, path, perPage, total
	if len(items) > 0 {
		from := (page-1)*perPage + 1
		to := from + len(items) - 1
		meta.From, meta.To = &from, &to
	}

	var prevPage, nextPage *int
	if page > 1 {
		before := page - 1
		prevPage = &before
	}
	if page < lastPage {
		after := page + 1
		nextPage = &after
	}
	meta.Links = append(meta.Links, PageLink{URL: result.Links.Prev, Label: "&laquo; Previous", Page: prevPage})
	for i, run := range window(page, lastPage) {
		if i > 0 {
			meta.Links = append(meta.Links, PageLink{Label: "...", gap: true})
		}
		for number := run[0]; number <= run[1]; number++ {
			address, n := url(number), number
			meta.Links = append(meta.Links, PageLink{URL: &address, Label: strconv.Itoa(number), Page: &n, Active: number == page})
		}
	}
	meta.Links = append(meta.Links, PageLink{URL: result.Links.Next, Label: "Next &raquo;", Page: nextPage})

	return result
}

// window is Laravel's UrlWindow with three pages on each side: the runs of page numbers
// the link list shows, a gap between each.
func window(current, last int) [][2]int {
	const side = 3
	if last < side*2+8 {
		return [][2]int{{1, last}}
	}
	size := side + 4
	switch {
	case current <= size:
		return [][2]int{{1, size + side}, {last - 1, last}}
	case current > last-size:
		return [][2]int{{1, 2}, {last - (size + (side - 1)), last}}
	default:
		return [][2]int{{1, 2}, {current - side, current + side}, {last - 1, last}}
	}
}

// carriedQuery is the request's query but the page's own parameter, as PHP's http_build_query writes it
// (RFC 3986), ending in "&" when there is any: names in the order they first came, the
// last value of each, lists numbered, and empty values left out (the PHP application
// turns them to null, which http_build_query skips).
func carriedQuery(r *web.Request, own string) string {
	var built strings.Builder
	for _, name := range rawNames(r) {
		if name == own {
			continue
		}
		switch value := rawQuery(r)[name].(type) {
		case string:
			if value = strings.TrimSpace(value); value != "" {
				built.WriteString(rawURLEncode(name) + "=" + rawURLEncode(value) + "&")
			}
		case []any:
			for i, item := range value {
				if text, _ := item.(string); strings.TrimSpace(text) != "" {
					built.WriteString(rawURLEncode(name+"["+strconv.Itoa(i)+"]") + "=" + rawURLEncode(strings.TrimSpace(text)) + "&")
				}
			}
		}
	}

	return built.String()
}

// rawNames lists the query's names in the order PHP keeps them: where each first came.
func rawNames(r *web.Request) []string {
	var names []string
	seen := map[string]bool{}
	for _, pair := range strings.Split(r.URL.RawQuery, "&") {
		if pair == "" {
			continue
		}
		name, _, _ := strings.Cut(pair, "=")
		name = unescape(name)
		if open := strings.IndexByte(name, '['); open > 0 && strings.HasSuffix(name, "]") {
			name = name[:open]
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}

	return names
}

// rawQuery is the query as PHP parses it, before the application trims anything: text,
// or a list of text for a name ending in "[]".
func rawQuery(r *web.Request) map[string]any {
	parsed := map[string]any{}
	for _, pair := range strings.Split(r.URL.RawQuery, "&") {
		if pair == "" {
			continue
		}
		name, raw, _ := strings.Cut(pair, "=")
		name, value := unescape(name), unescape(raw)
		if open := strings.IndexByte(name, '['); open > 0 && strings.HasSuffix(name, "]") {
			name = name[:open]
			listed, _ := parsed[name].([]any)
			parsed[name] = append(listed, value)

			continue
		}
		parsed[name] = value
	}

	return parsed
}

// rawURLEncode is PHP's rawurlencode.
func rawURLEncode(text string) string {
	var encoded strings.Builder
	for _, b := range []byte(text) {
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', b == '-', b == '_', b == '.', b == '~':
			encoded.WriteByte(b)
		default:
			fmt.Fprintf(&encoded, "%%%02X", b)
		}
	}

	return encoded.String()
}
