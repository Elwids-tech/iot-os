package assistant

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/devices"
	"app/support/php"
	"app/support/rules"
)

// What people ask of dashboards that no panel does yet (FR-034): how often a day, by
// category, and never by whom or in which words. The words are a feature request the
// person may send, kept with their reply for them to edit first.

const (
	unmetToolName = "record_unmet"
	unmetText     = "Note that the person asked for something dashboards or panels cannot do yet, once you have said so and offered the nearest thing they can. It is counted by category only. The person sees a feature request with your title and body below the answer, to edit and send or to leave. Not for what you may not do for them but they can do themselves, such as sharing, archiving or deleting a dashboard. Once per answer."
)

var unmetCategories = []string{"cross_device_total", "grouping", "ranking", "formula", "custom_visualization", "sharing_or_kiosk", "other"}

func unmetTool(a *workspaceReply) tool {
	categories := php.List{}
	for _, category := range unmetCategories {
		categories = append(categories, category)
	}

	return tool{Name: unmetToolName, Description: unmetText, Required: php.List{"category", "title", "body"},
		Properties: object(
			"category", object("description", "cross_device_total: one figure over several devices. grouping: by site, type or tag. ranking: the most or least of many. formula: a value calculated from readings, such as running time. custom_visualization: a kind of panel that does not exist. sharing_or_kiosk: a way of showing a dashboard to others that **Share** and kiosks do not have.", "enum", categories, "type", "string"),
			"title", object("description", "What is missing, in a few words of the person's language.", "type", "string"),
			"body", object("description", "What they want to see and what for, in one to three sentences as they would write it. No names of people, devices or places, and no figures.", "type", "string")),
		Handle: a.onDashboards(unmetToolName, a.recordUnmet)}
}

func (a *workspaceReply) recordUnmet(ctx context.Context, _ *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"category", "required|in:" + strings.Join(unmetCategories, ",")}, {"title", "required|string|max:120"},
		{"body", "required|string|max:2000"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	category := rules.String(arguments.Values["category"])
	request := object("category", category, "title", strings.TrimSpace(rules.String(arguments.Values["title"])), "body", strings.TrimSpace(rules.String(arguments.Values["body"])))
	err := db.Transaction(ctx, func(ctx context.Context) error {
		done, err := db.Exec(ctx, `update public.assistant_runs set feature_request = ?::jsonb where id = ?::uuid and feature_request is null`, php.EncodeStored(request, false), a.run.ID)
		if err != nil {
			return err
		}
		if rows, err := done.RowsAffected(); err != nil || rows == 0 {
			return err
		}
		_, err = db.Exec(ctx, `insert into public.assistant_unmet_requests as kept (day, category, count) values (?::date, ?, 1)
			on conflict (day, category) do update set count = kept.count + 1`, date.Now(ctx).UTC().Format(time.DateOnly), category)

		return err
	})
	if err != nil {
		return nil, nil, err
	}

	return &devices.AgentResult{Data: object("shown_below_your_answer", "A feature request the person can edit and send.", "write_next", wholeAnswer)}, nil, nil
}
