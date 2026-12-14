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

	// The deployment and fixture commands the release tooling runs (T083).
	&Administrator{},
	&Staging{},
	&ActivateStaging{},
	&QuarantineRestore{},
	&PrepareSimulator{},
	NewPrepareWaterMeterProfile(),
	NewPrepareEnvironmentSensorProfile(),
}
