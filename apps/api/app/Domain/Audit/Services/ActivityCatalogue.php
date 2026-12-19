<?php

declare(strict_types=1);

namespace App\Domain\Audit\Services;

use Illuminate\Support\Str;

/**
 * Words for action codes (spec 024): a sentence that reads after the actor's name and
 * before the subject's ("Ana Silva · updated device · Pump 3"), and the subject's kind.
 * Codes without an entry fall back to their prefix's kind and a readable form of the
 * code, so a new action shows up before it has words of its own.
 */
final class ActivityCatalogue
{
    /** @var array<string, array{0: string, 1: string|null}> */
    private const ACTIONS = [
        // Organizations and access
        'organization.created' => ['created organization', 'organization'],
        'organization.updated' => ['updated organization', 'organization'],
        // Self sign-up (spec 035)
        'sign_up.completed' => ['signed up and created', 'organization'],
        'sign_up_settings.updated' => ['changed the sign-up settings', null],
        'organization.deleted' => ['deleted organization', 'organization'],
        'organization.timezone.updated' => ['changed the time zone of', 'organization'],
        'organization.permissions_updated' => ['changed the permission ceiling of', 'organization'],
        'organization.billing_account_changed' => ['changed the billing account of', 'organization'],
        'organization.logo_changed' => ['changed the logo of', 'organization'],
        'organization.member.roles_changed' => ['changed the roles of', 'user'],
        'organization.member.removed' => ['removed member', 'user'],
        'organization.role.created' => ['created role', 'role'],
        'organization.role.updated' => ['updated role', 'role'],
        'organization.role.deleted' => ['deleted role', 'role'],
        'organization.invitation.sent' => ['invited', 'invitation'],
        'organization.invitation.resent' => ['resent the invitation to', 'invitation'],
        'organization.invitation.revoked' => ['revoked the invitation to', 'invitation'],
        'organization.invitation.accepted' => ['accepted the invitation for', 'invitation'],
        'super_administrator.invited' => ['invited as super administrator', 'invitation'],
        'user.super_admin_granted' => ['made super administrator', 'user'],
        'user.super_admin_revoked' => ['removed super administrator access from', 'user'],
        'user.platform_administrator_granted' => ['made platform administrator', 'user'],
        'user.platform_administrator_revoked' => ['removed platform administrator access from', 'user'],
        'user.impersonation_started' => ['started impersonating', 'user'],
        'user.impersonation_ended' => ['stopped impersonating', 'user'],
        // A person's own sign-in security (spec 034): no organization
        'person.two_step_enabled' => ['turned on two-step sign-in', null],
        'person.two_step_disabled' => ['turned off two-step sign-in', null],
        'person.recovery_codes_regenerated' => ['created new recovery codes', null],
        'person.recovery_code_used' => ['signed in with a recovery code', null],
        'person.passkey_added' => ['added a passkey', null],
        'person.passkey_removed' => ['removed a passkey', null],
        'person.two_step_reset' => ['reset the two-step sign-in of', 'user'],
        'organization.two_step_required_changed' => ['changed whether two-step sign-in is required in', 'organization'],
        'agents.access_enabled' => ['turned on AI agent access for', 'organization'],
        'agents.access_disabled' => ['turned off AI agent access for', 'organization'],
        'agents.connection_revoked' => ['disconnected an AI agent', null],
        // Billing
        'billing_account.created' => ['created billing account', 'billing_account'],
        'billing_account.updated' => ['updated billing account', 'billing_account'],
        'billing_account.deleted' => ['deleted billing account', 'billing_account'],
        'billing_account.owner_added' => ['added an owner to billing account', 'billing_account'],
        'billing_account.owner_removed' => ['removed an owner from billing account', 'billing_account'],
        'billing_account.plan_assigned' => ['changed the plan of billing account', 'billing_account'],
        'billing_account.plan_removed' => ['removed the plan of billing account', 'billing_account'],
        'billing_account.allowance_overridden' => ['overrode an allowance of billing account', 'billing_account'],
        'billing_account.allowance_override_removed' => ['removed an allowance override from billing account', 'billing_account'],
        'billing_account.price_overridden' => ['overrode a price of billing account', 'billing_account'],
        'billing_account.billing_details_updated' => ['updated the billing details of billing account', 'billing_account'],
        'brand.updated' => ['updated the brand of billing account', 'billing_account'],
        'brand.image_changed' => ['changed a brand image of billing account', 'billing_account'],
        'portal_address.claimed' => ['claimed a portal address for billing account', 'billing_account'],
        'portal_address.released' => ['released a portal address of billing account', 'billing_account'],
        'portal_address.suspended' => ['suspended a portal address of billing account', 'billing_account'],
        'portal_address.restored' => ['restored a portal address of billing account', 'billing_account'],
        'portal_address.activated' => ['found the DNS record of a custom domain of billing account', 'billing_account'],
        'portal_address.unreachable' => ['could not reach a custom domain of billing account', 'billing_account'],
        'portal_address.recovered' => ['reached a custom domain again for billing account', 'billing_account'],
        'portal_address.lapsed' => ['let a custom domain request lapse for billing account', 'billing_account'],
        'billing_plan.created' => ['created plan', 'billing_plan'],
        'billing_plan.updated' => ['updated plan', 'billing_plan'],
        'billing_plan.archived' => ['archived plan', 'billing_plan'],
        'billing_plan.restored' => ['restored plan', 'billing_plan'],
        'billing_plan.deleted' => ['deleted plan', 'billing_plan'],
        'billing_plan.prices_set' => ['set the prices of plan', 'billing_plan'],
        'billing_settings.updated' => ['changed the billing settings', null],
        'billing_tax_rate.created' => ['created tax rate', null],
        'billing_tax_rate.updated' => ['updated tax rate', null],
        'billing_tax_rate.archived' => ['archived tax rate', null],
        'billing_invoice.drafted' => ['drafted invoice', null],
        'billing_invoice.adjusted' => ['adjusted invoice', null],
        'billing_invoice.issued' => ['issued invoice', null],
        'billing_credit_note.issued' => ['issued credit note', null],
        'billing_account.payment_method_changed' => ['saved a card on billing account', 'billing_account'],
        'billing_account.payment_method_removed' => ['removed the card from billing account', 'billing_account'],
        'billing_account.trial_started' => ['started a trial on billing account', 'billing_account'],
        'billing_account.trial_changed' => ['changed the trial of billing account', 'billing_account'],
        'billing_account.trial_ended' => ['ended the trial of billing account', 'billing_account'],
        'billing_invoice.payment_recorded' => ['recorded a payment on invoice', null],
        'billing_invoice.payment_succeeded' => ['received a payment on invoice', null],
        'billing_invoice.payment_failed' => ['had a payment fail on invoice', null],
        'billing_invoice.payment_amount_mismatch' => ['received an unexpected amount on invoice', null],
        'billing_invoice.overpaid' => ['received more than was owed on invoice', null],
        // Devices and sites
        'device.registered' => ['registered device', 'device'],
        'device.updated' => ['updated device', 'device'],
        'device.archived' => ['archived device', 'device'],
        'device.configuration.saved' => ['saved the configuration of device', 'device'],
        'device.activation.requested' => ['activated device', 'device'],
        'device.rollback.requested' => ['rolled back device', 'device'],
        'device.deactivation.requested' => ['deactivated device', 'device'],
        'device.onboarding.started' => ['started onboarding device', 'device'],
        'device.onboarding.provisioned' => ['provisioned device', 'device'],
        'device.connection-kit.downloaded' => ['downloaded the connection kit for device', 'device'],
        'device.connection-settings.downloaded' => ['downloaded the connection settings for device', 'device'],
        'device.firmware-kit.downloaded' => ['downloaded the firmware kit for device', 'device'],
        'device.bulk_onboarding.started' => ['started onboarding sources in bulk on gateway', null],
        'device.bulk_onboarding.retried' => ['retried the failed sources of a bulk onboarding on gateway', null],
        'device.bulk_onboarding.finished' => ['finished onboarding sources in bulk on gateway', null],
        'device.moved_out' => ['moved out device', 'device'],
        'device.moved_in' => ['moved in device', 'device'],
        'device_move.started' => ['started moving devices', 'device_move'],
        'device_move.completed' => ['finished moving devices', 'device_move'],
        'device_move.failed' => ['could not move devices', 'device_move'],
        'device_link.history_stopped' => ['stopped sharing the readings from before the move of', 'device'],
        'command.prepared' => ['prepared a command', 'command'],
        'command.confirmed' => ['sent a command', 'command'],
        'command.cancelled' => ['cancelled a command', 'command'],
        'site.created' => ['created site', 'site'],
        'site.updated' => ['updated site', 'site'],
        'site.deleted' => ['deleted site', 'site'],
        // Entity hierarchy (spec 009)
        'entity.created' => ['created entity', 'entity'],
        'entity.updated' => ['updated entity', 'entity'],
        'entity.retyped' => ['changed the type of entity', 'entity'],
        'entity.moved' => ['moved entity', 'entity'],
        'entity.archived' => ['archived entity', 'entity'],
        'entity.restored' => ['restored entity', 'entity'],
        'entity.deleted' => ['deleted entity', 'entity'],
        'entity.membership_started' => ['grouped entity', 'entity'],
        'entity.membership_ended' => ['ended a grouping of entity', 'entity'],
        'entity_type.created' => ['created entity type', 'entity_type'],
        'entity_type.updated' => ['updated entity type', 'entity_type'],
        'entity_type.deleted' => ['deleted entity type', 'entity_type'],
        'entity_type.preset_applied' => ['applied an entity preset', null],
        'device.placed' => ['placed device', 'device'],
        'device.unplaced' => ['took out of the hierarchy device', 'device'],
        'parameter.placed' => ['placed a parameter of device', 'device'],
        'parameter.unplaced' => ['returned a parameter to device', 'device'],
        'location_binding.saved' => ['changed how a device is located', null],
        'geofence.saved_and_activated' => ['saved geofence', 'geofence'],
        'connection.provisioned' => ['provisioned a broker connection', null],
        'gateway.registered' => ['registered a gateway', null],
        'gateway.provisioned' => ['provisioned a gateway', null],
        'gateway.connection-settings.downloaded' => ['downloaded the connection settings for a gateway', null],
        'gateway.firmware-kit.downloaded' => ['downloaded the firmware kit for a gateway', null],
        'telemetry.retention.updated' => ['changed telemetry retention', 'organization'],
        'telemetry.capture.started' => ['started a telemetry capture', null],
        'telemetry.capture.diagnosed' => ['diagnosed a telemetry capture', null],
        // Device profiles
        'device_profile.created' => ['created device profile', 'device_profile'],
        'device_profile.updated' => ['updated device profile', 'device_profile'],
        'device_profile.draft_changed' => ['changed the draft of device profile', 'device_profile'],
        'device_profile.published' => ['published device profile', 'device_profile'],
        'device_profile.migration.started' => ['started moving devices to the latest version of device profile', 'device_profile'],
        'device_profile.migration.retried' => ['retried moving the failed devices of device profile', 'device_profile'],
        'device_profile.migration.finished' => ['finished moving devices to the latest version of device profile', 'device_profile'],
        'device_profile.deleted' => ['deleted device profile', 'device_profile'],
        'device_profile.archived' => ['archived device profile', 'device_profile'],
        'device_profile.restored' => ['restored device profile', 'device_profile'],
        'device_profile.gateway_health.created' => ['created the gateway health profile', 'device_profile'],
        // Adapters
        'device.adapter.draft.saved' => ['saved adapter', 'device_adapter'],
        'device.adapter.deploy.requested' => ['deployed adapter', 'device_adapter'],
        'device.adapter.deleted' => ['deleted adapter', 'device_adapter'],
        'device.adapter.credential.downloaded' => ['downloaded a credential of adapter', 'device_adapter'],
        'device.adapter.credential.revoked' => ['revoked a credential of adapter', 'device_adapter'],
        'device.adapter.webhook_secret.created' => ['created a webhook secret for adapter', 'device_adapter'],
        'device.adapter.webhook_secret.rotated' => ['rotated the webhook secret of adapter', 'device_adapter'],
        'device.adapter.webhook_secret.revoked' => ['revoked a webhook secret of adapter', 'device_adapter'],
        'device.adapter.cursor.reset' => ['reset the polling cursor of adapter', 'device_adapter'],
        'device.adapter.polling.resumed' => ['resumed polling for adapter', 'device_adapter'],
        // Dashboards
        'dashboard.created' => ['created dashboard', 'dashboard'],
        'dashboard.updated' => ['updated dashboard', 'dashboard'],
        'dashboard.duplicated' => ['duplicated a dashboard as', 'dashboard'],
        'dashboard.restored' => ['restored an earlier version of dashboard', 'dashboard'],
        'dashboard.access_changed' => ['changed who can open dashboard', 'dashboard'],
        'dashboard.deleted' => ['deleted dashboard', 'dashboard'],
        'dashboard.archived' => ['archived dashboard', 'dashboard'],
        'dashboard.moved_out' => ['moved out dashboard', 'dashboard'],
        'dashboard.moved_in' => ['moved in dashboard', 'dashboard'],
        // dashboard.restored names restoring an earlier version, so restoring from the archive has a code of its own.
        'dashboard.unarchived' => ['restored archived dashboard', 'dashboard'],
        // Automation and alerts
        'workflow.draft_saved' => ['saved automation', 'workflow'],
        'workflow.deployment_requested' => ['deployed automation', 'workflow'],
        'workflow.notifications_updated' => ['changed the notifications of automation', 'workflow'],
        'workflow.archived' => ['archived automation', 'workflow'],
        'workflow.moved_out' => ['moved out automation', 'workflow'],
        'workflow.moved_in' => ['moved in automation', 'workflow'],
        'workflow.unarchived' => ['restored archived automation', 'workflow'],
        'automation.settings_changed' => ['changed automation settings', null],
        'automation.command_requested' => ['requested an automation command', 'command'],
        'automation.command_reconciled' => ['reconciled an automation command', 'command'],
        'alert.acknowledged' => ['acknowledged an alert', 'alert'],
        'alert.assigned' => ['assigned an alert', 'alert'],
        'alert.commented' => ['commented on an alert', 'alert'],
        'alert.delivery_retried' => ['retried an alert notification', 'alert'],
        // Integrations, support, assistant
        'application.created' => ['created application', 'application'],
        'application.grants_updated' => ['changed the access of application', 'application'],
        'application.token_rotated' => ['rotated the token of application', 'application'],
        'application.revoked' => ['revoked application', 'application'],
        'webhook.configured' => ['configured a webhook', null],
        'webhook.disabled' => ['disabled a webhook', null],
        'webhook.delivery_retried' => ['retried a webhook delivery', null],
        'support.ticket_deleted' => ['deleted a support ticket', null],
        'assistant.settings.updated' => ['changed the AI assistant settings', null],
        'assistant.provider_key.removed' => ['removed an AI provider key', null],
    ];

