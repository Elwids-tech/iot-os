package help

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// capabilities is HelpAccess::capabilities: what the person may do in the organization,
// in the terms articles require. The Organization middleware has let in only members
// and super administrators.
func capabilities(r *web.Request) map[string]bool {
	in := access.In(r.Context())

	return map[string]bool{
		"devices.view":    in.Can("Device.view"),
		"devices.manage":  in.Can("Device.manage"),
		"profiles.view":   in.Can("DeviceProfile.view"),
		"workflows.view":  in.Can("Workflow.view"),
		"adapters.manage": settings.From(r.Context()).Adapters && in.Can("Device.manage"),
	}
}

// permitted is HelpRetrieval::articles: the articles whose every required capability
// the person holds, in the library's order.
func permitted(r *web.Request, lib *library) []*article {
	held := capabilities(r)
	var found []*article
	for _, a := range lib.Articles {
		if !slices.ContainsFunc(a.Required, func(capability string) bool { return !held[capability] }) {
			found = append(found, a)
		}
	}

	return found
}

// summary is HelpCatalog::summary: the article's public fields in the order its file
// writes them.
func summary(a *article) *php.Object {
	out := php.NewObject()
	for _, key := range a.Meta.Keys {
		switch key {
		case "slug", "title", "summary", "section", "contexts", "revision", "questions":
			out.Set(key, a.Meta.Values[key])
		}
	}

	return out
}

func summaries(articles []*article) php.List {
	list := php.List{}
	for _, a := range articles {
		list = append(list, summary(a))
	}

	return list
}

// data is `['data' => ...]` with PHP's arrays as they are.
func data(value php.Value) *web.Response {
	return web.JSON(map[string]json.RawMessage{"data": php.Encode(value)})
}

func failed(r *web.Request, err error) *web.Response {
	r.Report(err)

	return api.ServerError()
}

// page is HelpRetrieval::page: a context's page with the articles for it, or why not.
func page(r *web.Request, lib *library, context string) (*php.Object, *web.Response) {
	known, has := lib.Contexts.Get(context)
	page, isArray := php.ObjectOf(known)
	if !has || !isArray {
		return nil, api.Message(http.StatusUnprocessableEntity, "Unknown help page context.")
	}
	articles := permitted(r, lib)
	overview, _ := page.Values["overview"].(string)
	if !slices.ContainsFunc(articles, func(a *article) bool { return a.Slug == overview }) {
		return nil, api.Message(http.StatusForbidden, "Help for this section requires its viewing permission.")
	}
	page.Set("key", context)
	var listed []*article
	for _, a := range articles {
		if slices.Contains(a.Contexts, context) {
			listed = append(listed, a)
		}
	}
	page.Set("articles", summaries(listed))

	return page, nil
}

// queryFields are a query's values as the validator reads them.
func queryFields(r *web.Request, names ...string) *php.Object {
	query, fields := api.Query(r), php.NewObject()
	for _, name := range names {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}

	return fields
}

// PageTitle is HelpRetrieval::page for a question asked on a page: its title, or the
// refusal of a page that is unknown or whose overview the person may not read.
func PageTitle(r *web.Request, context string) (string, *web.Response, error) {
	lib, err := catalog()
	if err != nil {
		return "", nil, err
	}
	found, refused := page(r, lib, context)
	if refused != nil {
		return "", refused, nil
	}
	title, _ := found.Values["title"].(string)

	return title, nil, nil
}

// Page is the Help panel for one section of the app.
func Page(r *web.Request) *web.Response {
	fields := queryFields(r, "context")
	if invalid := rules.Validate(fields, [][2]string{{"context", "required|string|max:80"}}); invalid.Any() {
		return invalid.Response()
	}
	lib, err := catalog()
	if err != nil {
		return failed(r, err)
	}
	found, refused := page(r, lib, fields.Values["context"].(string))
	if refused != nil {
		return refused
	}

	return data(found)
}

