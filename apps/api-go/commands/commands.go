package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&Claim{},
	&Idle{
		name:        "automation:work",
		description: "Run automation executions (not ported yet: holds the claim and does nothing)",
	},
	&Idle{
		name:        "integrations:webhooks-work",
		description: "Deliver integration webhooks (not ported yet: holds the claim and does nothing)",
	},
}
