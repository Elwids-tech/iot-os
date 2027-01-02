package help

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/php"
)

// Tours and news (specs/045-unified-assistant/contracts/guides.md): two optional keys of a
// guide's metadata. A tour marks one control after another and the person does each step;
// news says what is new on a page, once per person. The portal names its controls with
// `data-guide`, and its lint refuses a guide that names one no page has.

// maxTourSteps keeps a tour short enough to follow.
const maxTourSteps = 8

// Tour is a guide's steps on the pages themselves.
type Tour struct {
	ID    string
	Title string
	Steps []step
	guide *article
}

type step struct {
	Page     string
	Control  string
	Text     string
	Done     string
	Required []string
}

// news is something new on some pages, with the tour that shows it when it has one.
type news struct {
	ID       string
	Title    string
	Text     string
	Contexts []string
	Tour     string
	Until    time.Time
}

// allows are the capabilities in words, for who may not do a step: "You need permission to …".
var allows = map[string]string{
	"devices.view": "view devices", "devices.manage": "manage devices", "profiles.view": "view device profiles",
	"workflows.view": "view automations", "workflows.manage": "manage automations", "adapters.manage": "manage data sources", "dashboards.share": "create dashboards",
	"reports.view":   "see reports",
	"reports.create": "create reports",
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,79}$`)

// text is a value that must be text with something in it.
func text(object *php.Object, key string, most int) (string, bool) {
	value, _ := object.Values[key].(string)

	return value, strings.TrimSpace(value) != "" && len([]rune(value)) <= most
}

// objects is an optional list of objects, each with only the keys it may have.
func objects(meta *php.Object, field string, keys ...string) ([]*php.Object, bool) {
	value, has := meta.Get(field)
	if !has {
		return nil, true
	}
	list, isList := value.(php.List)
	found := make([]*php.Object, 0, len(list))
	for _, each := range list {
		one, isObject := each.(*php.Object)
		if !isObject || slices.ContainsFunc(one.Keys, func(key string) bool { return !slices.Contains(keys, key) }) {
			return nil, false
		}
		found = append(found, one)
	}

	return found, isList
}

// guidance reads and checks an article's tours and news.
func (lib *library) guidance(a *article) error {
	refuse := func(what string) error { return errors.New("Invalid help " + what + ": " + a.Slug) }
	tours, valid := objects(a.Meta, "tours", "id", "title", "steps")
	if !valid {
		return refuse("tours")
	}
	for _, given := range tours {
		id, named := text(given, "id", 80)
		title, titled := text(given, "title", 120)
		if !named || !titled || !namePattern.MatchString(id) {
			return refuse("tour")
		}
		if lib.tours[id] != nil {
			return errors.New("Duplicate help tour: " + id)
		}
		steps, valid := objects(given, "steps", "page", "control", "text", "done", "required_capabilities")
		if !valid || len(steps) == 0 || len(steps) > maxTourSteps {
			return errors.New("A help tour has 1 to 8 steps: " + id)
		}
		tour := &Tour{ID: id, Title: title, guide: a}
		for _, given := range steps {
			one, err := lib.step(id, given)
			if err != nil {
				return err
			}
			tour.Steps = append(tour.Steps, one)
		}
		for n, one := range tour.Steps {
			if one.Done == "visit" && (n+1 == len(tour.Steps) || tour.Steps[n+1].Page == one.Page) {
				return errors.New("A help step done by a visit needs a next step on another page: " + id)
			}
		}
		lib.tours[id] = tour
		a.Tours = append(a.Tours, tour)
	}

	items, valid := objects(a.Meta, "news", "id", "contexts", "title", "text", "tour", "until")
	if !valid {
		return refuse("news")
	}
	for _, given := range items {
		id, named := text(given, "id", 80)
		title, titled := text(given, "title", 120)
		body, told := text(given, "text", 300)
		if !named || !titled || !told || !namePattern.MatchString(id) {
			return refuse("news")
		}
		written, _ := given.Values["until"].(string)
		until, err := time.Parse(time.DateOnly, written)
		if err != nil {
			return errors.New("Help news needs the day it ends: " + id)
		}
		contexts, listed := strings_(given.Values["contexts"])
		if !listed || len(contexts) == 0 {
			return errors.New("Help news names no page: " + id)
		}
		for _, context := range contexts {
			if _, known := lib.Contexts.Get(context); !known {
				return errors.New("Unknown help page in news: " + context)
			}
		}
		one := news{ID: id, Title: title, Text: body, Contexts: contexts, Until: until}
		if _, has := given.Get("tour"); has {
			if one.Tour, named = text(given, "tour", 80); !named {
				return refuse("news")
			}
		}
		a.News = append(a.News, one)
	}

	return nil
}

// step reads one step of a tour.
func (lib *library) step(tour string, given *php.Object) (step, error) {
	one := step{}
	var valid [2]bool
	one.Text, valid[0] = text(given, "text", 200)
	one.Control, valid[1] = text(given, "control", 80)
	if !valid[0] || !valid[1] || !namePattern.MatchString(one.Control) {
		return one, errors.New("Invalid help step: " + tour)
	}
	one.Page, _ = given.Values["page"].(string)
	if _, known := lib.Contexts.Get(one.Page); !known {
		return one, errors.New("Unknown help page in a tour: " + one.Page)
	}
	if one.Done, _ = given.Values["done"].(string); !slices.Contains([]string{"click", "visit", "manual"}, one.Done) {
		return one, errors.New("A help step ends with click, visit or manual: " + tour)
	}
	if required, has := given.Get("required_capabilities"); has {
		list, isList := strings_(required)
		if !isList {
			return one, errors.New("Invalid help step: " + tour)
		}
		for _, capability := range list {
			if !slices.Contains(capabilityNames, capability) {
				return one, errors.New("Unknown help capability: " + capability)
			}
		}
		one.Required = list
	}

	return one, nil
}

// checkNews is what only the whole library can say: ids that are not repeated, and tours
// that are there.
func (lib *library) checkNews() error {
	seen := map[string]bool{}
	for _, a := range lib.Articles {
		for _, item := range a.News {
			if seen[item.ID] {
				return errors.New("Duplicate help news: " + item.ID)
			}
			seen[item.ID] = true
			if item.Tour != "" && lib.tours[item.Tour] == nil {
				return errors.New("Unknown help tour: " + item.Tour)
			}
		}
	}

	return nil
}

// shown is a tour as the portal runs it: a step the person may not do says what they need,
// and its control is not marked.
func (t *Tour) shown(held map[string]bool) *php.Object {
	steps := php.List{}
	for _, one := range t.Steps {
		var needs php.Value
		if missing := slices.IndexFunc(one.Required, func(capability string) bool { return !held[capability] }); missing >= 0 {
			needs = allows[one.Required[missing]]
		}
		item := php.NewObject()
		item.Set("page", one.Page)
		item.Set("control", one.Control)
		item.Set("text", one.Text)
		item.Set("done", one.Done)
		item.Set("needs", needs)
		steps = append(steps, item)
	}
	out := php.NewObject()
	out.Set("id", t.ID)
	out.Set("title", t.Title)
	out.Set("steps", steps)

	return out
}

// ReadableTour is a tour of a guide the person may read, or nil.
func ReadableTour(ctx context.Context, id string) (*php.Object, error) {
	lib, err := catalog()
	if err != nil {
		return nil, err
	}
	tour := lib.tours[id]
	if tour == nil || !slices.Contains(permitted(ctx, lib), tour.guide) {
		return nil, nil
	}

	return tour.shown(capabilities(ctx)), nil
}

// Tours are the tours of the guides these excerpts come from, by id and title, for the
// assistant to offer one.
func Tours(excerpts []Excerpt) (php.List, error) {
	lib, err := catalog()
	if err != nil {
		return nil, err
	}
	list := php.List{}
	var done []string
	for _, excerpt := range excerpts {
		if slices.Contains(done, excerpt.Slug) {
			continue
		}
		done = append(done, excerpt.Slug)
		for _, tour := range lib.bySlug[excerpt.Slug].Tours {
			item := php.NewObject()
			item.Set("tour_id", tour.ID)
			item.Set("title", tour.Title)
			list = append(list, item)
		}
	}

	return list, nil
}

// unseenNews is what is new on a page for the person: from guides they may read, until its
// last day, and not opened or dismissed yet.
func unseenNews(r *web.Request, lib *library, page string) (php.List, error) {
	today := date.Now(r).UTC().Format(time.DateOnly)
	list := php.List{}
	var seen []string
	asked := false
	for _, a := range permitted(r, lib) {
		for _, item := range a.News {
			if !slices.Contains(item.Contexts, page) || today > item.Until.Format(time.DateOnly) {
				continue
			}
			if !asked {
				var err error
				if seen, err = db.Select[string](r, `select news_id from public.help_news_seen where user_id = ?`, access.In(r).User.ID); err != nil {
					return nil, err
				}
				asked = true
			}
			if slices.Contains(seen, item.ID) {
				continue
			}
			var tour php.Value
			if item.Tour != "" && slices.Contains(permitted(r, lib), lib.tours[item.Tour].guide) {
				tour = lib.tours[item.Tour].shown(capabilities(r))
			}
			one := php.NewObject()
			one.Set("id", item.ID)
			one.Set("title", item.Title)
			one.Set("text", item.Text)
			one.Set("guide", a.Slug)
			one.Set("tour", tour)
			list = append(list, one)
		}
	}

	return list, nil
}

// Seen keeps that the person opened or dismissed something new.
func Seen(r *web.Request) *web.Response {
	lib, err := catalog()
	if err != nil {
		return failed(r, err)
	}
	id := r.PathValue("id")
	if !slices.ContainsFunc(permitted(r, lib), func(a *article) bool {
		return slices.ContainsFunc(a.News, func(item news) bool { return item.ID == id })
	}) {
		return api.Message(http.StatusNotFound, "")
	}
	if _, err := db.Exec(r, `insert into public.help_news_seen (user_id, news_id, seen_at) values (?, ?, ?) on conflict do nothing`,
		access.In(r).User.ID, id, date.Now(r).UTC().Truncate(time.Second)); err != nil {
		return failed(r, err)
	}

	return web.NoContent()
}