// Index is the articles the person may read, best match first for a question.
func Index(r *web.Request) *web.Response {
	fields := queryFields(r, "query", "context")
	if invalid := rules.Validate(fields, [][2]string{{"query", "nullable|string|max:255"}, {"context", "nullable|string|max:80"}}); invalid.Any() {
		return invalid.Response()
	}
	lib, err := catalog()
	if err != nil {
		return failed(r, err)
	}
	query, _ := fields.Values["query"].(string)
	context, inContext := fields.Values["context"].(string)
	if inContext {
		if _, refused := page(r, lib, context); refused != nil {
			return refused
		}
	}
	type result struct {
		article *article
		score   int
	}
	var results []result
	for _, a := range permitted(r, lib) {
		score := scoreOf(a, query)
		if strings.Trim(query, " \t\n\r\x00\x0B") != "" && score == 0 {
			continue
		}
		if inContext && slices.Contains(a.Contexts, context) {
			score += 8
		}
		results = append(results, result{a, score})
	}
	slices.SortStableFunc(results, func(a, b result) int {
		if a.score != b.score {
			return b.score - a.score
		}

		return strings.Compare(a.article.Meta.Values["title"].(string), b.article.Meta.Values["title"].(string))
	})
	list := php.List{}
	for _, found := range results {
		list = append(list, summary(found.article))
	}

	return data(list)
}

// Show is one article with its sections as HTML.
func Show(r *web.Request) *web.Response {
	lib, err := catalog()
	if err != nil {
		return failed(r, err)
	}
	slug := r.PathValue("slug")
	index := slices.IndexFunc(permitted(r, lib), func(a *article) bool { return a.Slug == slug })
	if index < 0 {
		return api.Message(http.StatusNotFound, "")
	}
	a := lib.bySlug[slug]
	out := summary(a)
	chunks := php.List{}
	for _, c := range a.Chunks {
		item := php.NewObject()
		item.Set("id", c.ID)
		item.Set("title", c.Title)
		item.Set("html", c.HTML)
		chunks = append(chunks, item)
	}
	out.Set("chunks", chunks)

	return data(out)
}

// stopWords are left out of a question (HelpRetrieval::score).
var stopWords = []string{"how", "do", "does", "i", "a", "an", "the", "to", "is", "it", "my", "in", "of", "for", "and", "can", "what", "why", "with"}

// scoreOf is HelpRetrieval::score for a whole article: six for a term in its title, five
// in its keywords, three in a heading, one in its text.
func scoreOf(a *article, query string) int {
	var terms []string
	for _, term := range strings.FieldsFunc(strings.ToLower(query), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsNumber(c) }) {
		if !slices.Contains(stopWords, term) && !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	keywords, _ := strings_(a.Meta.Values["keywords"])
	headings := make([]string, len(a.Chunks))
	for i, c := range a.Chunks {
		headings[i] = c.Title
	}
	// A PHP array keyed by the text: the same text twice keeps its first place and the
	// later weight.
	haystacks, weights := []string{}, map[string]int{}
	for _, pair := range []struct {
		text   string
		weight int
	}{{a.Meta.Values["title"].(string), 6}, {strings.Join(keywords, " "), 5}, {strings.Join(headings, " "), 3}, {a.Markdown, 1}} {
		if _, seen := weights[pair.text]; !seen {
			haystacks = append(haystacks, pair.text)
		}
		weights[pair.text] = pair.weight
	}
	score := 0
	for _, term := range terms {
		if utf8.RuneCountInString(term) < 2 {
			continue
		}
		for _, haystack := range haystacks {
			if strings.Contains(strings.ToLower(haystack), term) {
				score += weights[haystack]
			}
		}
	}

	return score
}

// Citation is one guide an answer of Ask Help cites, at the revision it read.
type Citation struct {
	Slug     string
	Revision php.Value
}

// Readable is HelpAnswers::visible's check: whether the person may still read the
// overview of the answer's page and every guide it cites, at the revision it cited.
// The Organization middleware has let in only members and super administrators.
func Readable(r *web.Request, context string, citations []Citation) (bool, error) {
	lib, err := catalog()
	if err != nil {
		return false, err
	}
	known, has := lib.Contexts.Get(context)
	page, isArray := php.ObjectOf(known)
	if !has || !isArray {
		return false, nil
	}
	articles := map[string]*article{}
	for _, a := range permitted(r, lib) {
		articles[a.Slug] = a
	}
	overview, _ := page.Values["overview"].(string)
	if articles[overview] == nil {
		return false, nil
	}
	for _, citation := range citations {
		cited := articles[citation.Slug]
		if cited == nil || !identical(cited.Meta.Values["revision"], citation.Revision) {
			return false, nil
		}
	}

	return true, nil
}

// identical is PHP's `===` between two scalars: the same kind and the same value.
func identical(a, b php.Value) bool {
	switch a := a.(type) {
	case nil:
		return b == nil
	case bool, string, php.Int, php.Float:
		return a == b
	}

	return false
}
