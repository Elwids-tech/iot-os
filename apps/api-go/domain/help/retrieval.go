package help

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/support/php"
)

// ErrUnreadable is HelpRetrieval::page's refusal: the person may not read the
// overview of the page they asked from.
var ErrUnreadable = errors.New("Help for this section requires its viewing permission.")

// Excerpt is one section of a guide an answer of Ask Help is given (HelpRetrieval::retrieve).
type Excerpt struct {
	CitationID, Slug, Heading, ArticleTitle, Title, Text string
	Revision                                             php.Value
}

// Prompted is the excerpt as the model reads it (HelpAnswers::prepare): the chunk's
// title and text, then its guide's title and revision and its citation, in that order.
func (e Excerpt) Prompted() *php.Object {
	out := php.NewObject()
	out.Set("title", e.Title)
	out.Set("text", e.Text)
	out.Set("article_title", e.ArticleTitle)
	out.Set("revision", e.Revision)
	out.Set("citation_id", e.CitationID)

	return out
}

// Reference is the excerpt as a reply keeps it (HelpAnswers::reference).
func (e Excerpt) Reference() *php.Object {
	out := php.NewObject()
	out.Set("citation_id", e.CitationID)
	out.Set("slug", e.Slug)
	out.Set("heading", e.Heading)
	out.Set("title", e.ArticleTitle)
	out.Set("heading_title", e.Title)
	out.Set("revision", e.Revision)

	return out
}

// Retrieve is HelpRetrieval::retrieve: the purpose of the page's overview, then the
// best sections of it and of the three guides that match the question best, at most
// ten and 18,000 bytes in all. ErrUnreadable when the person may not read the page.
func Retrieve(ctx context.Context, question, context string) ([]Excerpt, error) {
	lib, err := catalog()
	if err != nil {
		return nil, err
	}
	known, has := lib.Contexts.Get(context)
	page, isArray := php.ObjectOf(known)
	if !has || !isArray {
		return nil, errors.New("unknown help context " + context)
	}
	overview, _ := page.Values["overview"].(string)
	articles := map[string]*article{}
	readable := permitted(ctx, lib)
	for _, a := range readable {
		articles[a.Slug] = a
	}
	if articles[overview] == nil {
		return nil, ErrUnreadable
	}

	// HelpRetrieval::search with the page: every readable guide the question matches,
	// the page's own guides first among equals.
	type ranked struct {
		article *article
		score   int
	}
	var results []ranked
	for _, a := range readable {
		score := scoreOf(a, question)
		if strings.TrimSpace(question) != "" && score == 0 {
			continue
		}
		if slices.Contains(a.Contexts, context) {
			score += 8
		}
		results = append(results, ranked{a, score})
	}
	slices.SortStableFunc(results, func(a, b ranked) int {
		if a.score != b.score {
			return b.score - a.score
		}

		return strings.Compare(a.article.Meta.Values["title"].(string), b.article.Meta.Values["title"].(string))
	})
	slugs := []string{overview}
	for _, result := range results {
		if !slices.Contains(slugs, result.article.Slug) {
			slugs = append(slugs, result.article.Slug)
		}
	}
	slugs = slugs[:min(4, len(slugs))]

	type scored struct {
		excerpt Excerpt
		score   int
	}
	var chunks []scored
	for _, slug := range slugs {
		a := articles[slug]
		title, _ := a.Meta.Values["title"].(string)
		for _, c := range a.Chunks {
			if c.ID == "related-guides" {
				continue
			}
			score := chunkScore(a, question, c)
			if slug == overview {
				score += 8
			}
			chunks = append(chunks, scored{Excerpt{CitationID: slug + "#" + c.ID, Slug: slug, Heading: c.ID, ArticleTitle: title,
				Title: c.Title, Text: c.Text, Revision: a.Meta.Values["revision"]}, score})
		}
	}
	slices.SortStableFunc(chunks, func(a, b scored) int {
		if a.score != b.score {
			return b.score - a.score
		}

		return strings.Compare(a.excerpt.CitationID, b.excerpt.CitationID)
	})
	// Always the page's purpose, then the best task-oriented excerpts.
	purpose := slices.IndexFunc(chunks, func(s scored) bool { return s.excerpt.Slug == overview && s.excerpt.Heading == "purpose" })
	if purpose < 0 {
		return nil, errors.New("help overview " + overview + " has no purpose")
	}
	chosen := []Excerpt{chunks[purpose].excerpt}
	size := len(chunks[purpose].excerpt.Text)
	for _, s := range chunks {
		if s.excerpt.CitationID == chosen[0].CitationID || len(chosen) >= 10 || size+len(s.excerpt.Text) > 18000 {
			continue
		}
		chosen = append(chosen, s.excerpt)
		size += len(s.excerpt.Text)
	}

	return chosen, nil
}

// Revisions is HelpRetrieval::articles as HelpAnswers::normalize reads it: the
// revision of every guide the person may read, by slug.
func Revisions(ctx context.Context) (map[string]php.Value, error) {
	lib, err := catalog()
	if err != nil {
		return nil, err
	}
	revisions := map[string]php.Value{}
	for _, a := range permitted(ctx, lib) {
		revisions[a.Slug] = a.Meta.Values["revision"]
	}

	return revisions, nil
}

// Identical is PHP's `===` between two revisions.
func Identical(a, b php.Value) bool { return identical(a, b) }

// terms are the question's words HelpRetrieval::score looks for: lower case, split on
// what is neither a letter nor a digit, stop words and repeats left out.
func terms(query string) []string {
	var found []string
	for _, term := range strings.FieldsFunc(strings.ToLower(query), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsNumber(c) }) {
		if !slices.Contains(stopWords, term) && !slices.Contains(found, term) {
			found = append(found, term)
		}
	}

	return found
}

// chunkScore is HelpRetrieval::score for one section: six for a term in its guide's
// title, five in the guide's keywords, three in the section's heading, one in its text.
func chunkScore(a *article, query string, c chunk) int {
	keywords, _ := strings_(a.Meta.Values["keywords"])
	title, _ := a.Meta.Values["title"].(string)

	return weigh(terms(query), []string{title, strings.Join(keywords, " "), c.Title, c.Text}, []int{6, 5, 3, 1})
}

// weigh adds each haystack's weight for every term of two or more characters it holds.
// The haystacks are a PHP array keyed by their text: the same text twice keeps its
// first place and the later weight.
func weigh(terms []string, texts []string, weightsOf []int) int {
	haystacks, weights := []string{}, map[string]int{}
	for i, text := range texts {
		if _, seen := weights[text]; !seen {
			haystacks = append(haystacks, text)
		}
		weights[text] = weightsOf[i]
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
