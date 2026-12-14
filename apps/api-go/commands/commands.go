package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&Claim{},
	&AutomationWorker{},
	&PruneAlertNotifications{},
	&ReleaseOverrides{},
	&WebhookWorker{},
	&PruneLedgers{},
	&RecoverAssistant{},
	&PruneAgents{},
	&PruneAdapterRecords{},
	&PruneStreamSessions{},
	&PruneKeptSignIns{},
	&PruneSignUps{},
	&PurgePassport{},
	&CheckPortalAddresses{},
	&PruneBrandAssets{},
	&ServingName{},
	PruneBilling(),
	EndTrials(),
	RecordDevicePeaks(),
	RetentionWarnings(),
	DraftInvoices(),
	PaymentReminders(),
	CheckCertificates(),
	&ResetTwoStep{},
	ReprovisionBroker{},
	BackfillNotifications{},
	&RecoverWorkflowCheckpoint{},
	&ExportGateway{},
	TimestampAudit{},

	// Deployment and fixture commands (the branding session).
}
