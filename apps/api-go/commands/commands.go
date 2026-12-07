package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&Claim{},
	&AutomationWorker{},
	&PruneAlertNotifications{},
	&ReleaseOverrides{},
	&Idle{
		name:        "integrations:webhooks-work",
		description: "Deliver integration webhooks (not ported yet: holds the claim and does nothing)",
	},
}