    /** Kinds by code prefix, longest first, for codes without an entry. */
    private const PREFIXES = [
        'device.adapter.' => 'device_adapter',
        'device_profile.' => 'device_profile',
        'device_move.' => 'device_move',
        'entity_type.' => 'entity_type',
        'parameter.' => 'device',
        'entity.' => 'entity',
        'billing_account.' => 'billing_account',
        'billing_plan.' => 'billing_plan',
        'brand.' => 'billing_account',
        'portal_address.' => 'billing_account',
        'organization.' => 'organization',
        'telemetry.capture.' => null,
        'dashboard.' => 'dashboard',
        'workflow.' => 'workflow',
        'command.' => 'command',
        'device.' => 'device',
        'alert.' => 'alert',
        'site.' => 'site',
    ];

    /** What a device profile draft change did, by `change`. */
    private const DRAFT_CHANGES = [
        'parameter.created' => 'added parameter',
        'parameter.updated' => 'edited parameter',
        'parameter.deleted' => 'removed parameter',
        'parameters.reordered' => 'reordered the parameters',
        'parameter_group.created' => 'added group',
        'parameter_group.updated' => 'edited group',
        'parameter_group.deleted' => 'removed group',
        'parameter_groups.reordered' => 'reordered the groups',
        'calculation.created' => 'added a calculation for',
        'calculation.saved' => 'edited the calculation of',
        'calculation.deleted' => 'removed the calculation of',
        'alarm_template.created' => 'added alarm',
        'alarm_template.updated' => 'edited alarm',
        'alarm_template.deleted' => 'removed alarm',
        'transport_binding.created' => 'added binding',
        'transport_binding.mapping_saved' => 'mapped parameters of binding',
        'transport_binding.deleted' => 'removed binding',
    ];

    /**
     * @param  array<string, mixed>  $details
     */
    public static function summary(string $action, array $details = []): string
    {
        if ($action === 'device_profile.draft_changed' && isset(self::DRAFT_CHANGES[$details['change'] ?? ''])) {
            $item = is_string($details['item'] ?? null) ? ' “'.$details['item'].'”' : '';

            return self::DRAFT_CHANGES[$details['change']].$item.' in device profile';
        }

        if (isset(self::ACTIONS[$action])) {
            return self::ACTIONS[$action][0];
        }

        // device.adapter.cursor.reset → "device adapter cursor reset"
        return Str::of($action)->replace(['.', '_', '-'], ' ')->squish()->lower()->toString();
    }

    public static function kind(string $action): ?string
    {
        if (array_key_exists($action, self::ACTIONS)) {
            return self::ACTIONS[$action][1];
        }

        foreach (self::PREFIXES as $prefix => $kind) {
            if (str_starts_with($action, $prefix)) {
                return $kind;
            }
        }

        return null;
    }
}
