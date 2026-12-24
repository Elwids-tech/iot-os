package assistant

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/devices"
	"app/domain/help"
	"app/support/php"
)

// Offering to show the person where something is done (FR-035, FR-036). The tour is one the
// guides hold, named by its id: the model writes no step of it, and the portal only opens
// pages and marks controls.

const (
	tourToolName = "offer_tour"
	tourToolText = "Offer to show the person how to do it on the pages themselves, with a tour search_guides named. Your answer gets a button; when they press it the portal opens the page and marks one control after another, and they do each step. Once per answer, and never in place of the written steps."
)

func tourTool(a *workspaceReply) tool {
	return tool{Name: tourToolName, Description: tourToolText, Required: php.List{"tour_id"},
		Properties: object("tour_id", object("description", "A tour_id from search_guides.", "type", "string")),
		Handle:     a.onDashboards(tourToolName, a.offerTour)}
}

func (a *workspaceReply) offerTour(ctx context.Context, _ *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	id, _ := arguments.Values["tour_id"].(string)
	tour, err := help.ReadableTour(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, nil, err
	}
	if tour == nil {
		return nil, &devices.AgentRefusal{Status: http.StatusNotFound, NotFound: true, Message: "No guide this person may read has that tour. Use a tour_id from search_guides."}, nil
	}
	if _, err := db.Exec(ctx, `update public.assistant_runs set tour = ? where id = ?::uuid`, tour.Values["id"], a.run.ID); err != nil {
		return nil, nil, err
	}
	missing := php.List{}
	for _, step := range values(tour.Values["steps"]) {
		if needs := lookup(step, "needs"); needs != nil {
			missing = append(missing, object("step", lookup(step, "text"), "needs_permission_to", needs))
		}
	}

	return &devices.AgentResult{Data: object("shown_below_your_answer", tour.Values["title"], "steps_this_person_may_not_do", missing, "write_next", wholeAnswer)}, nil, nil
}
