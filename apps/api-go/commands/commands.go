package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&Claim{},
	&AutomationWorker{},
	&PruneAlertNotifications{},
	&ReleaseOverrides{},
	&WebhookWorker{},
}
