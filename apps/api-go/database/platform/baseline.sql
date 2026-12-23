-- The platform's schema (`public`) as the PHP application's 138 migrations made it, the
-- last of them 2026_12_21_000100_agent_connections_reach, with the rows they wrote. It
-- was taken with pg_dump on 2026-12-23, before that application was removed. An empty
-- database starts from it; every later change is a migration in platform.go. Never edit
-- it: databases that exist do not read it again.

CREATE TABLE public.activity_log (
    id bigint NOT NULL,
    log_name character varying(255),
    description text NOT NULL,
    subject_type character varying(255),
    subject_id bigint,
    subject_uuid uuid,
    subject_name character varying(255),
    event character varying(255),
    causer_type character varying(255),
    causer_id bigint,
    organization_id bigint,
    attribute_changes jsonb,
    properties jsonb,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.activity_log_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.activity_log_id_seq OWNED BY public.activity_log.id;

CREATE TABLE public.adapter_connections (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    protocol character varying(16) DEFAULT 'opcua'::character varying NOT NULL,
    name character varying(120) NOT NULL,
    endpoint_url character varying(512) NOT NULL,
    runs_at character varying(16) DEFAULT 'platform'::character varying NOT NULL,
    adapter_agent_id bigint,
    security_policy character varying(32) DEFAULT 'Basic256Sha256'::character varying NOT NULL,
    security_mode character varying(16) DEFAULT 'SignAndEncrypt'::character varying NOT NULL,
    unencrypted_confirmed_by bigint,
    identity character varying(16) DEFAULT 'anonymous'::character varying NOT NULL,
    secrets text NOT NULL,
    client_certificate text NOT NULL,
    client_certificate_expires_at timestamp(0) without time zone NOT NULL,
    server_certificate json,
    pending_server_certificate json,
    state character varying(16) DEFAULT 'draft'::character varying NOT NULL,
    status json,
    refused_points json,
    created_by bigint,
    updated_by bigint,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    certificate_notices json,
    write_enabled boolean DEFAULT false NOT NULL,
    write_identity character varying(16),
    write_secrets text
);

CREATE SEQUENCE public.adapter_connections_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.adapter_connections_id_seq OWNED BY public.adapter_connections.id;

CREATE TABLE public.agent_activity (
    id bigint NOT NULL,
    agent_connection_id bigint NOT NULL,
    organization_id bigint,
    user_id bigint NOT NULL,
    tool character varying(64) NOT NULL,
    targets jsonb DEFAULT '[]'::jsonb NOT NULL,
    outcome character varying(16) NOT NULL,
    reason character varying(64),
    duration_ms integer NOT NULL,
    created_at timestamp(0) without time zone NOT NULL,
    CONSTRAINT agent_activity_outcome CHECK (((outcome)::text = ANY ((ARRAY['answered'::character varying, 'refused'::character varying, 'failed'::character varying])::text[])))
);

CREATE SEQUENCE public.agent_activity_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.agent_activity_id_seq OWNED BY public.agent_activity.id;

CREATE TABLE public.agent_connection_stops (
    id bigint NOT NULL,
    agent_connection_id bigint NOT NULL,
    organization_id bigint NOT NULL,
    stopped_by_user_id bigint,
    created_at timestamp(0) without time zone NOT NULL
);

CREATE SEQUENCE public.agent_connection_stops_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.agent_connection_stops_id_seq OWNED BY public.agent_connection_stops.id;

CREATE TABLE public.agent_connections (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    user_id bigint NOT NULL,
    organization_id bigint,
    oauth_client_id uuid NOT NULL,
    access_level character varying(8) NOT NULL,
    last_used_at timestamp(0) without time zone,
    expires_at timestamp(0) without time zone NOT NULL,
    revoked_at timestamp(0) without time zone,
    revoked_by_user_id bigint,
    revoked_reason character varying(32),
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    integration_application_id bigint,
    reach character varying(12) DEFAULT 'organization'::character varying NOT NULL,
    CONSTRAINT agent_connections_access_level CHECK (((((access_level)::text = ANY ((ARRAY['read'::character varying, 'draft'::character varying])::text[])) AND (integration_application_id IS NULL)) OR (((access_level)::text = 'operate'::text) AND (integration_application_id IS NOT NULL) AND ((reach)::text = 'organization'::text)))),
    CONSTRAINT agent_connections_reach CHECK ((((reach)::text = ANY ((ARRAY['organization'::character varying, 'member'::character varying, 'platform'::character varying])::text[])) AND (((reach)::text = 'organization'::text) = (organization_id IS NOT NULL)))),
    CONSTRAINT agent_connections_revoked_reason CHECK (((revoked_reason IS NULL) OR ((revoked_reason)::text = ANY ((ARRAY['person'::character varying, 'administrator'::character varying, 'membership_removed'::character varying, 'password_reset'::character varying, 'refresh_reuse'::character varying, 'replaced'::character varying, 'application_changed'::character varying])::text[]))))
);

CREATE SEQUENCE public.agent_connections_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.agent_connections_id_seq OWNED BY public.agent_connections.id;

CREATE TABLE public.agent_conversation_messages (
    id character varying(36) NOT NULL,
    conversation_id character varying(36) NOT NULL,
    participant_type character varying(255),
    participant_id bigint,
    agent character varying(255) NOT NULL,
    role character varying(25) NOT NULL,
    content text NOT NULL,
    attachments text NOT NULL,
    usage text NOT NULL,
    meta text NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    steps text NOT NULL,
    status character varying(25) DEFAULT 'completed'::character varying NOT NULL
);

CREATE TABLE public.agent_conversations (
    id character varying(36) NOT NULL,
    participant_type character varying(255),
    participant_id bigint,
    title character varying(255) NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE TABLE public.agent_proposal_groups (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    agent_connection_id bigint,
    organization_id bigint NOT NULL,
    user_id bigint NOT NULL,
    title character varying(160) NOT NULL,
    status character varying(8) DEFAULT 'open'::character varying NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    CONSTRAINT agent_proposal_groups_status CHECK (((status)::text = ANY ((ARRAY['open'::character varying, 'done'::character varying])::text[])))
);

CREATE SEQUENCE public.agent_proposal_groups_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.agent_proposal_groups_id_seq OWNED BY public.agent_proposal_groups.id;

CREATE TABLE public.agent_proposals (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    agent_proposal_group_id bigint NOT NULL,
    kind character varying(32) NOT NULL,
    target_uuid uuid,
    base_revision integer,
    summary character varying(240) NOT NULL,
    payload jsonb NOT NULL,
    before jsonb,
    diagnostics jsonb DEFAULT '[]'::jsonb NOT NULL,
    depends_on jsonb,
    content_hash character(64) NOT NULL,
    status character varying(16) DEFAULT 'open'::character varying NOT NULL,
    applied_by_user_id bigint,
    applied_at timestamp(0) without time zone,
    result jsonb,
    expires_at timestamp(0) without time zone NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    CONSTRAINT agent_proposals_kind CHECK (((kind)::text = ANY ((ARRAY['profile_section'::character varying, 'decoder_revision'::character varying, 'device_registration'::character varying, 'dashboard'::character varying])::text[]))),
    CONSTRAINT agent_proposals_status CHECK (((status)::text = ANY ((ARRAY['open'::character varying, 'applied'::character varying, 'discarded'::character varying, 'expired'::character varying, 'superseded'::character varying])::text[])))
);

CREATE SEQUENCE public.agent_proposals_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.agent_proposals_id_seq OWNED BY public.agent_proposals.id;

CREATE TABLE public.api_build (
    id smallint NOT NULL,
    implementation character varying(16) NOT NULL,
    claimed_at timestamp(0) with time zone NOT NULL,
    claimed_by character varying(255),
    previous character varying(16),
    CONSTRAINT api_build_implementation CHECK (((implementation)::text = ANY ((ARRAY['php'::character varying, 'go'::character varying])::text[]))),
    CONSTRAINT api_build_one_row CHECK ((id = 1))
);

COMMENT ON COLUMN public.api_build.id IS 'Always 1: the table holds one row';

COMMENT ON COLUMN public.api_build.implementation IS 'php or go: the application that owns this database';

COMMENT ON COLUMN public.api_build.claimed_by IS 'Who or what ran api:claim';

COMMENT ON COLUMN public.api_build.previous IS 'The owner before this claim';

CREATE TABLE public.assistant_budgets (
    day date NOT NULL,
    spent_usd numeric(10,6) DEFAULT '0'::numeric NOT NULL,
    reserved_usd numeric(10,6) DEFAULT '0'::numeric NOT NULL
);

CREATE TABLE public.assistant_conversations (
    id uuid NOT NULL,
    organization_id bigint NOT NULL,
    user_id bigint NOT NULL,
    device_profile_id bigint,
    sdk_conversation_id uuid,
    sdk_pending_approvals json,
    title character varying(255) DEFAULT 'New profile conversation'::character varying NOT NULL,
    onboarding_state json,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    scope character varying(255) DEFAULT 'profile'::character varying NOT NULL,
    automation_workflow_id bigint,
    device_adapter_id bigint
);

CREATE TABLE public.assistant_events (
    id bigint NOT NULL,
    conversation_id uuid NOT NULL,
    run_id uuid,
    type character varying(255) NOT NULL,
    payload json NOT NULL,
    created_at timestamp(0) without time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);

CREATE SEQUENCE public.assistant_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.assistant_events_id_seq OWNED BY public.assistant_events.id;

CREATE TABLE public.assistant_profile_audits (
    id bigint NOT NULL,
    organization_id bigint NOT NULL,
    user_id bigint,
    device_profile_id bigint NOT NULL,
    proposal_id uuid NOT NULL,
    content_hash character varying(64) NOT NULL,
    draft_revision integer NOT NULL,
    changes json NOT NULL,
    created_at timestamp(0) without time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);

CREATE SEQUENCE public.assistant_profile_audits_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.assistant_profile_audits_id_seq OWNED BY public.assistant_profile_audits.id;

CREATE TABLE public.assistant_proposals (
    id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    run_id uuid,
    section character varying(255) NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    summary character varying(255) NOT NULL,
    draft_revision integer,
    content_hash character varying(64) NOT NULL,
    changes json NOT NULL,
    before json NOT NULL,
    evidence json,
    diagnostics json,
    approval_id character varying(255),
    result json,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE TABLE public.assistant_provider_keys (
    id bigint NOT NULL,
    provider character varying(255) NOT NULL,
    api_key text NOT NULL,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.assistant_provider_keys_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.assistant_provider_keys_id_seq OWNED BY public.assistant_provider_keys.id;

CREATE TABLE public.assistant_runs (
    id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    request_id uuid NOT NULL,
    status character varying(255) DEFAULT 'queued'::character varying NOT NULL,
    prompt text,
    source_ids json,
    decisions json,
    answer text,
    usage json,
    cost_usd numeric(10,6) DEFAULT '0'::numeric NOT NULL,
    reserved_usd numeric(10,6) DEFAULT '0'::numeric NOT NULL,
    error_code character varying(255),
    error_message text,
    started_at timestamp(0) without time zone,
    finished_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    execution_context json,
    help_context json,
    help_sources json,
    help_answer json
);

CREATE TABLE public.assistant_settings (
    id bigint NOT NULL,
    scope_key character varying(255) NOT NULL,
    provider character varying(255),
    model character varying(255),
    daily_budget_usd numeric(10,6),
    run_budget_usd numeric(10,6),
    revision integer DEFAULT 0 NOT NULL,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.assistant_settings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.assistant_settings_id_seq OWNED BY public.assistant_settings.id;

CREATE TABLE public.assistant_sources (
    id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    name character varying(255) NOT NULL,
    mime character varying(255) NOT NULL,
    path character varying(255) NOT NULL,
    size bigint NOT NULL,
    sha256 character varying(64) NOT NULL,
    pages integer,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE TABLE public.automation_actions (
    id character varying(64) NOT NULL,
    organization_id bigint NOT NULL,
    automation_deployment_id bigint NOT NULL,
    node_id character varying(64) NOT NULL,
    kind character varying(255) NOT NULL,
    status character varying(255) DEFAULT 'accepted'::character varying NOT NULL,
    intent json NOT NULL,
    command_uuid uuid,
    diagnostic text,
    expires_at timestamp(0) with time zone NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    dispatch_authorized_at timestamp(0) with time zone
);

CREATE TABLE public.automation_alert_comments (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    automation_alert_id bigint NOT NULL,
    created_by bigint NOT NULL,
    body text NOT NULL,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.automation_alert_comments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_alert_comments_id_seq OWNED BY public.automation_alert_comments.id;

CREATE TABLE public.automation_alert_deliveries (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    automation_alert_id bigint NOT NULL,
    recipient_id bigint NOT NULL,
    type character varying(255) NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    sent_at timestamp(0) with time zone,
    diagnostic character varying(255),
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    retry_generation integer DEFAULT 0 NOT NULL,
    cycle_attempts integer DEFAULT 0 NOT NULL,
    channel character varying(32) DEFAULT 'email'::character varying NOT NULL,
    devices_total smallint,
    devices_reached smallint,
    push_summary_id bigint
);

COMMENT ON COLUMN public.automation_alert_deliveries.devices_total IS 'Push only: devices tried in the latest attempt';

COMMENT ON COLUMN public.automation_alert_deliveries.devices_reached IS 'Push only: devices whose push service accepted it';

CREATE SEQUENCE public.automation_alert_deliveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_alert_deliveries_id_seq OWNED BY public.automation_alert_deliveries.id;

CREATE TABLE public.automation_alert_delivery_attempts (
    id bigint NOT NULL,
    automation_alert_delivery_id bigint NOT NULL,
    attempt integer NOT NULL,
    status character varying(255) NOT NULL,
    created_at timestamp(0) with time zone NOT NULL,
    device_label character varying(60),
    response_status smallint
);

COMMENT ON COLUMN public.automation_alert_delivery_attempts.device_label IS 'Push only: the device label when it was tried';

COMMENT ON COLUMN public.automation_alert_delivery_attempts.response_status IS 'Push only: the push service HTTP status';

CREATE SEQUENCE public.automation_alert_delivery_attempts_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_alert_delivery_attempts_id_seq OWNED BY public.automation_alert_delivery_attempts.id;

CREATE TABLE public.automation_alert_devices (
    automation_alert_id bigint NOT NULL,
    device_id bigint NOT NULL
);

CREATE TABLE public.automation_alerts (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    automation_workflow_id bigint,
    automation_deployment_id bigint,
    episode integer NOT NULL,
    activated_at timestamp(0) with time zone,
    cleared_at timestamp(0) with time zone,
    activation_transition_id character varying(64),
    clear_transition_id character varying(64),
    acknowledged_by bigint,
    acknowledged_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    assigned_to bigint,
    assigned_at timestamp(0) with time zone,
    kind character varying(32) DEFAULT 'workflow'::character varying NOT NULL,
    severity character varying(16) DEFAULT 'warning'::character varying NOT NULL,
    episode_key character varying(160),
    subject_device_id bigint,
    subject_gateway_id bigint,
    subject_adapter_id bigint,
    cause character varying(32),
    offline_since timestamp(0) with time zone,
    last_seen_at timestamp(0) with time zone,
    last_observed_at timestamp(0) with time zone,
    suppressed_at timestamp(0) with time zone,
    threshold_seconds integer,
    grace_seconds integer,
    reporting_interval_seconds integer,
    poll_interval_seconds integer,
    threshold_automatic boolean,
    stopped_reason character varying(64),
    held boolean DEFAULT false NOT NULL,
    held_count integer DEFAULT 0 NOT NULL,
    CONSTRAINT automation_alerts_kind_check CHECK (
CASE
    WHEN ((kind)::text = 'workflow'::text) THEN ((automation_workflow_id IS NOT NULL) AND (automation_deployment_id IS NOT NULL))
    ELSE ((automation_workflow_id IS NULL) AND (automation_deployment_id IS NULL))
END)
);

CREATE SEQUENCE public.automation_alerts_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_alerts_id_seq OWNED BY public.automation_alerts.id;

CREATE TABLE public.automation_command_reconciliations (
    command_uuid uuid NOT NULL,
    user_id bigint NOT NULL,
    note text NOT NULL,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE TABLE public.automation_command_targets (
    device_id bigint NOT NULL,
    parameter_uuid uuid NOT NULL,
    last_sent_at timestamp(0) with time zone,
    minute_start timestamp(0) with time zone,
    minute_count integer DEFAULT 0 NOT NULL,
    uncertain_command_uuid uuid
);

CREATE TABLE public.automation_deployments (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    automation_workflow_id bigint NOT NULL,
    generation integer NOT NULL,
    draft_revision integer NOT NULL,
    target character varying(255) NOT NULL,
    definition json,
    definition_hash character varying(64),
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    stopped_reason character varying(255),
    diagnostic text,
    created_by bigint,
    created_at timestamp(0) with time zone NOT NULL,
    completed_at timestamp(0) with time zone,
    command_grants json,
    commands_held json
);

CREATE SEQUENCE public.automation_deployments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_deployments_id_seq OWNED BY public.automation_deployments.id;

CREATE TABLE public.automation_scenario_runs (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    automation_scenario_id bigint NOT NULL,
    scenario_revision integer NOT NULL,
    draft_revision integer NOT NULL,
    definition_hash character varying(64) NOT NULL,
    scenario json NOT NULL,
    result json NOT NULL,
    created_by bigint,
    created_at timestamp(0) without time zone NOT NULL
);

CREATE SEQUENCE public.automation_scenario_runs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_scenario_runs_id_seq OWNED BY public.automation_scenario_runs.id;

CREATE TABLE public.automation_scenarios (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    automation_workflow_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    revision integer NOT NULL,
    draft_revision integer NOT NULL,
    definition json NOT NULL,
    updated_by bigint,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.automation_scenarios_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_scenarios_id_seq OWNED BY public.automation_scenarios.id;

CREATE TABLE public.automation_settings (
    organization_id bigint NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    stopped boolean DEFAULT false NOT NULL,
    revision integer DEFAULT 0 NOT NULL
);

CREATE TABLE public.automation_transitions (
    id character varying(64) NOT NULL,
    automation_deployment_id bigint NOT NULL,
    transition json NOT NULL,
    received_at timestamp(0) with time zone NOT NULL
);

CREATE TABLE public.automation_workflow_revisions (
    id bigint NOT NULL,
    automation_workflow_id bigint NOT NULL,
    revision integer NOT NULL,
    snapshot json NOT NULL,
    created_by bigint,
    created_at timestamp(0) without time zone NOT NULL
);

CREATE SEQUENCE public.automation_workflow_revisions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_workflow_revisions_id_seq OWNED BY public.automation_workflow_revisions.id;

CREATE TABLE public.automation_workflows (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    draft_revision integer DEFAULT 1 NOT NULL,
    workflow json NOT NULL,
    definition json NOT NULL,
    definition_hash character varying(64) NOT NULL,
    updated_by bigint,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    deployment_generation integer DEFAULT 0 NOT NULL,
    deployment_status character varying(255) DEFAULT 'inactive'::character varying NOT NULL,
    desired_deployment_uuid uuid,
    applied_deployment_uuid uuid,
    pending_operation_uuid uuid,
    notification_settings json,
    notification_revision integer DEFAULT 0 NOT NULL,
    layout json,
    layout_revision integer DEFAULT 0 NOT NULL,
    archived_at timestamp(0) with time zone,
    archived_by bigint,
    archived_by_move_id bigint
);

CREATE SEQUENCE public.automation_workflows_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.automation_workflows_id_seq OWNED BY public.automation_workflows.id;

CREATE TABLE public.billing_account_assignments (
    id bigint NOT NULL,
    billing_account_id bigint NOT NULL,
    organization_id bigint,
    organization_uuid uuid NOT NULL,
    organization_name character varying(255) NOT NULL,
    started_at timestamp(0) with time zone NOT NULL,
    ended_at timestamp(0) with time zone,
    assigned_by bigint,
    ended_by bigint
);

CREATE SEQUENCE public.billing_account_assignments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_account_assignments_id_seq OWNED BY public.billing_account_assignments.id;

CREATE TABLE public.billing_account_credits (
    id bigint NOT NULL,
    billing_account_id bigint NOT NULL,
    amount bigint NOT NULL,
    credit_note_id bigint,
    invoice_id bigint,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.billing_account_credits_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_account_credits_id_seq OWNED BY public.billing_account_credits.id;

CREATE TABLE public.billing_account_owners (
    billing_account_id bigint NOT NULL,
    user_id bigint NOT NULL,
    added_by bigint,
    created_at timestamp(0) with time zone
);

CREATE TABLE public.billing_accounts (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    name character varying(255) NOT NULL,
    contact_email character varying(255),
    notes text,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    deleted_at timestamp(0) with time zone,
    billing_address text,
    tax_number character varying(64),
    billing_tax_rate_id bigint,
    stripe_id character varying(255),
    pm_type character varying(255),
    pm_last_four character varying(4),
    pm_expires character varying(7),
    past_due_since timestamp(0) with time zone,
    pm_saved_at timestamp(0) with time zone
);

CREATE SEQUENCE public.billing_accounts_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_accounts_id_seq OWNED BY public.billing_accounts.id;

CREATE TABLE public.billing_allowance_overrides (
    billing_account_id bigint NOT NULL,
    kind character varying(32) NOT NULL,
    value bigint,
    note text NOT NULL,
    set_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE TABLE public.billing_credit_notes (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    invoice_id bigint NOT NULL,
    number character varying(32) NOT NULL,
    amount bigint NOT NULL,
    applied bigint NOT NULL,
    reason text NOT NULL,
    issued_by bigint,
    issued_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.billing_credit_notes_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_credit_notes_id_seq OWNED BY public.billing_credit_notes.id;

CREATE TABLE public.billing_data_point_buckets (
    organization_uuid uuid NOT NULL,
    hour timestamp(0) with time zone NOT NULL,
    count bigint DEFAULT '0'::bigint NOT NULL,
    billing_account_id bigint,
    updated_at timestamp(0) with time zone
);

CREATE TABLE public.billing_device_peaks (
    billing_account_id bigint NOT NULL,
    month date NOT NULL,
    peak bigint DEFAULT '0'::bigint NOT NULL
);

CREATE TABLE public.billing_invoice_lines (
    id bigint NOT NULL,
    invoice_id bigint NOT NULL,
    "position" integer NOT NULL,
    kind character varying(24) NOT NULL,
    description character varying(255) NOT NULL,
    quantity numeric(18,4) DEFAULT '1'::numeric NOT NULL,
    unit_price bigint,
    amount bigint NOT NULL,
    period_start date,
    period_end date,
    plan_assignment_id bigint,
    note text,
    created_by bigint
);

CREATE SEQUENCE public.billing_invoice_lines_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_invoice_lines_id_seq OWNED BY public.billing_invoice_lines.id;

CREATE TABLE public.billing_invoice_usage (
    invoice_id bigint NOT NULL,
    organization_uuid uuid NOT NULL,
    organization_name character varying(255) NOT NULL,
    kind character varying(32) NOT NULL,
    count bigint NOT NULL
);

CREATE TABLE public.billing_invoices (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    billing_account_id bigint NOT NULL,
    month date NOT NULL,
    status character varying(16) NOT NULL,
    number character varying(32),
    usage_incomplete boolean DEFAULT false NOT NULL,
    draft_note text,
    currency character(3) NOT NULL,
    operator_details json,
    account_details json,
    tax_rate_name character varying(255),
    tax_basis_points integer,
    subtotal bigint DEFAULT '0'::bigint NOT NULL,
    tax bigint DEFAULT '0'::bigint NOT NULL,
    total bigint DEFAULT '0'::bigint NOT NULL,
    credit_applied bigint DEFAULT '0'::bigint NOT NULL,
    amount_due bigint DEFAULT '0'::bigint NOT NULL,
    due_at timestamp(0) with time zone,
    payment_status character varying(24) DEFAULT 'pending'::character varying NOT NULL,
    drafted_by bigint,
    drafted_at timestamp(0) with time zone NOT NULL,
    issued_by bigint,
    issued_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.billing_invoices_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_invoices_id_seq OWNED BY public.billing_invoices.id;

CREATE TABLE public.billing_notices (
    id bigint NOT NULL,
    billing_account_id bigint NOT NULL,
    kind character varying(32) NOT NULL,
    key character varying(191) NOT NULL,
    sent_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.billing_notices_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_notices_id_seq OWNED BY public.billing_notices.id;

CREATE TABLE public.billing_number_sequences (
    name character varying(32) NOT NULL,
    next bigint NOT NULL
);

CREATE TABLE public.billing_overage (
    billing_account_id bigint NOT NULL,
    kind character varying(32) NOT NULL,
    month date NOT NULL,
    plan_assignment_id bigint,
    quantity bigint DEFAULT '0'::bigint NOT NULL
);

CREATE TABLE public.billing_payments (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    invoice_id bigint NOT NULL,
    amount bigint NOT NULL,
    method character varying(16) NOT NULL,
    provider_reference character varying(255),
    attempt smallint DEFAULT '0'::smallint NOT NULL,
    status character varying(16) NOT NULL,
    failure_reason text,
    note text,
    recorded_by bigint,
    status_at timestamp(0) with time zone NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.billing_payments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_payments_id_seq OWNED BY public.billing_payments.id;

CREATE TABLE public.billing_plan_allowances (
    billing_plan_id bigint NOT NULL,
    kind character varying(32) NOT NULL,
    value bigint
);

CREATE TABLE public.billing_plan_assignments (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    billing_account_id bigint NOT NULL,
    billing_plan_id bigint NOT NULL,
    kind character varying(16) NOT NULL,
    started_at timestamp(0) with time zone NOT NULL,
    ended_at timestamp(0) with time zone,
    trial_ends_at timestamp(0) with time zone,
    end_reason character varying(32),
    assigned_by bigint,
    ended_by bigint
);

CREATE SEQUENCE public.billing_plan_assignments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_plan_assignments_id_seq OWNED BY public.billing_plan_assignments.id;

CREATE TABLE public.billing_plan_prices (
    billing_plan_id bigint NOT NULL,
    effective_from date NOT NULL,
    base_price bigint DEFAULT '0'::bigint NOT NULL,
    alert_overage_price bigint DEFAULT '0'::bigint NOT NULL,
    data_point_overage_price bigint DEFAULT '0'::bigint NOT NULL,
    data_point_block_size integer DEFAULT 1000000 NOT NULL,
    set_by bigint,
    created_at timestamp(0) with time zone
);

CREATE TABLE public.billing_plans (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    name character varying(120) NOT NULL,
    description text,
    archived_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.billing_plans_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_plans_id_seq OWNED BY public.billing_plans.id;

CREATE TABLE public.billing_price_overrides (
    billing_account_id bigint NOT NULL,
    price character varying(32) NOT NULL,
    effective_from date NOT NULL,
    value bigint,
    note text,
    set_by bigint,
    created_at timestamp(0) with time zone
);

CREATE TABLE public.billing_provider_events (
    provider_event_id character varying(255) NOT NULL,
    type character varying(64) NOT NULL,
    received_at timestamp(0) with time zone NOT NULL
);

CREATE TABLE public.billing_settings (
    id bigint NOT NULL,
    legal_name character varying(255),
    address text,
    tax_registration_number character varying(64),
    invoice_footer text,
    invoice_prefix character varying(16) DEFAULT 'INV-'::character varying NOT NULL,
    credit_note_prefix character varying(16) DEFAULT 'CN-'::character varying NOT NULL,
    revision integer DEFAULT 0 NOT NULL,
    updated_by bigint,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.billing_settings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_settings_id_seq OWNED BY public.billing_settings.id;

CREATE TABLE public.billing_tax_rates (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    name character varying(255) NOT NULL,
    basis_points integer NOT NULL,
    archived_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.billing_tax_rates_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.billing_tax_rates_id_seq OWNED BY public.billing_tax_rates.id;

CREATE TABLE public.billing_usage (
    billing_account_id bigint NOT NULL,
    kind character varying(32) NOT NULL,
    month date NOT NULL,
    count bigint DEFAULT '0'::bigint NOT NULL,
    overage bigint DEFAULT '0'::bigint NOT NULL,
    updated_at timestamp(0) with time zone
);

CREATE TABLE public.billing_usage_shares (
    billing_account_id bigint NOT NULL,
    organization_uuid uuid NOT NULL,
    organization_id bigint,
    organization_name character varying(255) NOT NULL,
    kind character varying(32) NOT NULL,
    month date NOT NULL,
    count bigint DEFAULT '0'::bigint NOT NULL
);

CREATE TABLE public.billing_usage_watermarks (
    source character varying(16) NOT NULL,
    final_through timestamp(0) with time zone NOT NULL,
    reported_at timestamp(0) with time zone NOT NULL
);

CREATE TABLE public.binding_parameter_mappings (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    transport_binding_id bigint NOT NULL,
    profile_parameter_id bigint NOT NULL,
    direction character varying(255) NOT NULL,
    transport_locator jsonb NOT NULL,
    codec_config jsonb,
    transform_config jsonb,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.binding_parameter_mappings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.binding_parameter_mappings_id_seq OWNED BY public.binding_parameter_mappings.id;

CREATE TABLE public.brand_assets (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    billing_account_id bigint,
    organization_id bigint,
    role character varying(16) NOT NULL,
    content_hash character(64) NOT NULL,
    variants jsonb NOT NULL,
    uploaded_by bigint,
    replaced_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    CONSTRAINT brand_assets_one_owner CHECK (((billing_account_id IS NULL) <> (organization_id IS NULL))),
    CONSTRAINT brand_assets_role CHECK (((role)::text = ANY ((ARRAY['logo'::character varying, 'logo_dark'::character varying, 'icon'::character varying])::text[])))
);

CREATE SEQUENCE public.brand_assets_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.brand_assets_id_seq OWNED BY public.brand_assets.id;

CREATE TABLE public.brands (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    billing_account_id bigint NOT NULL,
    product_name character varying(40),
    short_name character varying(12),
    support_url character varying(2048),
    logo_asset_id bigint,
    logo_dark_asset_id bigint,
    icon_asset_id bigint,
    revision integer DEFAULT 1 NOT NULL,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.brands_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.brands_id_seq OWNED BY public.brands.id;

CREATE TABLE public.cache (
    key character varying(255) NOT NULL,
    value text NOT NULL,
    expiration bigint NOT NULL
);

CREATE TABLE public.cache_locks (
    key character varying(255) NOT NULL,
    owner character varying(255) NOT NULL,
    expiration bigint NOT NULL
);

CREATE TABLE public.dashboard_revisions (
    id bigint NOT NULL,
    dashboard_id bigint NOT NULL,
    revision integer NOT NULL,
    name character varying(255) NOT NULL,
    widgets jsonb NOT NULL,
    layouts jsonb NOT NULL,
    defaults json,
    tags jsonb NOT NULL,
    folder character varying(60),
    created_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    origin character varying(16)
);

CREATE SEQUENCE public.dashboard_revisions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.dashboard_revisions_id_seq OWNED BY public.dashboard_revisions.id;

CREATE TABLE public.dashboard_shares (
    id bigint NOT NULL,
    dashboard_id bigint NOT NULL,
    role_id bigint,
    user_id bigint,
    level character varying(8) NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    CONSTRAINT dashboard_shares_level CHECK (((level)::text = ANY ((ARRAY['view'::character varying, 'edit'::character varying])::text[]))),
    CONSTRAINT dashboard_shares_one_target CHECK (((role_id IS NULL) <> (user_id IS NULL)))
);

CREATE SEQUENCE public.dashboard_shares_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.dashboard_shares_id_seq OWNED BY public.dashboard_shares.id;

CREATE TABLE public.dashboard_user (
    dashboard_id bigint NOT NULL,
    user_id bigint NOT NULL,
    starred boolean DEFAULT false NOT NULL,
    last_viewed_at timestamp(0) with time zone
);

CREATE TABLE public.dashboards (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    widgets jsonb DEFAULT '[]'::jsonb NOT NULL,
    layouts jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_by bigint,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    revision integer DEFAULT 1 NOT NULL,
    defaults json,
    tags jsonb DEFAULT '[]'::jsonb NOT NULL,
    folder character varying(60),
    access character varying(16) DEFAULT 'organization'::character varying NOT NULL,
    archived_at timestamp(0) with time zone,
    archived_by bigint,
    archived_by_move_id bigint,
    CONSTRAINT dashboards_access CHECK (((access)::text = ANY ((ARRAY['organization'::character varying, 'restricted'::character varying])::text[])))
);

CREATE SEQUENCE public.dashboards_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.dashboards_id_seq OWNED BY public.dashboards.id;

CREATE TABLE public.device_adapter_candidates (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_adapter_id bigint NOT NULL,
    source_device_id character varying(128) NOT NULL,
    sparkplug_device_id character varying(80) NOT NULL,
    preview json NOT NULL,
    last_seen_at timestamp(0) without time zone NOT NULL,
    status character varying(255) DEFAULT 'discovered'::character varying NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_adapter_candidates_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_candidates_id_seq OWNED BY public.device_adapter_candidates.id;

CREATE TABLE public.device_adapter_credentials (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_adapter_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    username character varying(255) NOT NULL,
    password text NOT NULL,
    revoked_at timestamp(0) without time zone,
    created_by bigint NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_adapter_credentials_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_credentials_id_seq OWNED BY public.device_adapter_credentials.id;

CREATE TABLE public.device_adapter_deliveries (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_adapter_id bigint NOT NULL,
    kind character varying(16) NOT NULL,
    reason character varying(40),
    source character varying(16) NOT NULL,
    received_at timestamp(0) without time zone NOT NULL,
    source_address character varying(45),
    path character varying(512),
    content_type character varying(255),
    size integer DEFAULT 0 NOT NULL,
    delivery_id character varying(64),
    error character varying(300),
    input json,
    report_id character varying(80),
    created_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_adapter_deliveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_deliveries_id_seq OWNED BY public.device_adapter_deliveries.id;

CREATE TABLE public.device_adapter_operations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_adapter_id bigint NOT NULL,
    revision_uuid uuid,
    action character varying(255) NOT NULL,
    status character varying(255) DEFAULT 'queued'::character varying NOT NULL,
    diagnostic text,
    created_by bigint NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_adapter_operations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_operations_id_seq OWNED BY public.device_adapter_operations.id;

CREATE TABLE public.device_adapter_outcome_counts (
    device_adapter_id bigint NOT NULL,
    organization_id bigint NOT NULL,
    bucket timestamp(0) without time zone NOT NULL,
    outcome character varying(32) NOT NULL,
    count bigint DEFAULT '0'::bigint NOT NULL
);

CREATE TABLE public.device_adapter_poll_runs (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_adapter_id bigint NOT NULL,
    run_id character varying(64) NOT NULL,
    revision_uuid uuid,
    started_at timestamp(0) without time zone NOT NULL,
    finished_at timestamp(0) without time zone,
    outcome character varying(16) NOT NULL,
    http_status smallint,
    pages integer DEFAULT 0 NOT NULL,
    records integer DEFAULT 0 NOT NULL,
    published integer DEFAULT 0 NOT NULL,
    failed integer DEFAULT 0 NOT NULL,
    duplicates integer DEFAULT 0 NOT NULL,
    cursor_before character varying(512),
    cursor_after character varying(512),
    error character varying(300),
    next_attempt_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_adapter_poll_runs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_poll_runs_id_seq OWNED BY public.device_adapter_poll_runs.id;

CREATE TABLE public.device_adapter_proposals (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_adapter_id bigint,
    conversation_id uuid NOT NULL,
    user_id bigint NOT NULL,
    draft_revision integer,
    code text,
    summary character varying(1000) NOT NULL,
    evidence json NOT NULL,
    content_hash character varying(64) NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    organization_id bigint,
    kind character varying(16) DEFAULT 'change'::character varying NOT NULL,
    name character varying(255),
    artifact_uuid uuid,
    source json,
    fixtures json,
    removed_fixtures json
);

CREATE SEQUENCE public.device_adapter_proposals_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_proposals_id_seq OWNED BY public.device_adapter_proposals.id;

CREATE TABLE public.device_adapter_reports (
    report_id character varying(80) NOT NULL,
    created_at timestamp(0) without time zone NOT NULL
);

CREATE TABLE public.device_adapter_revisions (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_adapter_id bigint NOT NULL,
    revision integer NOT NULL,
    content_hash character varying(64) NOT NULL,
    definition json NOT NULL,
    secret_snapshot text NOT NULL,
    test_result json,
    tested_at timestamp(0) without time zone,
    created_by bigint NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_adapter_revisions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_revisions_id_seq OWNED BY public.device_adapter_revisions.id;

CREATE TABLE public.device_adapter_tenants (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    listen_port integer NOT NULL,
    runtime_token text NOT NULL,
    ingress_admin_password text NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    diagnostic text,
    ca_certificate text,
    broker_url character varying(255),
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    private_ranges json
);

CREATE SEQUENCE public.device_adapter_tenants_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_tenants_id_seq OWNED BY public.device_adapter_tenants.id;

CREATE TABLE public.device_adapter_webhook_secrets (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_adapter_id bigint NOT NULL,
    label character varying(80) NOT NULL,
    origin character varying(16) NOT NULL,
    secret text NOT NULL,
    created_by bigint,
    last_used_at timestamp(0) without time zone,
    expires_at timestamp(0) without time zone,
    revoked_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_adapter_webhook_secrets_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapter_webhook_secrets_id_seq OWNED BY public.device_adapter_webhook_secrets.id;

CREATE TABLE public.device_adapters (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_profile_artifact_id bigint NOT NULL,
    sparkplug_gateway_id bigint,
    name character varying(255) NOT NULL,
    draft_revision integer DEFAULT 1 NOT NULL,
    code text NOT NULL,
    fixtures json NOT NULL,
    source json NOT NULL,
    secrets text,
    applied_revision_uuid uuid,
    desired_revision_uuid uuid,
    status character varying(255) DEFAULT 'draft'::character varying NOT NULL,
    diagnostic text,
    health json,
    created_by bigint NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    ingest_id character varying(40),
    poll_state json,
    cursor_generation integer DEFAULT 0 NOT NULL,
    cursor_start timestamp(0) without time zone,
    adapter_connection_id bigint
);

CREATE SEQUENCE public.device_adapters_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_adapters_id_seq OWNED BY public.device_adapters.id;

CREATE TABLE public.device_bulk_onboarding_items (
    id bigint NOT NULL,
    device_bulk_onboarding_id bigint NOT NULL,
    source_device_id character varying(128) NOT NULL,
    discovery_candidate_id bigint,
    device_id bigint,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    reason character varying(500),
    attempts smallint DEFAULT '0'::smallint NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_bulk_onboarding_items_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_bulk_onboarding_items_id_seq OWNED BY public.device_bulk_onboarding_items.id;

CREATE TABLE public.device_bulk_onboardings (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    sparkplug_gateway_id bigint NOT NULL,
    device_profile_artifact_id bigint NOT NULL,
    name_pattern character varying(120) NOT NULL,
    request_hash character(64) NOT NULL,
    status character varying(255) DEFAULT 'queued'::character varying NOT NULL,
    created_by bigint NOT NULL,
    started_at timestamp(0) with time zone,
    finished_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_bulk_onboardings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_bulk_onboardings_id_seq OWNED BY public.device_bulk_onboardings.id;

CREATE TABLE public.device_commands (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_id bigint NOT NULL,
    device_configuration_id bigint NOT NULL,
    parameter_uuid uuid NOT NULL,
    idempotency_key uuid NOT NULL,
    value jsonb NOT NULL,
    status character varying(255) DEFAULT 'prepared'::character varying NOT NULL,
    outstanding_key character varying(255),
    created_by bigint,
    confirmed_at timestamp(0) with time zone,
    expires_at timestamp(0) with time zone NOT NULL,
    sent_at timestamp(0) with time zone,
    completed_at timestamp(0) with time zone,
    diagnostic text,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    reason character varying(32),
    previous_value json,
    override_duration character varying(24),
    override_release_at timestamp(0) with time zone,
    origin character varying(24),
    automation_workflow_id bigint,
    integration_application_id bigint
);

CREATE SEQUENCE public.device_commands_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_commands_id_seq OWNED BY public.device_commands.id;

CREATE TABLE public.device_configurations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_id bigint NOT NULL,
    device_profile_artifact_id bigint NOT NULL,
    revision integer NOT NULL,
    definition_hash character varying(64) NOT NULL,
    definition jsonb NOT NULL,
    created_by bigint,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.device_configurations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_configurations_id_seq OWNED BY public.device_configurations.id;

CREATE TABLE public.device_discovery_candidates (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    sparkplug_gateway_id bigint NOT NULL,
    source_device_id character varying(255) DEFAULT ''::character varying NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    presence character varying(255) DEFAULT 'unseen'::character varying NOT NULL,
    session_id character varying(255),
    birth_revision integer DEFAULT 0 NOT NULL,
    metrics jsonb NOT NULL,
    last_seen_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_discovery_candidates_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_discovery_candidates_id_seq OWNED BY public.device_discovery_candidates.id;

CREATE TABLE public.device_inbox (
    uuid uuid NOT NULL,
    type character varying(255) NOT NULL,
    received_at timestamp(0) with time zone NOT NULL
);

CREATE TABLE public.device_installations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_id bigint NOT NULL,
    device_adapter_candidate_id bigint NOT NULL,
    adapter_revision_uuid uuid NOT NULL,
    manufacturer_serial character varying(128) NOT NULL,
    started_at timestamp(0) without time zone NOT NULL,
    ended_at timestamp(0) without time zone,
    created_by bigint NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    ended_reason character varying(255),
    keeps_last_readings boolean DEFAULT false NOT NULL,
    CONSTRAINT device_installations_ended_reason_check CHECK (((ended_reason)::text = ANY ((ARRAY['archived'::character varying, 'moved'::character varying])::text[])))
);

CREATE SEQUENCE public.device_installations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_installations_id_seq OWNED BY public.device_installations.id;

CREATE TABLE public.device_links (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    predecessor_device_id bigint NOT NULL,
    successor_device_id bigint NOT NULL,
    source_organization_id bigint NOT NULL,
    target_organization_id bigint NOT NULL,
    device_move_id bigint,
    cutover_at timestamp(0) with time zone NOT NULL,
    history_included boolean DEFAULT false NOT NULL,
    history_stopped_at timestamp(0) with time zone,
    history_stopped_by bigint,
    history_stopped_reason character varying(255),
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    CONSTRAINT device_links_history_stopped_reason_check CHECK (((history_stopped_reason)::text = ANY ((ARRAY['stopped'::character varying, 'left_account'::character varying])::text[])))
);

CREATE SEQUENCE public.device_links_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_links_id_seq OWNED BY public.device_links.id;

CREATE TABLE public.device_location_bindings (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_id bigint NOT NULL,
    configuration_uuid uuid NOT NULL,
    generation integer NOT NULL,
    latitude_parameter_uuid uuid NOT NULL,
    longitude_parameter_uuid uuid NOT NULL,
    accuracy_parameter_uuid uuid,
    max_age_seconds integer DEFAULT 90 NOT NULL,
    max_future_skew_seconds integer DEFAULT 5 NOT NULL,
    allow_unknown_accuracy boolean DEFAULT true NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    updated_by bigint NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_location_bindings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_location_bindings_id_seq OWNED BY public.device_location_bindings.id;

CREATE TABLE public.device_move_devices (
    id bigint NOT NULL,
    device_move_id bigint NOT NULL,
    predecessor_device_id bigint NOT NULL,
    successor_device_id bigint,
    name character varying(255) NOT NULL,
    code character varying(128) NOT NULL,
    was_active boolean NOT NULL,
    arrives_active boolean NOT NULL,
    stop_operation_uuid uuid,
    state character varying(255) NOT NULL,
    outstanding_key bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    target_entity_id bigint,
    CONSTRAINT device_move_devices_state_check CHECK (((state)::text = ANY ((ARRAY['waiting'::character varying, 'stopping'::character varying, 'stopped'::character varying, 'moved'::character varying, 'failed'::character varying])::text[])))
);

CREATE SEQUENCE public.device_move_devices_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_move_devices_id_seq OWNED BY public.device_move_devices.id;

CREATE TABLE public.device_move_items (
    id bigint NOT NULL,
    device_move_id bigint NOT NULL,
    kind character varying(255) NOT NULL,
    source_item_id bigint NOT NULL,
    uses_only_moving boolean NOT NULL,
    action character varying(255) NOT NULL,
    omitted jsonb NOT NULL,
    target_item_id bigint,
    arrives_running boolean,
    attention text,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    CONSTRAINT device_move_items_action_check CHECK (((action)::text = ANY ((ARRAY['move'::character varying, 'copy'::character varying, 'keep'::character varying, 'archive'::character varying])::text[]))),
    CONSTRAINT device_move_items_kind_check CHECK (((kind)::text = ANY ((ARRAY['dashboard'::character varying, 'automation'::character varying])::text[])))
);

CREATE SEQUENCE public.device_move_items_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_move_items_id_seq OWNED BY public.device_move_items.id;

CREATE TABLE public.device_moves (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    operation_uuid uuid NOT NULL,
    request_hash character(64) NOT NULL,
    source_organization_id bigint NOT NULL,
    target_organization_id bigint NOT NULL,
    billing_account_id bigint NOT NULL,
    mover_id bigint NOT NULL,
    origin character varying(255) NOT NULL,
    include_history boolean DEFAULT false NOT NULL,
    status character varying(255) NOT NULL,
    failure_reason text,
    review jsonb NOT NULL,
    confirmed_at timestamp(0) with time zone NOT NULL,
    cutover_at timestamp(0) with time zone,
    finished_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    turns_on_automations boolean DEFAULT false NOT NULL,
    CONSTRAINT device_moves_origin_check CHECK (((origin)::text = ANY ((ARRAY['devices'::character varying, 'device'::character varying, 'assistant'::character varying])::text[]))),
    CONSTRAINT device_moves_status_check CHECK (((status)::text = ANY ((ARRAY['stopping'::character varying, 'completed'::character varying, 'failed'::character varying])::text[])))
);

CREATE SEQUENCE public.device_moves_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_moves_id_seq OWNED BY public.device_moves.id;

CREATE TABLE public.device_onboardings (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_id bigint NOT NULL,
    sparkplug_gateway_id bigint NOT NULL,
    device_profile_artifact_id bigint NOT NULL,
    mode character varying(16) NOT NULL,
    source_device_id character varying(128) DEFAULT ''::character varying NOT NULL,
    request_hash character varying(64) NOT NULL,
    provisioned_at timestamp(0) without time zone,
    diagnostic text,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    released_at timestamp(0) without time zone
);

CREATE SEQUENCE public.device_onboardings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_onboardings_id_seq OWNED BY public.device_onboardings.id;

CREATE TABLE public.device_operations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_id bigint NOT NULL,
    actor_id bigint,
    target_state character varying(255) NOT NULL,
    kind character varying(255) NOT NULL,
    expected_generation integer NOT NULL,
    generation integer NOT NULL,
    configuration_uuid uuid,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    outstanding_key character varying(255),
    diagnostic text,
    created_at timestamp(0) with time zone NOT NULL,
    completed_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_operations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_operations_id_seq OWNED BY public.device_operations.id;

CREATE TABLE public.device_outbox (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    type character varying(255) NOT NULL,
    payload jsonb NOT NULL,
    lease_token uuid,
    leased_until timestamp(0) with time zone,
    published_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.device_outbox_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_outbox_id_seq OWNED BY public.device_outbox.id;

CREATE TABLE public.device_profile_artifacts (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_profile_id bigint NOT NULL,
    revision integer NOT NULL,
    definition_hash character(64) NOT NULL,
    definition jsonb NOT NULL,
    status character varying(255) DEFAULT 'active'::character varying NOT NULL,
    compiled_at timestamp(0) with time zone NOT NULL,
    compiled_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_profile_artifacts_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_profile_artifacts_id_seq OWNED BY public.device_profile_artifacts.id;

CREATE TABLE public.device_profile_copies (
    id bigint NOT NULL,
    source_profile_id bigint NOT NULL,
    source_artifact_id bigint NOT NULL,
    target_organization_id bigint NOT NULL,
    target_profile_id bigint NOT NULL,
    target_artifact_id bigint NOT NULL,
    parameter_map jsonb NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_profile_copies_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_profile_copies_id_seq OWNED BY public.device_profile_copies.id;

CREATE TABLE public.device_profile_migration_items (
    id bigint NOT NULL,
    device_profile_migration_id bigint NOT NULL,
    device_id bigint NOT NULL,
    from_configuration_uuid uuid NOT NULL,
    to_configuration_uuid uuid,
    operation_uuid uuid,
    status character varying(16) DEFAULT 'pending'::character varying NOT NULL,
    reason character varying(500),
    attempts smallint DEFAULT '0'::smallint NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    CONSTRAINT device_profile_migration_items_status_check CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'requested'::character varying, 'applied'::character varying, 'failed'::character varying, 'skipped'::character varying])::text[])))
);

CREATE SEQUENCE public.device_profile_migration_items_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_profile_migration_items_id_seq OWNED BY public.device_profile_migration_items.id;

CREATE TABLE public.device_profile_migrations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_profile_id bigint NOT NULL,
    device_profile_artifact_id bigint NOT NULL,
    kind character varying(16) DEFAULT 'migration'::character varying NOT NULL,
    parameter_unit_correction_id bigint,
    target_revision integer NOT NULL,
    from_revisions jsonb NOT NULL,
    request_hash character(64) NOT NULL,
    status character varying(16) DEFAULT 'queued'::character varying NOT NULL,
    created_by bigint NOT NULL,
    started_at timestamp(0) with time zone,
    finished_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    CONSTRAINT device_profile_migrations_kind_check CHECK (((kind)::text = ANY ((ARRAY['migration'::character varying, 'correction'::character varying])::text[]))),
    CONSTRAINT device_profile_migrations_status_check CHECK (((status)::text = ANY ((ARRAY['queued'::character varying, 'running'::character varying, 'succeeded'::character varying, 'partial_failure'::character varying, 'failed'::character varying])::text[])))
);

CREATE SEQUENCE public.device_profile_migrations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_profile_migrations_id_seq OWNED BY public.device_profile_migrations.id;

CREATE TABLE public.device_profiles (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint,
    code character varying(255) NOT NULL,
    name character varying(255) NOT NULL,
    description text,
    category character varying(255),
    status character varying(255) DEFAULT 'draft'::character varying NOT NULL,
    revision integer DEFAULT 0 NOT NULL,
    draft_revision integer DEFAULT 1 NOT NULL,
    definition_hash character(64),
    extensions jsonb,
    published_at timestamp(0) with time zone,
    created_by bigint,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    deleted_at timestamp(0) with time zone
);

CREATE SEQUENCE public.device_profiles_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.device_profiles_id_seq OWNED BY public.device_profiles.id;

CREATE TABLE public.devices (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    code character varying(255) NOT NULL,
    name character varying(255) NOT NULL,
    serial_number character varying(255),
    description text,
    lifecycle character varying(255) DEFAULT 'registered'::character varying NOT NULL,
    presence character varying(255) DEFAULT 'unseen'::character varying NOT NULL,
    deployment_status character varying(255) DEFAULT 'idle'::character varying NOT NULL,
    draft_revision integer DEFAULT 1 NOT NULL,
    deployment_generation integer DEFAULT 0 NOT NULL,
    draft jsonb,
    device_discovery_candidate_id bigint,
    reserved_source_uuid uuid,
    desired_configuration_uuid uuid,
    applied_configuration_uuid uuid,
    diagnostic text,
    last_seen_at timestamp(0) with time zone,
    runtime_seen_at timestamp(0) with time zone,
    created_by bigint,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    last_applied_configuration_uuid uuid,
    state_revision bigint DEFAULT '0'::bigint NOT NULL,
    site_id bigint,
    tags json,
    custom_attributes json,
    applied_generation integer,
    limit_place_at timestamp(0) with time zone,
    entity_id bigint
);

CREATE SEQUENCE public.devices_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.devices_id_seq OWNED BY public.devices.id;

CREATE TABLE public.entities (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    entity_type_id bigint NOT NULL,
    parent_id bigint,
    name character varying(120) NOT NULL,
    path_name character varying(64) NOT NULL,
    depth smallint NOT NULL,
    path text NOT NULL,
    description text,
    timezone character varying(64),
    address text,
    latitude numeric(9,6),
    longitude numeric(9,6),
    custom_attributes json,
    archived_at timestamp(0) without time zone,
    archived_by bigint,
    created_by bigint,
    updated_by bigint,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.entities_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.entities_id_seq OWNED BY public.entities.id;

CREATE TABLE public.entity_changes (
    id bigint NOT NULL,
    organization_id bigint NOT NULL,
    entity_id bigint NOT NULL,
    kind character varying(16) NOT NULL,
    old_parent_id bigint,
    new_parent_id bigint,
    old_path_name character varying(64),
    new_path_name character varying(64),
    old_type_id bigint,
    new_type_id bigint,
    user_id bigint,
    changed_at timestamp(0) without time zone NOT NULL,
    CONSTRAINT entity_changes_kind CHECK (((kind)::text = ANY ((ARRAY['created'::character varying, 'moved'::character varying, 'renamed'::character varying, 'retyped'::character varying, 'archived'::character varying, 'restored'::character varying])::text[])))
);

CREATE SEQUENCE public.entity_changes_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.entity_changes_id_seq OWNED BY public.entity_changes.id;

CREATE TABLE public.entity_closure (
    ancestor_id bigint NOT NULL,
    descendant_id bigint NOT NULL,
    depth smallint NOT NULL
);

CREATE TABLE public.entity_memberships (
    id bigint NOT NULL,
    organization_id bigint NOT NULL,
    member_id bigint NOT NULL,
    group_id bigint NOT NULL,
    group_type_id bigint NOT NULL,
    started_at timestamp(0) without time zone NOT NULL,
    ended_at timestamp(0) without time zone,
    end_reason character varying(24),
    started_by bigint,
    ended_by bigint
);

CREATE SEQUENCE public.entity_memberships_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.entity_memberships_id_seq OWNED BY public.entity_memberships.id;

CREATE TABLE public.entity_placements (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_id bigint NOT NULL,
    entity_id bigint NOT NULL,
    leaf_names json,
    started_at timestamp(0) without time zone,
    ended_at timestamp(0) without time zone,
    end_reason character varying(24),
    started_by bigint,
    ended_by bigint
);

CREATE SEQUENCE public.entity_placements_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.entity_placements_id_seq OWNED BY public.entity_placements.id;

CREATE TABLE public.entity_types (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    key character varying(40) NOT NULL,
    name character varying(80) NOT NULL,
    top_level boolean DEFAULT false NOT NULL,
    parent_type_keys json NOT NULL,
    member_type_keys json NOT NULL,
    accepts_devices boolean DEFAULT false NOT NULL,
    carries_timezone boolean DEFAULT false NOT NULL,
    carries_location boolean DEFAULT false NOT NULL,
    naming_template character varying(120),
    naming_example character varying(64),
    naming_description character varying(240),
    preset_keys json NOT NULL,
    created_by bigint,
    updated_by bigint,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.entity_types_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.entity_types_id_seq OWNED BY public.entity_types.id;

CREATE TABLE public.failed_jobs (
    id bigint NOT NULL,
    uuid character varying(255) NOT NULL,
    connection character varying(255) NOT NULL,
    queue character varying(255) NOT NULL,
    payload text NOT NULL,
    exception text NOT NULL,
    failed_at timestamp(0) without time zone DEFAULT CURRENT_TIMESTAMP NOT NULL
);

CREATE SEQUENCE public.failed_jobs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.failed_jobs_id_seq OWNED BY public.failed_jobs.id;

CREATE TABLE public.geofence_activation_batches (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    geofence_id bigint NOT NULL,
    geofence_revision integer NOT NULL,
    request_hash character(64) NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    created_by bigint,
    application_uuid uuid,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.geofence_activation_batches_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.geofence_activation_batches_id_seq OWNED BY public.geofence_activation_batches.id;

CREATE TABLE public.geofence_activation_items (
    id bigint NOT NULL,
    geofence_activation_batch_id bigint NOT NULL,
    geofence_assignment_id bigint,
    assignment_uuid uuid NOT NULL,
    device_uuid uuid NOT NULL,
    operation_uuid uuid NOT NULL,
    target character varying(255) DEFAULT 'active'::character varying NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    diagnostic text,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.geofence_activation_items_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.geofence_activation_items_id_seq OWNED BY public.geofence_activation_items.id;

CREATE TABLE public.geofence_assignments (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    geofence_id bigint NOT NULL,
    device_location_binding_id bigint NOT NULL,
    automation_workflow_id bigint NOT NULL,
    policy json NOT NULL,
    desired_geofence_revision integer NOT NULL,
    applied_geofence_revision integer,
    status character varying(255) DEFAULT 'inactive'::character varying NOT NULL,
    diagnostic text,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.geofence_assignments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.geofence_assignments_id_seq OWNED BY public.geofence_assignments.id;

CREATE TABLE public.geofence_events (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    geofence_id bigint NOT NULL,
    geofence_assignment_id bigint,
    transition_id character varying(64) NOT NULL,
    type character varying(255) NOT NULL,
    source_event_uuid uuid,
    snapshot json NOT NULL,
    occurred_at timestamp(0) with time zone NOT NULL,
    recorded_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.geofence_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.geofence_events_id_seq OWNED BY public.geofence_events.id;

CREATE TABLE public.geofences (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    geometry json NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    created_by bigint,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.geofences_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.geofences_id_seq OWNED BY public.geofences.id;

CREATE TABLE public.integration_applications (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    abilities json NOT NULL,
    device_uuids json NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    revoked_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    grant_revision integer DEFAULT 1 NOT NULL,
    entity_uuids json,
    oauth_client_id uuid
);

CREATE SEQUENCE public.integration_applications_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.integration_applications_id_seq OWNED BY public.integration_applications.id;

CREATE TABLE public.integration_events (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    sequence bigint NOT NULL,
    device_uuid uuid NOT NULL,
    resource_uuid uuid NOT NULL,
    type character varying(255) NOT NULL,
    snapshot json NOT NULL,
    occurred_at timestamp(0) with time zone NOT NULL,
    recorded_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.integration_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.integration_events_id_seq OWNED BY public.integration_events.id;

CREATE TABLE public.integration_stream_sessions (
    id bigint NOT NULL,
    integration_application_id bigint NOT NULL,
    organization_id bigint NOT NULL,
    opened_at timestamp(0) with time zone NOT NULL,
    last_seen_at timestamp(0) with time zone NOT NULL,
    last_position character varying(20),
    device_count integer NOT NULL,
    closed_at timestamp(0) with time zone,
    close_reason character varying(32)
);

CREATE SEQUENCE public.integration_stream_sessions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.integration_stream_sessions_id_seq OWNED BY public.integration_stream_sessions.id;

CREATE TABLE public.integration_streams (
    organization_id bigint NOT NULL,
    sequence bigint DEFAULT '0'::bigint NOT NULL
);

CREATE TABLE public.integration_webhook_attempts (
    id bigint NOT NULL,
    integration_webhook_delivery_id bigint NOT NULL,
    attempt integer NOT NULL,
    http_status smallint,
    outcome character varying(255) NOT NULL,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.integration_webhook_attempts_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.integration_webhook_attempts_id_seq OWNED BY public.integration_webhook_attempts.id;

CREATE TABLE public.integration_webhook_deliveries (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    integration_webhook_id bigint NOT NULL,
    integration_event_id bigint NOT NULL,
    webhook_revision integer NOT NULL,
    body text NOT NULL,
    status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    attempt_limit integer DEFAULT 5 NOT NULL,
    retry_revision integer DEFAULT 0 NOT NULL,
    next_attempt_at timestamp(0) with time zone NOT NULL,
    expires_at timestamp(0) with time zone NOT NULL,
    delivered_at timestamp(0) with time zone,
    diagnostic character varying(255),
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.integration_webhook_deliveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.integration_webhook_deliveries_id_seq OWNED BY public.integration_webhook_deliveries.id;

CREATE TABLE public.integration_webhooks (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    integration_application_id bigint NOT NULL,
    url character varying(2048) NOT NULL,
    secret text NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    grant_revision integer NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    cursor bigint DEFAULT '0'::bigint NOT NULL,
    next_dispatch_at timestamp(0) with time zone,
    diagnostic character varying(255),
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.integration_webhooks_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.integration_webhooks_id_seq OWNED BY public.integration_webhooks.id;

CREATE TABLE public.job_batches (
    id character varying(255) NOT NULL,
    name character varying(255) NOT NULL,
    total_jobs integer NOT NULL,
    pending_jobs integer NOT NULL,
    failed_jobs integer NOT NULL,
    failed_job_ids text NOT NULL,
    options text,
    cancelled_at integer,
    created_at integer NOT NULL,
    finished_at integer
);

CREATE TABLE public.jobs (
    id bigint NOT NULL,
    queue character varying(255) NOT NULL,
    payload text NOT NULL,
    attempts smallint NOT NULL,
    reserved_at integer,
    available_at integer NOT NULL,
    created_at integer NOT NULL
);

CREATE SEQUENCE public.jobs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.jobs_id_seq OWNED BY public.jobs.id;

CREATE TABLE public.kept_sign_ins (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    user_id bigint NOT NULL,
    secret_hash character(64) NOT NULL,
    label character varying(120) NOT NULL,
    created_at timestamp(0) with time zone NOT NULL,
    expires_at timestamp(0) with time zone NOT NULL,
    last_used_at timestamp(0) with time zone,
    ended_at timestamp(0) with time zone,
    end_reason character varying(32),
    portal_address character varying(40)
);

COMMENT ON COLUMN public.kept_sign_ins.secret_hash IS 'SHA-256 of the cookie''s secret; the secret is never stored';

COMMENT ON COLUMN public.kept_sign_ins.expires_at IS 'created_at + 30 days; never extended';

COMMENT ON COLUMN public.kept_sign_ins.end_reason IS 'signed_out, password_reset or device_removed';

CREATE SEQUENCE public.kept_sign_ins_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.kept_sign_ins_id_seq OWNED BY public.kept_sign_ins.id;

CREATE TABLE public.migrations (
    id integer NOT NULL,
    migration character varying(255) NOT NULL,
    batch integer NOT NULL
);

CREATE SEQUENCE public.migrations_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.migrations_id_seq OWNED BY public.migrations.id;

CREATE TABLE public.model_has_permissions (
    permission_id bigint NOT NULL,
    model_type character varying(255) NOT NULL,
    model_id bigint NOT NULL,
    organization_id bigint NOT NULL
);

CREATE TABLE public.model_has_roles (
    role_id bigint NOT NULL,
    model_type character varying(255) NOT NULL,
    model_id bigint NOT NULL,
    organization_id bigint NOT NULL
);

CREATE TABLE public.notification_email_deliveries (
    id bigint NOT NULL,
    notification_event_id bigint NOT NULL,
    user_id bigint NOT NULL,
    status character varying(20) DEFAULT 'pending'::character varying NOT NULL,
    sent_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.notification_email_deliveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.notification_email_deliveries_id_seq OWNED BY public.notification_email_deliveries.id;

CREATE TABLE public.notification_events (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    source character varying(20) NOT NULL,
    event_key character varying(64) NOT NULL,
    incident_key character varying(64) NOT NULL,
    organization_id bigint,
    severity character varying(20) NOT NULL,
    status character varying(20) NOT NULL,
    active boolean DEFAULT false NOT NULL,
    title character varying(255) NOT NULL,
    summary text NOT NULL,
    service character varying(255),
    environment character varying(255),
    link character varying(255),
    labels json,
    occurred_at timestamp(0) without time zone NOT NULL,
    last_seen_at timestamp(0) without time zone NOT NULL,
    occurrences integer DEFAULT 1 NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.notification_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.notification_events_id_seq OWNED BY public.notification_events.id;

CREATE TABLE public.notification_preferences (
    id bigint NOT NULL,
    user_id bigint NOT NULL,
    email_enabled boolean DEFAULT true NOT NULL,
    revision integer DEFAULT 0 NOT NULL,
    grid json NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    ticket_email boolean DEFAULT true NOT NULL,
    push_enabled boolean DEFAULT false NOT NULL,
    push_levels jsonb,
    push_revision integer DEFAULT 0 NOT NULL
);

COMMENT ON COLUMN public.notification_preferences.push_levels IS '{"critical","warning","info","recovery"} booleans';

CREATE SEQUENCE public.notification_preferences_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.notification_preferences_id_seq OWNED BY public.notification_preferences.id;

CREATE TABLE public.notifications (
    id uuid NOT NULL,
    type character varying(255) NOT NULL,
    notifiable_type character varying(255) NOT NULL,
    notifiable_id bigint NOT NULL,
    data jsonb NOT NULL,
    read_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE TABLE public.oauth_access_tokens (
    id character(80) NOT NULL,
    user_id bigint,
    client_id uuid NOT NULL,
    name character varying(255),
    scopes text,
    revoked boolean NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    expires_at timestamp(0) without time zone
);

CREATE TABLE public.oauth_auth_codes (
    id character(80) NOT NULL,
    user_id bigint NOT NULL,
    client_id uuid NOT NULL,
    scopes text,
    revoked boolean NOT NULL,
    expires_at timestamp(0) without time zone
);

CREATE TABLE public.oauth_clients (
    id uuid NOT NULL,
    owner_type character varying(255),
    owner_id bigint,
    name character varying(255) NOT NULL,
    secret character varying(255),
    provider character varying(255),
    redirect_uris text NOT NULL,
    grant_types text NOT NULL,
    revoked boolean NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE TABLE public.oauth_device_codes (
    id character(80) NOT NULL,
    user_id bigint,
    client_id uuid NOT NULL,
    user_code character(8) NOT NULL,
    scopes text NOT NULL,
    revoked boolean NOT NULL,
    user_approved_at timestamp(0) without time zone,
    last_polled_at timestamp(0) without time zone,
    expires_at timestamp(0) without time zone
);

CREATE TABLE public.oauth_refresh_tokens (
    id character(80) NOT NULL,
    access_token_id character(80) NOT NULL,
    revoked boolean NOT NULL,
    expires_at timestamp(0) without time zone
);

CREATE TABLE public.operation_heartbeats (
    name character varying(255) NOT NULL,
    seen_at bigint NOT NULL
);

CREATE TABLE public.operation_http_buckets (
    minute bigint NOT NULL,
    status_class integer NOT NULL,
    requests bigint DEFAULT '0'::bigint NOT NULL,
    duration_seconds double precision DEFAULT '0'::double precision NOT NULL
);

CREATE TABLE public.organization_invitations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint,
    email character varying(255) NOT NULL,
    role_ids json NOT NULL,
    token_hash character(64) NOT NULL,
    invited_by_user_id bigint,
    expires_at timestamp(0) without time zone NOT NULL,
    accepted_at timestamp(0) without time zone,
    revoked_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    grants_super_admin boolean DEFAULT false NOT NULL,
    CONSTRAINT organization_invitations_kind_check CHECK (((organization_id IS NULL) = grants_super_admin))
);

CREATE SEQUENCE public.organization_invitations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.organization_invitations_id_seq OWNED BY public.organization_invitations.id;

CREATE TABLE public.organization_permission (
    organization_id bigint NOT NULL,
    permission_id bigint NOT NULL
);

CREATE TABLE public.organization_user (
    id bigint NOT NULL,
    organization_id bigint NOT NULL,
    user_id bigint NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.organization_user_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.organization_user_id_seq OWNED BY public.organization_user.id;

CREATE TABLE public.organizations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    name character varying(255) NOT NULL,
    slug character varying(255) NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    deleted_at timestamp(0) without time zone,
    permissions_restricted boolean DEFAULT false NOT NULL,
    timezone character varying(64),
    agent_access_enabled boolean DEFAULT false NOT NULL,
    agent_access_changed_at timestamp(0) without time zone,
    billing_account_id bigint NOT NULL,
    two_step_required boolean DEFAULT false NOT NULL,
    logo_asset_id bigint,
    logo_dark_asset_id bigint,
    building_writes_enabled boolean DEFAULT false NOT NULL,
    override_default_duration character varying(24) DEFAULT 'four_hours'::character varying NOT NULL,
    partner_connections_enabled boolean DEFAULT false NOT NULL,
    partner_connections_changed_at timestamp(0) without time zone
);

CREATE SEQUENCE public.organizations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.organizations_id_seq OWNED BY public.organizations.id;

CREATE TABLE public.overrides (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_id bigint NOT NULL,
    parameter_uuid uuid NOT NULL,
    parameter_key character varying(120) NOT NULL,
    device_command_id bigint,
    made_by bigint,
    value json NOT NULL,
    automatic json NOT NULL,
    started_at timestamp(0) with time zone NOT NULL,
    release_at timestamp(0) with time zone,
    release_command_id bigint,
    release_failed_at timestamp(0) with time zone,
    release_failure character varying(500),
    released_at timestamp(0) with time zone,
    ended character varying(16),
    released_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    automation_workflow_id bigint
);

CREATE SEQUENCE public.overrides_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.overrides_id_seq OWNED BY public.overrides.id;

CREATE TABLE public.parameter_placements (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    device_id bigint NOT NULL,
    parameter_uuid uuid NOT NULL,
    parameter_key character varying(128) NOT NULL,
    entity_id bigint NOT NULL,
    leaf_name character varying(64) NOT NULL,
    started_at timestamp(0) without time zone,
    ended_at timestamp(0) without time zone,
    end_reason character varying(24),
    started_by bigint,
    ended_by bigint
);

CREATE SEQUENCE public.parameter_placements_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.parameter_placements_id_seq OWNED BY public.parameter_placements.id;

CREATE TABLE public.passkeys (
    id bigint NOT NULL,
    user_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    credential_id character varying(255) NOT NULL,
    credential json NOT NULL,
    last_used_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    relying_party_id character varying(253) DEFAULT ''::character varying NOT NULL
);

CREATE SEQUENCE public.passkeys_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.passkeys_id_seq OWNED BY public.passkeys.id;

CREATE TABLE public.password_reset_tokens (
    email character varying(255) NOT NULL,
    token character varying(255) NOT NULL,
    created_at timestamp(0) without time zone
);

CREATE TABLE public.permissions (
    id bigint NOT NULL,
    name character varying(255) NOT NULL,
    guard_name character varying(255) NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    "group" character varying(255)
);

CREATE SEQUENCE public.permissions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.permissions_id_seq OWNED BY public.permissions.id;

CREATE TABLE public.personal_access_tokens (
    id bigint NOT NULL,
    tokenable_type character varying(255) NOT NULL,
    tokenable_id bigint NOT NULL,
    name text NOT NULL,
    token character varying(64) NOT NULL,
    abilities text,
    last_used_at timestamp(0) without time zone,
    expires_at timestamp(0) without time zone,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.personal_access_tokens_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.personal_access_tokens_id_seq OWNED BY public.personal_access_tokens.id;

CREATE TABLE public.platform_role_permission (
    platform_role_id bigint NOT NULL,
    permission_id bigint NOT NULL
);

CREATE TABLE public.platform_role_user (
    platform_role_id bigint NOT NULL,
    user_id bigint NOT NULL
);

CREATE TABLE public.platform_roles (
    id bigint NOT NULL,
    key character varying(255) NOT NULL,
    display_name character varying(255) NOT NULL,
    is_system boolean DEFAULT true NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone
);

CREATE SEQUENCE public.platform_roles_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.platform_roles_id_seq OWNED BY public.platform_roles.id;

CREATE TABLE public.portal_addresses (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    billing_account_id bigint,
    kind character varying(16) NOT NULL,
    host character varying(253) NOT NULL,
    state character varying(16) NOT NULL,
    claim_token character varying(32),
    claimed_by bigint,
    suspended_by bigint,
    claimed_at timestamp(0) with time zone,
    activated_at timestamp(0) with time zone,
    last_checked_at timestamp(0) with time zone,
    last_reachable_at timestamp(0) with time zone,
    failed_checks smallint DEFAULT '0'::smallint NOT NULL,
    unreachable_since timestamp(0) with time zone,
    suspended_at timestamp(0) with time zone,
    released_at timestamp(0) with time zone,
    redirect_to_id bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    certificate_expires_at timestamp(0) without time zone,
    certificate_checked_at timestamp(0) without time zone,
    allowance_off_since timestamp(0) without time zone
);

CREATE SEQUENCE public.portal_addresses_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.portal_addresses_id_seq OWNED BY public.portal_addresses.id;

CREATE TABLE public.profile_calculation_inputs (
    id bigint NOT NULL,
    profile_calculation_id bigint NOT NULL,
    profile_parameter_id bigint NOT NULL,
    alias character varying(255) NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.profile_calculation_inputs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.profile_calculation_inputs_id_seq OWNED BY public.profile_calculation_inputs.id;

CREATE TABLE public.profile_calculations (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_profile_id bigint NOT NULL,
    target_profile_parameter_id bigint NOT NULL,
    engine character varying(255) DEFAULT 'json_logic'::character varying NOT NULL,
    expression jsonb NOT NULL,
    trigger character varying(255) DEFAULT 'on_input_change'::character varying NOT NULL,
    failure_policy character varying(255) DEFAULT 'mark_invalid'::character varying NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.profile_calculations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.profile_calculations_id_seq OWNED BY public.profile_calculations.id;

CREATE TABLE public.profile_parameter_groups (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_profile_id bigint NOT NULL,
    code character varying(255) NOT NULL,
    label character varying(255) NOT NULL,
    description text,
    sort_order integer DEFAULT 0 NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.profile_parameter_groups_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.profile_parameter_groups_id_seq OWNED BY public.profile_parameter_groups.id;

CREATE TABLE public.profile_parameters (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_profile_id bigint NOT NULL,
    parameter_group_id bigint,
    key character varying(255) NOT NULL,
    label character varying(255) NOT NULL,
    description text,
    kind character varying(255) NOT NULL,
    data_type character varying(255) NOT NULL,
    format character varying(255),
    unit character varying(255),
    reports_state boolean DEFAULT true NOT NULL,
    accepts_command boolean DEFAULT false NOT NULL,
    validation_logic jsonb,
    display_config jsonb,
    reporting_config jsonb,
    counter_config jsonb,
    sort_order integer DEFAULT 0 NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    ingress_conversion json
);

CREATE SEQUENCE public.profile_parameters_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.profile_parameters_id_seq OWNED BY public.profile_parameters.id;

CREATE TABLE public.push_devices (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    user_id bigint NOT NULL,
    endpoint text NOT NULL,
    endpoint_hash character(64) NOT NULL,
    public_key text NOT NULL,
    auth_token text NOT NULL,
    content_encoding character varying(16) DEFAULT 'aes128gcm'::character varying NOT NULL,
    label character varying(60) NOT NULL,
    kept_sign_in_id bigint,
    session_id text,
    created_at timestamp(0) with time zone NOT NULL,
    last_synced_at timestamp(0) with time zone NOT NULL,
    last_reached_at timestamp(0) with time zone,
    last_failed_at timestamp(0) with time zone,
    last_failure character varying(255),
    portal_address_id bigint
);

COMMENT ON COLUMN public.push_devices.endpoint IS 'Push service URL, encrypted';

COMMENT ON COLUMN public.push_devices.endpoint_hash IS 'SHA-256 of the endpoint, for lookup';

COMMENT ON COLUMN public.push_devices.public_key IS 'Browser''s p256dh key, encrypted';

COMMENT ON COLUMN public.push_devices.auth_token IS 'Browser''s auth secret, encrypted';

COMMENT ON COLUMN public.push_devices.session_id IS 'Session it was last registered or synced from, encrypted';

CREATE SEQUENCE public.push_devices_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.push_devices_id_seq OWNED BY public.push_devices.id;

CREATE TABLE public.push_organization_mutes (
    user_id bigint NOT NULL,
    organization_id bigint NOT NULL,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE TABLE public.push_summaries (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    user_id bigint NOT NULL,
    organization_id bigint NOT NULL,
    window_started_at timestamp(0) with time zone NOT NULL,
    window_ends_at timestamp(0) with time zone NOT NULL,
    alert_count integer DEFAULT 0 NOT NULL,
    status character varying(16) DEFAULT 'pending'::character varying NOT NULL,
    attempts smallint DEFAULT '0'::smallint NOT NULL,
    cycle_attempts smallint DEFAULT '0'::smallint NOT NULL,
    devices_total smallint,
    devices_reached smallint,
    sent_at timestamp(0) with time zone,
    diagnostic character varying(255),
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

COMMENT ON COLUMN public.push_summaries.window_started_at IS 'When the first delivery joined it';

COMMENT ON COLUMN public.push_summaries.window_ends_at IS 'window_started_at + 60 s; open while in the future';

COMMENT ON COLUMN public.push_summaries.status IS 'pending, sent, failed or cancelled';

CREATE SEQUENCE public.push_summaries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.push_summaries_id_seq OWNED BY public.push_summaries.id;

CREATE TABLE public.role_has_permissions (
    permission_id bigint NOT NULL,
    role_id bigint NOT NULL
);

CREATE TABLE public.roles (
    id bigint NOT NULL,
    organization_id bigint,
    name character varying(255) NOT NULL,
    guard_name character varying(255) NOT NULL,
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    display_name character varying(255),
    is_default boolean DEFAULT false NOT NULL
);

CREATE SEQUENCE public.roles_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.roles_id_seq OWNED BY public.roles.id;

CREATE TABLE public.sessions (
    id character varying(255) NOT NULL,
    user_id bigint,
    ip_address character varying(45),
    user_agent text,
    payload text NOT NULL,
    last_activity integer NOT NULL
);

CREATE TABLE public.sign_up_settings (
    id bigint NOT NULL,
    open boolean DEFAULT false NOT NULL,
    free_beta boolean DEFAULT true NOT NULL,
    notify_push boolean DEFAULT true NOT NULL,
    notify_email boolean DEFAULT false NOT NULL,
    daily_limit integer DEFAULT 50 NOT NULL,
    revision integer DEFAULT 1 NOT NULL,
    updated_by bigint,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.sign_up_settings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.sign_up_settings_id_seq OWNED BY public.sign_up_settings.id;

CREATE TABLE public.sign_ups (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    name character varying(120) NOT NULL,
    email character varying(255) NOT NULL,
    organization_name character varying(80) NOT NULL,
    password character varying(255),
    state character varying(16) NOT NULL,
    refusal_reason character varying(32),
    token_hash character(64),
    token_expires_at timestamp(0) with time zone,
    sends smallint DEFAULT '0'::smallint NOT NULL,
    last_sent_at timestamp(0) with time zone,
    ip_address inet,
    user_agent character varying(255),
    confirmed_at timestamp(0) with time zone,
    completed_at timestamp(0) with time zone,
    signed_in_at timestamp(0) with time zone,
    user_id bigint,
    organization_id bigint,
    billing_account_id bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.sign_ups_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.sign_ups_id_seq OWNED BY public.sign_ups.id;

CREATE TABLE public.sparkplug_connections (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    group_id character varying(255) NOT NULL,
    host_id character varying(255) NOT NULL,
    username character varying(255) NOT NULL,
    password text NOT NULL,
    status character varying(255) DEFAULT 'provisioning'::character varying NOT NULL,
    diagnostic text,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.sparkplug_connections_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.sparkplug_connections_id_seq OWNED BY public.sparkplug_connections.id;

CREATE TABLE public.sparkplug_gateways (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint NOT NULL,
    sparkplug_connection_id bigint NOT NULL,
    edge_node_id character varying(255) NOT NULL,
    name character varying(255) NOT NULL,
    username character varying(255),
    password text,
    presence character varying(255) DEFAULT 'unseen'::character varying NOT NULL,
    session_id character varying(255),
    last_seen_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone,
    runtime_seen_at timestamp(0) with time zone,
    firmware_selection jsonb
);

CREATE SEQUENCE public.sparkplug_gateways_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.sparkplug_gateways_id_seq OWNED BY public.sparkplug_gateways.id;

CREATE TABLE public.support_ticket_attachments (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    ticket_id bigint NOT NULL,
    message_id bigint NOT NULL,
    name character varying(255) NOT NULL,
    mime character varying(100) NOT NULL,
    size integer NOT NULL,
    path character varying(255) NOT NULL,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.support_ticket_attachments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.support_ticket_attachments_id_seq OWNED BY public.support_ticket_attachments.id;

CREATE TABLE public.support_ticket_email_deliveries (
    id bigint NOT NULL,
    ticket_id bigint NOT NULL,
    user_id bigint NOT NULL,
    action_key character varying(64) NOT NULL,
    audience character varying(10) NOT NULL,
    kind character varying(30) NOT NULL,
    message_id bigint,
    event_id bigint,
    status character varying(12) DEFAULT 'pending'::character varying NOT NULL,
    sent_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.support_ticket_email_deliveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.support_ticket_email_deliveries_id_seq OWNED BY public.support_ticket_email_deliveries.id;

CREATE TABLE public.support_ticket_events (
    id bigint NOT NULL,
    ticket_id bigint NOT NULL,
    actor_id bigint,
    kind character varying(30) NOT NULL,
    "from" json,
    "to" json,
    internal boolean DEFAULT false NOT NULL,
    cause character varying(20),
    message_id bigint,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.support_ticket_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.support_ticket_events_id_seq OWNED BY public.support_ticket_events.id;

CREATE TABLE public.support_ticket_messages (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    ticket_id bigint NOT NULL,
    author_id bigint NOT NULL,
    body text NOT NULL,
    internal boolean DEFAULT false NOT NULL,
    from_team boolean DEFAULT false NOT NULL,
    client_id uuid NOT NULL,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.support_ticket_messages_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.support_ticket_messages_id_seq OWNED BY public.support_ticket_messages.id;

CREATE TABLE public.support_ticket_participants (
    id bigint NOT NULL,
    ticket_id bigint NOT NULL,
    user_id bigint NOT NULL,
    added_by bigint,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.support_ticket_participants_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.support_ticket_participants_id_seq OWNED BY public.support_ticket_participants.id;

CREATE TABLE public.support_ticket_reads (
    ticket_id bigint NOT NULL,
    user_id bigint NOT NULL,
    sequence integer DEFAULT 0 NOT NULL,
    public_sequence integer DEFAULT 0 NOT NULL,
    read_at timestamp(0) with time zone NOT NULL
);

CREATE TABLE public.support_tickets (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    organization_id bigint,
    reporter_id bigint NOT NULL,
    client_id uuid NOT NULL,
    type character varying(20) NOT NULL,
    title character varying(150) NOT NULL,
    status character varying(20) DEFAULT 'new'::character varying NOT NULL,
    priority character varying(10) DEFAULT 'normal'::character varying NOT NULL,
    assignee_id bigint,
    context json,
    revision integer DEFAULT 1 NOT NULL,
    awaiting_team boolean DEFAULT true NOT NULL,
    last_activity_at timestamp(0) with time zone NOT NULL,
    last_public_activity_at timestamp(0) with time zone NOT NULL,
    last_public_actor_id bigint,
    sequence integer DEFAULT 0 NOT NULL,
    public_sequence integer DEFAULT 0 NOT NULL,
    closed_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.support_tickets_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.support_tickets_id_seq OWNED BY public.support_tickets.id;

CREATE TABLE public.telemetry_retention_floors (
    id bigint NOT NULL,
    organization_id bigint NOT NULL,
    days integer NOT NULL,
    until timestamp(0) with time zone NOT NULL,
    reason character varying(64) NOT NULL,
    warned_at timestamp(0) with time zone,
    created_at timestamp(0) with time zone NOT NULL
);

CREATE SEQUENCE public.telemetry_retention_floors_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.telemetry_retention_floors_id_seq OWNED BY public.telemetry_retention_floors.id;

CREATE TABLE public.telemetry_retention_settings (
    id bigint NOT NULL,
    scope_key character varying(255) NOT NULL,
    organization_id bigint,
    days integer,
    revision integer DEFAULT 1 NOT NULL,
    updated_by bigint,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.telemetry_retention_settings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.telemetry_retention_settings_id_seq OWNED BY public.telemetry_retention_settings.id;

CREATE TABLE public.transport_bindings (
    id bigint NOT NULL,
    uuid uuid NOT NULL,
    device_profile_id bigint NOT NULL,
    adapter_key character varying(255) NOT NULL,
    name character varying(255) NOT NULL,
    status character varying(255) DEFAULT 'draft'::character varying NOT NULL,
    adapter_config jsonb,
    compile_status character varying(255) DEFAULT 'pending'::character varying NOT NULL,
    created_at timestamp(0) with time zone,
    updated_at timestamp(0) with time zone
);

CREATE SEQUENCE public.transport_bindings_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.transport_bindings_id_seq OWNED BY public.transport_bindings.id;

CREATE TABLE public.users (
    id bigint NOT NULL,
    name character varying(255) NOT NULL,
    email character varying(255) NOT NULL,
    email_verified_at timestamp(0) without time zone,
    password character varying(255) NOT NULL,
    remember_token character varying(100),
    created_at timestamp(0) without time zone,
    updated_at timestamp(0) without time zone,
    is_super_admin boolean DEFAULT false NOT NULL,
    two_factor_secret text,
    two_factor_recovery_codes text,
    two_factor_confirmed_at timestamp(0) without time zone
);

CREATE SEQUENCE public.users_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE public.users_id_seq OWNED BY public.users.id;

ALTER TABLE ONLY public.activity_log ALTER COLUMN id SET DEFAULT nextval('public.activity_log_id_seq'::regclass);

ALTER TABLE ONLY public.adapter_connections ALTER COLUMN id SET DEFAULT nextval('public.adapter_connections_id_seq'::regclass);

ALTER TABLE ONLY public.agent_activity ALTER COLUMN id SET DEFAULT nextval('public.agent_activity_id_seq'::regclass);

ALTER TABLE ONLY public.agent_connection_stops ALTER COLUMN id SET DEFAULT nextval('public.agent_connection_stops_id_seq'::regclass);

ALTER TABLE ONLY public.agent_connections ALTER COLUMN id SET DEFAULT nextval('public.agent_connections_id_seq'::regclass);

ALTER TABLE ONLY public.agent_proposal_groups ALTER COLUMN id SET DEFAULT nextval('public.agent_proposal_groups_id_seq'::regclass);

ALTER TABLE ONLY public.agent_proposals ALTER COLUMN id SET DEFAULT nextval('public.agent_proposals_id_seq'::regclass);

ALTER TABLE ONLY public.assistant_events ALTER COLUMN id SET DEFAULT nextval('public.assistant_events_id_seq'::regclass);

ALTER TABLE ONLY public.assistant_profile_audits ALTER COLUMN id SET DEFAULT nextval('public.assistant_profile_audits_id_seq'::regclass);

ALTER TABLE ONLY public.assistant_provider_keys ALTER COLUMN id SET DEFAULT nextval('public.assistant_provider_keys_id_seq'::regclass);

ALTER TABLE ONLY public.assistant_settings ALTER COLUMN id SET DEFAULT nextval('public.assistant_settings_id_seq'::regclass);

ALTER TABLE ONLY public.automation_alert_comments ALTER COLUMN id SET DEFAULT nextval('public.automation_alert_comments_id_seq'::regclass);

ALTER TABLE ONLY public.automation_alert_deliveries ALTER COLUMN id SET DEFAULT nextval('public.automation_alert_deliveries_id_seq'::regclass);

ALTER TABLE ONLY public.automation_alert_delivery_attempts ALTER COLUMN id SET DEFAULT nextval('public.automation_alert_delivery_attempts_id_seq'::regclass);

ALTER TABLE ONLY public.automation_alerts ALTER COLUMN id SET DEFAULT nextval('public.automation_alerts_id_seq'::regclass);

ALTER TABLE ONLY public.automation_deployments ALTER COLUMN id SET DEFAULT nextval('public.automation_deployments_id_seq'::regclass);

ALTER TABLE ONLY public.automation_scenario_runs ALTER COLUMN id SET DEFAULT nextval('public.automation_scenario_runs_id_seq'::regclass);

ALTER TABLE ONLY public.automation_scenarios ALTER COLUMN id SET DEFAULT nextval('public.automation_scenarios_id_seq'::regclass);

ALTER TABLE ONLY public.automation_workflow_revisions ALTER COLUMN id SET DEFAULT nextval('public.automation_workflow_revisions_id_seq'::regclass);

ALTER TABLE ONLY public.automation_workflows ALTER COLUMN id SET DEFAULT nextval('public.automation_workflows_id_seq'::regclass);

ALTER TABLE ONLY public.billing_account_assignments ALTER COLUMN id SET DEFAULT nextval('public.billing_account_assignments_id_seq'::regclass);

ALTER TABLE ONLY public.billing_account_credits ALTER COLUMN id SET DEFAULT nextval('public.billing_account_credits_id_seq'::regclass);

ALTER TABLE ONLY public.billing_accounts ALTER COLUMN id SET DEFAULT nextval('public.billing_accounts_id_seq'::regclass);

ALTER TABLE ONLY public.billing_credit_notes ALTER COLUMN id SET DEFAULT nextval('public.billing_credit_notes_id_seq'::regclass);

ALTER TABLE ONLY public.billing_invoice_lines ALTER COLUMN id SET DEFAULT nextval('public.billing_invoice_lines_id_seq'::regclass);

ALTER TABLE ONLY public.billing_invoices ALTER COLUMN id SET DEFAULT nextval('public.billing_invoices_id_seq'::regclass);

ALTER TABLE ONLY public.billing_notices ALTER COLUMN id SET DEFAULT nextval('public.billing_notices_id_seq'::regclass);

ALTER TABLE ONLY public.billing_payments ALTER COLUMN id SET DEFAULT nextval('public.billing_payments_id_seq'::regclass);

ALTER TABLE ONLY public.billing_plan_assignments ALTER COLUMN id SET DEFAULT nextval('public.billing_plan_assignments_id_seq'::regclass);

ALTER TABLE ONLY public.billing_plans ALTER COLUMN id SET DEFAULT nextval('public.billing_plans_id_seq'::regclass);

ALTER TABLE ONLY public.billing_settings ALTER COLUMN id SET DEFAULT nextval('public.billing_settings_id_seq'::regclass);

ALTER TABLE ONLY public.billing_tax_rates ALTER COLUMN id SET DEFAULT nextval('public.billing_tax_rates_id_seq'::regclass);

ALTER TABLE ONLY public.binding_parameter_mappings ALTER COLUMN id SET DEFAULT nextval('public.binding_parameter_mappings_id_seq'::regclass);

ALTER TABLE ONLY public.brand_assets ALTER COLUMN id SET DEFAULT nextval('public.brand_assets_id_seq'::regclass);

ALTER TABLE ONLY public.brands ALTER COLUMN id SET DEFAULT nextval('public.brands_id_seq'::regclass);

ALTER TABLE ONLY public.dashboard_revisions ALTER COLUMN id SET DEFAULT nextval('public.dashboard_revisions_id_seq'::regclass);

ALTER TABLE ONLY public.dashboard_shares ALTER COLUMN id SET DEFAULT nextval('public.dashboard_shares_id_seq'::regclass);

ALTER TABLE ONLY public.dashboards ALTER COLUMN id SET DEFAULT nextval('public.dashboards_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_candidates ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_candidates_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_credentials ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_credentials_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_deliveries ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_deliveries_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_operations ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_operations_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_poll_runs ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_poll_runs_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_proposals ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_proposals_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_revisions ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_revisions_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_tenants ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_tenants_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapter_webhook_secrets ALTER COLUMN id SET DEFAULT nextval('public.device_adapter_webhook_secrets_id_seq'::regclass);

ALTER TABLE ONLY public.device_adapters ALTER COLUMN id SET DEFAULT nextval('public.device_adapters_id_seq'::regclass);

ALTER TABLE ONLY public.device_bulk_onboarding_items ALTER COLUMN id SET DEFAULT nextval('public.device_bulk_onboarding_items_id_seq'::regclass);

ALTER TABLE ONLY public.device_bulk_onboardings ALTER COLUMN id SET DEFAULT nextval('public.device_bulk_onboardings_id_seq'::regclass);

ALTER TABLE ONLY public.device_commands ALTER COLUMN id SET DEFAULT nextval('public.device_commands_id_seq'::regclass);

ALTER TABLE ONLY public.device_configurations ALTER COLUMN id SET DEFAULT nextval('public.device_configurations_id_seq'::regclass);

ALTER TABLE ONLY public.device_discovery_candidates ALTER COLUMN id SET DEFAULT nextval('public.device_discovery_candidates_id_seq'::regclass);

ALTER TABLE ONLY public.device_installations ALTER COLUMN id SET DEFAULT nextval('public.device_installations_id_seq'::regclass);

ALTER TABLE ONLY public.device_links ALTER COLUMN id SET DEFAULT nextval('public.device_links_id_seq'::regclass);

ALTER TABLE ONLY public.device_location_bindings ALTER COLUMN id SET DEFAULT nextval('public.device_location_bindings_id_seq'::regclass);

ALTER TABLE ONLY public.device_move_devices ALTER COLUMN id SET DEFAULT nextval('public.device_move_devices_id_seq'::regclass);

ALTER TABLE ONLY public.device_move_items ALTER COLUMN id SET DEFAULT nextval('public.device_move_items_id_seq'::regclass);

ALTER TABLE ONLY public.device_moves ALTER COLUMN id SET DEFAULT nextval('public.device_moves_id_seq'::regclass);

ALTER TABLE ONLY public.device_onboardings ALTER COLUMN id SET DEFAULT nextval('public.device_onboardings_id_seq'::regclass);

ALTER TABLE ONLY public.device_operations ALTER COLUMN id SET DEFAULT nextval('public.device_operations_id_seq'::regclass);

ALTER TABLE ONLY public.device_outbox ALTER COLUMN id SET DEFAULT nextval('public.device_outbox_id_seq'::regclass);

ALTER TABLE ONLY public.device_profile_artifacts ALTER COLUMN id SET DEFAULT nextval('public.device_profile_artifacts_id_seq'::regclass);

ALTER TABLE ONLY public.device_profile_copies ALTER COLUMN id SET DEFAULT nextval('public.device_profile_copies_id_seq'::regclass);

ALTER TABLE ONLY public.device_profile_migration_items ALTER COLUMN id SET DEFAULT nextval('public.device_profile_migration_items_id_seq'::regclass);

ALTER TABLE ONLY public.device_profile_migrations ALTER COLUMN id SET DEFAULT nextval('public.device_profile_migrations_id_seq'::regclass);

ALTER TABLE ONLY public.device_profiles ALTER COLUMN id SET DEFAULT nextval('public.device_profiles_id_seq'::regclass);

ALTER TABLE ONLY public.devices ALTER COLUMN id SET DEFAULT nextval('public.devices_id_seq'::regclass);

ALTER TABLE ONLY public.entities ALTER COLUMN id SET DEFAULT nextval('public.entities_id_seq'::regclass);

ALTER TABLE ONLY public.entity_changes ALTER COLUMN id SET DEFAULT nextval('public.entity_changes_id_seq'::regclass);

ALTER TABLE ONLY public.entity_memberships ALTER COLUMN id SET DEFAULT nextval('public.entity_memberships_id_seq'::regclass);

ALTER TABLE ONLY public.entity_placements ALTER COLUMN id SET DEFAULT nextval('public.entity_placements_id_seq'::regclass);

ALTER TABLE ONLY public.entity_types ALTER COLUMN id SET DEFAULT nextval('public.entity_types_id_seq'::regclass);

ALTER TABLE ONLY public.failed_jobs ALTER COLUMN id SET DEFAULT nextval('public.failed_jobs_id_seq'::regclass);

ALTER TABLE ONLY public.geofence_activation_batches ALTER COLUMN id SET DEFAULT nextval('public.geofence_activation_batches_id_seq'::regclass);

ALTER TABLE ONLY public.geofence_activation_items ALTER COLUMN id SET DEFAULT nextval('public.geofence_activation_items_id_seq'::regclass);

ALTER TABLE ONLY public.geofence_assignments ALTER COLUMN id SET DEFAULT nextval('public.geofence_assignments_id_seq'::regclass);

ALTER TABLE ONLY public.geofence_events ALTER COLUMN id SET DEFAULT nextval('public.geofence_events_id_seq'::regclass);

ALTER TABLE ONLY public.geofences ALTER COLUMN id SET DEFAULT nextval('public.geofences_id_seq'::regclass);

ALTER TABLE ONLY public.integration_applications ALTER COLUMN id SET DEFAULT nextval('public.integration_applications_id_seq'::regclass);

ALTER TABLE ONLY public.integration_events ALTER COLUMN id SET DEFAULT nextval('public.integration_events_id_seq'::regclass);

ALTER TABLE ONLY public.integration_stream_sessions ALTER COLUMN id SET DEFAULT nextval('public.integration_stream_sessions_id_seq'::regclass);

ALTER TABLE ONLY public.integration_webhook_attempts ALTER COLUMN id SET DEFAULT nextval('public.integration_webhook_attempts_id_seq'::regclass);

ALTER TABLE ONLY public.integration_webhook_deliveries ALTER COLUMN id SET DEFAULT nextval('public.integration_webhook_deliveries_id_seq'::regclass);

ALTER TABLE ONLY public.integration_webhooks ALTER COLUMN id SET DEFAULT nextval('public.integration_webhooks_id_seq'::regclass);

ALTER TABLE ONLY public.jobs ALTER COLUMN id SET DEFAULT nextval('public.jobs_id_seq'::regclass);

ALTER TABLE ONLY public.kept_sign_ins ALTER COLUMN id SET DEFAULT nextval('public.kept_sign_ins_id_seq'::regclass);

ALTER TABLE ONLY public.migrations ALTER COLUMN id SET DEFAULT nextval('public.migrations_id_seq'::regclass);

ALTER TABLE ONLY public.notification_email_deliveries ALTER COLUMN id SET DEFAULT nextval('public.notification_email_deliveries_id_seq'::regclass);

ALTER TABLE ONLY public.notification_events ALTER COLUMN id SET DEFAULT nextval('public.notification_events_id_seq'::regclass);

ALTER TABLE ONLY public.notification_preferences ALTER COLUMN id SET DEFAULT nextval('public.notification_preferences_id_seq'::regclass);

ALTER TABLE ONLY public.organization_invitations ALTER COLUMN id SET DEFAULT nextval('public.organization_invitations_id_seq'::regclass);

ALTER TABLE ONLY public.organization_user ALTER COLUMN id SET DEFAULT nextval('public.organization_user_id_seq'::regclass);

ALTER TABLE ONLY public.organizations ALTER COLUMN id SET DEFAULT nextval('public.organizations_id_seq'::regclass);

ALTER TABLE ONLY public.overrides ALTER COLUMN id SET DEFAULT nextval('public.overrides_id_seq'::regclass);

ALTER TABLE ONLY public.parameter_placements ALTER COLUMN id SET DEFAULT nextval('public.parameter_placements_id_seq'::regclass);

ALTER TABLE ONLY public.passkeys ALTER COLUMN id SET DEFAULT nextval('public.passkeys_id_seq'::regclass);

ALTER TABLE ONLY public.permissions ALTER COLUMN id SET DEFAULT nextval('public.permissions_id_seq'::regclass);

ALTER TABLE ONLY public.personal_access_tokens ALTER COLUMN id SET DEFAULT nextval('public.personal_access_tokens_id_seq'::regclass);

ALTER TABLE ONLY public.platform_roles ALTER COLUMN id SET DEFAULT nextval('public.platform_roles_id_seq'::regclass);

ALTER TABLE ONLY public.portal_addresses ALTER COLUMN id SET DEFAULT nextval('public.portal_addresses_id_seq'::regclass);

ALTER TABLE ONLY public.profile_calculation_inputs ALTER COLUMN id SET DEFAULT nextval('public.profile_calculation_inputs_id_seq'::regclass);

ALTER TABLE ONLY public.profile_calculations ALTER COLUMN id SET DEFAULT nextval('public.profile_calculations_id_seq'::regclass);

ALTER TABLE ONLY public.profile_parameter_groups ALTER COLUMN id SET DEFAULT nextval('public.profile_parameter_groups_id_seq'::regclass);

ALTER TABLE ONLY public.profile_parameters ALTER COLUMN id SET DEFAULT nextval('public.profile_parameters_id_seq'::regclass);

ALTER TABLE ONLY public.push_devices ALTER COLUMN id SET DEFAULT nextval('public.push_devices_id_seq'::regclass);

ALTER TABLE ONLY public.push_summaries ALTER COLUMN id SET DEFAULT nextval('public.push_summaries_id_seq'::regclass);

ALTER TABLE ONLY public.roles ALTER COLUMN id SET DEFAULT nextval('public.roles_id_seq'::regclass);

ALTER TABLE ONLY public.sign_up_settings ALTER COLUMN id SET DEFAULT nextval('public.sign_up_settings_id_seq'::regclass);

ALTER TABLE ONLY public.sign_ups ALTER COLUMN id SET DEFAULT nextval('public.sign_ups_id_seq'::regclass);

ALTER TABLE ONLY public.sparkplug_connections ALTER COLUMN id SET DEFAULT nextval('public.sparkplug_connections_id_seq'::regclass);

ALTER TABLE ONLY public.sparkplug_gateways ALTER COLUMN id SET DEFAULT nextval('public.sparkplug_gateways_id_seq'::regclass);

ALTER TABLE ONLY public.support_ticket_attachments ALTER COLUMN id SET DEFAULT nextval('public.support_ticket_attachments_id_seq'::regclass);

ALTER TABLE ONLY public.support_ticket_email_deliveries ALTER COLUMN id SET DEFAULT nextval('public.support_ticket_email_deliveries_id_seq'::regclass);

ALTER TABLE ONLY public.support_ticket_events ALTER COLUMN id SET DEFAULT nextval('public.support_ticket_events_id_seq'::regclass);

ALTER TABLE ONLY public.support_ticket_messages ALTER COLUMN id SET DEFAULT nextval('public.support_ticket_messages_id_seq'::regclass);

ALTER TABLE ONLY public.support_ticket_participants ALTER COLUMN id SET DEFAULT nextval('public.support_ticket_participants_id_seq'::regclass);

ALTER TABLE ONLY public.support_tickets ALTER COLUMN id SET DEFAULT nextval('public.support_tickets_id_seq'::regclass);

ALTER TABLE ONLY public.telemetry_retention_floors ALTER COLUMN id SET DEFAULT nextval('public.telemetry_retention_floors_id_seq'::regclass);

ALTER TABLE ONLY public.telemetry_retention_settings ALTER COLUMN id SET DEFAULT nextval('public.telemetry_retention_settings_id_seq'::regclass);

ALTER TABLE ONLY public.transport_bindings ALTER COLUMN id SET DEFAULT nextval('public.transport_bindings_id_seq'::regclass);

ALTER TABLE ONLY public.users ALTER COLUMN id SET DEFAULT nextval('public.users_id_seq'::regclass);

INSERT INTO public.api_build (id, implementation, claimed_at) VALUES (1, 'go', now());

INSERT INTO public.billing_number_sequences (name, next) VALUES ('invoice', 1);
INSERT INTO public.billing_number_sequences (name, next) VALUES ('credit_note', 1);

INSERT INTO public.billing_settings (id, legal_name, address, tax_registration_number, invoice_footer, invoice_prefix, credit_note_prefix, revision, updated_by, updated_at) VALUES (1, NULL, NULL, NULL, NULL, 'INV-', 'CN-', 0, NULL, NULL);

INSERT INTO public.migrations (id, migration, batch) VALUES (1, '0001_01_01_000000_create_users_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (2, '0001_01_01_000001_create_cache_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (3, '0001_01_01_000002_create_jobs_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (4, '2026_08_23_061029_create_personal_access_tokens_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (5, '2026_08_23_070000_create_organizations_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (6, '2026_08_23_071000_create_organization_user_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (7, '2026_08_23_183847_create_permission_tables', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (8, '2026_08_23_183900_add_group_column_to_permissions_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (9, '2026_08_23_190000_add_is_super_admin_to_users_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (10, '2026_08_23_191000_add_administration_metadata_to_roles_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (11, '2026_08_23_192000_create_platform_role_tables', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (12, '2026_08_23_193000_create_organization_invitations_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (13, '2026_08_31_010000_create_device_profiles_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (14, '2026_08_31_010100_create_profile_parameter_groups_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (15, '2026_08_31_010200_create_profile_parameters_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (16, '2026_08_31_010300_create_profile_calculations_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (17, '2026_08_31_010400_create_profile_calculation_inputs_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (18, '2026_08_31_010500_create_profile_alarm_templates_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (19, '2026_08_31_010600_create_profile_alarm_template_parameters_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (20, '2026_08_31_010700_create_device_profile_artifacts_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (21, '2026_08_31_010800_create_transport_bindings_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (22, '2026_08_31_010900_create_binding_parameter_mappings_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (23, '2026_08_31_011000_create_device_profile_activation_outbox_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (24, '2026_09_06_000000_create_devices_domain', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (25, '2026_09_06_010000_add_gateway_runtime_heartbeat', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (26, '2026_09_08_000000_add_device_lifecycle_operations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (27, '2026_09_08_010000_create_assistant_tables', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (28, '2026_09_08_053327_create_agent_conversations_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (29, '2026_09_08_200000_add_ingress_conversion_to_profile_parameters', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (30, '2026_09_09_000000_create_dashboards_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (31, '2026_09_09_010000_add_dashboard_editing_settings', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (32, '2026_09_25_000000_create_automation_workflow_drafts', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (33, '2026_09_25_010000_add_workflow_deployments', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (34, '2026_09_25_020000_create_workflow_alerts', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (35, '2026_09_25_030000_add_alert_delivery_recovery', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (36, '2026_09_25_040000_create_integration_applications', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (37, '2026_09_25_050000_create_integration_event_journal', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (38, '2026_09_25_060000_create_integration_webhooks', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (39, '2026_09_26_000000_create_geospatial_domain', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (40, '2026_09_27_000000_create_operation_heartbeats', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (41, '2026_09_27_000100_create_operation_http_buckets', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (42, '2026_09_27_100000_add_dashboard_library', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (43, '2026_09_27_110000_add_alert_assignee', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (44, '2026_09_29_000000_add_dag_automation', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (45, '2026_09_29_000100_add_automation_dispatch_authorization', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (46, '2026_10_03_000000_add_automation_assistant_scope', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (47, '2026_10_04_000000_add_assistant_execution_context', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (48, '2026_10_04_010000_create_automation_scenarios', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (49, '2026_10_04_020000_add_help_run_context', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (50, '2026_10_05_010000_create_notification_center', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (51, '2026_10_07_000000_create_device_onboardings', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (52, '2026_10_07_010000_create_device_adapters', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (53, '2026_10_10_000000_add_organization_permission_ceiling', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (54, '2026_10_10_000000_store_agent_conversation_steps', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (55, '2026_10_10_010000_create_sites_and_device_context', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (56, '2026_10_11_000000_add_dashboard_access', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (57, '2026_10_11_010000_index_runtime_inbox_for_pruning', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (58, '2026_10_13_000001_create_oauth_auth_codes_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (59, '2026_10_13_000002_create_oauth_access_tokens_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (60, '2026_10_13_000003_create_oauth_refresh_tokens_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (61, '2026_10_13_000004_create_oauth_clients_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (62, '2026_10_13_000005_create_oauth_device_codes_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (63, '2026_10_13_000010_create_agent_access', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (64, '2026_10_14_120000_add_super_administrator_invitations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (65, '2026_10_15_162353_create_assistant_settings', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (66, '2026_10_19_000000_create_support_tickets', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (67, '2026_10_23_000000_verify_accounts_that_accepted_invitations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (68, '2026_10_27_000000_add_dashboard_revision_origin', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (69, '2026_10_28_000000_add_http_adapter_sources', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (70, '2026_10_30_000000_create_notifications_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (71, '2026_10_30_010000_add_device_applied_generation', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (72, '2026_10_31_000000_create_billing_accounts', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (73, '2026_10_31_010000_generalise_automation_alerts', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (74, '2026_10_31_120000_create_activity_log', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (75, '2026_11_02_000000_create_device_bulk_onboardings', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (76, '2026_11_03_000000_add_firmware_selection_to_sparkplug_gateways', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (77, '2026_11_07_100000_create_billing_plans', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (78, '2026_11_07_200000_create_billing_usage', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (79, '2026_11_08_000000_add_device_limit_places', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (80, '2026_11_08_000001_add_site_uuids_to_integration_applications', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (81, '2026_11_08_000002_create_integration_stream_sessions', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (82, '2026_11_08_100000_create_data_point_buckets', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (83, '2026_11_08_200000_create_retention_floors', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (84, '2026_11_15_000000_create_billing_invoices', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (85, '2026_11_16_000000_add_billing_payments', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (86, '2026_11_17_000000_close_plans_of_deleted_billing_accounts', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (87, '2026_11_18_000000_key_trial_reminders_by_account', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (88, '2026_11_19_000000_add_card_saved_at_to_billing_accounts', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (89, '2026_11_20_000001_add_device_move_permission', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (90, '2026_11_20_000002_create_device_moves', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (91, '2026_11_20_000003_end_device_installations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (92, '2026_11_20_000004_create_device_profile_copies', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (93, '2026_11_20_000005_archive_dashboards_and_workflows', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (94, '2026_11_20_000006_create_device_move_items', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (95, '2026_11_20_000007_release_device_onboardings', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (96, '2026_11_20_000008_add_turns_on_automations_to_device_moves', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (97, '2026_11_20_000009_drop_device_profile_activation_outbox', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (98, '2026_11_21_000000_create_kept_sign_ins', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (99, '2026_11_22_000000_create_push_devices', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (100, '2026_11_22_000100_add_push_preferences', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (101, '2026_11_22_000200_create_push_organization_mutes', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (102, '2026_11_22_000300_add_push_delivery_columns', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (103, '2026_11_22_000400_create_push_summaries', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (104, '2026_11_23_000100_add_two_factor_columns_to_users', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (105, '2026_11_23_000200_create_passkeys_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (106, '2026_11_23_000300_add_two_step_required_to_organizations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (107, '2026_11_23_000600_seed_reset_two_step_permission', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (108, '2026_11_26_000100_create_sign_ups_tables', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (109, '2026_11_26_000200_halve_dashboard_grid_rows', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (110, '2026_11_27_000100_add_keeps_last_readings_to_device_installations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (111, '2026_11_28_000100_create_brand_assets_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (112, '2026_11_28_000200_create_brands_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (113, '2026_11_28_000300_add_logos_to_organizations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (114, '2026_11_30_000100_create_portal_addresses_table', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (115, '2026_12_02_000100_add_relying_party_id_to_passkeys', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (116, '2026_12_02_000200_add_portal_address_to_kept_sign_ins', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (117, '2026_12_04_000100_add_portal_address_to_push_devices', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (118, '2026_12_05_000100_add_certificate_to_portal_addresses', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (119, '2026_12_06_000100_list_read_devices_on_workflow_alerts', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (120, '2026_12_07_000100_add_allowance_off_since_to_portal_addresses', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (121, '2026_12_08_000100_create_entity_hierarchy', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (122, '2026_12_08_000200_sites_become_entities', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (123, '2026_12_08_000300_create_parameter_placements', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (124, '2026_12_08_000400_create_entity_memberships', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (125, '2026_12_08_000500_rename_site_uuids_to_entity_uuids', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (126, '2026_12_09_000100_add_removed_fixtures_to_adapter_proposals', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (127, '2026_12_10_000100_drop_legacy_sites', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (128, '2026_12_11_000100_create_adapter_connections', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (129, '2026_12_12_000100_add_certificate_notices_to_adapter_connections', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (130, '2026_12_13_000100_add_building_writes', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (131, '2026_12_14_000100_add_reason_and_previous_value_to_device_commands', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (132, '2026_12_15_000100_create_overrides', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (133, '2026_12_16_000100_add_automation_commands_to_buildings', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (134, '2026_12_17_000100_create_partner_connections', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (135, '2026_12_18_000100_create_api_build', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (136, '2026_12_19_000100_drop_profile_alarm_templates', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (137, '2026_12_20_000100_create_device_profile_migrations', 1);
INSERT INTO public.migrations (id, migration, batch) VALUES (138, '2026_12_21_000100_agent_connections_reach', 1);

INSERT INTO public.sign_up_settings (id, open, free_beta, notify_push, notify_email, daily_limit, revision, updated_by, updated_at) VALUES (1, false, true, true, false, 50, 1, NULL, NULL);

SELECT pg_catalog.setval('public.migrations_id_seq', 138, true);

ALTER TABLE ONLY public.activity_log
    ADD CONSTRAINT activity_log_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.adapter_connections
    ADD CONSTRAINT adapter_connections_organization_id_name_unique UNIQUE (organization_id, name);

ALTER TABLE ONLY public.adapter_connections
    ADD CONSTRAINT adapter_connections_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.adapter_connections
    ADD CONSTRAINT adapter_connections_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.agent_activity
    ADD CONSTRAINT agent_activity_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_connection_stops
    ADD CONSTRAINT agent_connection_stops_agent_connection_id_organization_id_uniq UNIQUE (agent_connection_id, organization_id);

ALTER TABLE ONLY public.agent_connection_stops
    ADD CONSTRAINT agent_connection_stops_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_connections
    ADD CONSTRAINT agent_connections_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_connections
    ADD CONSTRAINT agent_connections_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.agent_conversation_messages
    ADD CONSTRAINT agent_conversation_messages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_conversations
    ADD CONSTRAINT agent_conversations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_proposal_groups
    ADD CONSTRAINT agent_proposal_groups_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_proposal_groups
    ADD CONSTRAINT agent_proposal_groups_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.agent_proposals
    ADD CONSTRAINT agent_proposals_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.agent_proposals
    ADD CONSTRAINT agent_proposals_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.automation_alert_deliveries
    ADD CONSTRAINT alert_delivery_unique UNIQUE (automation_alert_id, recipient_id, type, channel);

ALTER TABLE ONLY public.api_build
    ADD CONSTRAINT api_build_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_budgets
    ADD CONSTRAINT assistant_budgets_pkey PRIMARY KEY (day);

ALTER TABLE ONLY public.assistant_conversations
    ADD CONSTRAINT assistant_conversations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_events
    ADD CONSTRAINT assistant_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_profile_audits
    ADD CONSTRAINT assistant_profile_audits_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_profile_audits
    ADD CONSTRAINT assistant_profile_audits_proposal_id_unique UNIQUE (proposal_id);

ALTER TABLE ONLY public.assistant_proposals
    ADD CONSTRAINT assistant_proposals_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_provider_keys
    ADD CONSTRAINT assistant_provider_keys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_provider_keys
    ADD CONSTRAINT assistant_provider_keys_provider_unique UNIQUE (provider);

ALTER TABLE ONLY public.assistant_runs
    ADD CONSTRAINT assistant_runs_conversation_id_request_id_unique UNIQUE (conversation_id, request_id);

ALTER TABLE ONLY public.assistant_runs
    ADD CONSTRAINT assistant_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_settings
    ADD CONSTRAINT assistant_settings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.assistant_settings
    ADD CONSTRAINT assistant_settings_scope_key_unique UNIQUE (scope_key);

ALTER TABLE ONLY public.assistant_sources
    ADD CONSTRAINT assistant_sources_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_actions
    ADD CONSTRAINT automation_actions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_alert_comments
    ADD CONSTRAINT automation_alert_comments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_alert_comments
    ADD CONSTRAINT automation_alert_comments_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.automation_alert_deliveries
    ADD CONSTRAINT automation_alert_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_alert_deliveries
    ADD CONSTRAINT automation_alert_deliveries_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.automation_alert_delivery_attempts
    ADD CONSTRAINT automation_alert_delivery_attempts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_alert_devices
    ADD CONSTRAINT automation_alert_devices_pkey PRIMARY KEY (automation_alert_id, device_id);

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_automation_deployment_id_episode_unique UNIQUE (automation_deployment_id, episode);

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_episode_key_unique UNIQUE (episode_key);

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.automation_command_reconciliations
    ADD CONSTRAINT automation_command_reconciliations_pkey PRIMARY KEY (command_uuid);

ALTER TABLE ONLY public.automation_command_targets
    ADD CONSTRAINT automation_command_targets_pkey PRIMARY KEY (device_id, parameter_uuid);

ALTER TABLE ONLY public.automation_deployments
    ADD CONSTRAINT automation_deployments_automation_workflow_id_generation_unique UNIQUE (automation_workflow_id, generation);

ALTER TABLE ONLY public.automation_deployments
    ADD CONSTRAINT automation_deployments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_deployments
    ADD CONSTRAINT automation_deployments_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.automation_scenario_runs
    ADD CONSTRAINT automation_scenario_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_scenario_runs
    ADD CONSTRAINT automation_scenario_runs_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.automation_scenarios
    ADD CONSTRAINT automation_scenarios_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_scenarios
    ADD CONSTRAINT automation_scenarios_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.automation_settings
    ADD CONSTRAINT automation_settings_pkey PRIMARY KEY (organization_id);

ALTER TABLE ONLY public.automation_transitions
    ADD CONSTRAINT automation_transitions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_workflow_revisions
    ADD CONSTRAINT automation_workflow_revisions_automation_workflow_id_revision_u UNIQUE (automation_workflow_id, revision);

ALTER TABLE ONLY public.automation_workflow_revisions
    ADD CONSTRAINT automation_workflow_revisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_workflows
    ADD CONSTRAINT automation_workflows_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.automation_workflows
    ADD CONSTRAINT automation_workflows_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_account_assignments
    ADD CONSTRAINT billing_account_assignments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_account_credits
    ADD CONSTRAINT billing_account_credits_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_account_owners
    ADD CONSTRAINT billing_account_owners_pkey PRIMARY KEY (billing_account_id, user_id);

ALTER TABLE ONLY public.billing_accounts
    ADD CONSTRAINT billing_accounts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_accounts
    ADD CONSTRAINT billing_accounts_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_allowance_overrides
    ADD CONSTRAINT billing_allowance_overrides_pkey PRIMARY KEY (billing_account_id, kind);

ALTER TABLE ONLY public.billing_credit_notes
    ADD CONSTRAINT billing_credit_notes_number_unique UNIQUE (number);

ALTER TABLE ONLY public.billing_credit_notes
    ADD CONSTRAINT billing_credit_notes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_credit_notes
    ADD CONSTRAINT billing_credit_notes_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_data_point_buckets
    ADD CONSTRAINT billing_data_point_buckets_pkey PRIMARY KEY (organization_uuid, hour);

ALTER TABLE ONLY public.billing_device_peaks
    ADD CONSTRAINT billing_device_peaks_pkey PRIMARY KEY (billing_account_id, month);

ALTER TABLE ONLY public.billing_invoice_lines
    ADD CONSTRAINT billing_invoice_lines_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_invoice_usage
    ADD CONSTRAINT billing_invoice_usage_pkey PRIMARY KEY (invoice_id, organization_uuid, kind);

ALTER TABLE ONLY public.billing_invoices
    ADD CONSTRAINT billing_invoices_billing_account_id_month_unique UNIQUE (billing_account_id, month);

ALTER TABLE ONLY public.billing_invoices
    ADD CONSTRAINT billing_invoices_number_unique UNIQUE (number);

ALTER TABLE ONLY public.billing_invoices
    ADD CONSTRAINT billing_invoices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_invoices
    ADD CONSTRAINT billing_invoices_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_notices
    ADD CONSTRAINT billing_notices_billing_account_id_kind_key_unique UNIQUE (billing_account_id, kind, key);

ALTER TABLE ONLY public.billing_notices
    ADD CONSTRAINT billing_notices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_number_sequences
    ADD CONSTRAINT billing_number_sequences_pkey PRIMARY KEY (name);

ALTER TABLE ONLY public.billing_payments
    ADD CONSTRAINT billing_payments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_payments
    ADD CONSTRAINT billing_payments_provider_reference_unique UNIQUE (provider_reference);

ALTER TABLE ONLY public.billing_payments
    ADD CONSTRAINT billing_payments_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_plan_allowances
    ADD CONSTRAINT billing_plan_allowances_pkey PRIMARY KEY (billing_plan_id, kind);

ALTER TABLE ONLY public.billing_plan_assignments
    ADD CONSTRAINT billing_plan_assignments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_plan_assignments
    ADD CONSTRAINT billing_plan_assignments_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_plan_prices
    ADD CONSTRAINT billing_plan_prices_pkey PRIMARY KEY (billing_plan_id, effective_from);

ALTER TABLE ONLY public.billing_plans
    ADD CONSTRAINT billing_plans_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_plans
    ADD CONSTRAINT billing_plans_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_price_overrides
    ADD CONSTRAINT billing_price_overrides_pkey PRIMARY KEY (billing_account_id, price, effective_from);

ALTER TABLE ONLY public.billing_provider_events
    ADD CONSTRAINT billing_provider_events_pkey PRIMARY KEY (provider_event_id);

ALTER TABLE ONLY public.billing_settings
    ADD CONSTRAINT billing_settings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_tax_rates
    ADD CONSTRAINT billing_tax_rates_name_unique UNIQUE (name);

ALTER TABLE ONLY public.billing_tax_rates
    ADD CONSTRAINT billing_tax_rates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.billing_tax_rates
    ADD CONSTRAINT billing_tax_rates_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.billing_usage
    ADD CONSTRAINT billing_usage_pkey PRIMARY KEY (billing_account_id, kind, month);

ALTER TABLE ONLY public.billing_usage_shares
    ADD CONSTRAINT billing_usage_shares_pkey PRIMARY KEY (billing_account_id, organization_uuid, kind, month);

ALTER TABLE ONLY public.billing_usage_watermarks
    ADD CONSTRAINT billing_usage_watermarks_pkey PRIMARY KEY (source);

ALTER TABLE ONLY public.binding_parameter_mappings
    ADD CONSTRAINT binding_parameter_direction_unique UNIQUE (transport_binding_id, profile_parameter_id, direction);

ALTER TABLE ONLY public.binding_parameter_mappings
    ADD CONSTRAINT binding_parameter_mappings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.binding_parameter_mappings
    ADD CONSTRAINT binding_parameter_mappings_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.brand_assets
    ADD CONSTRAINT brand_assets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.brand_assets
    ADD CONSTRAINT brand_assets_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_billing_account_id_unique UNIQUE (billing_account_id);

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_bulk_onboarding_items
    ADD CONSTRAINT bulk_onboarding_item_source_unique UNIQUE (device_bulk_onboarding_id, source_device_id);

ALTER TABLE ONLY public.cache_locks
    ADD CONSTRAINT cache_locks_pkey PRIMARY KEY (key);

ALTER TABLE ONLY public.cache
    ADD CONSTRAINT cache_pkey PRIMARY KEY (key);

ALTER TABLE ONLY public.dashboard_revisions
    ADD CONSTRAINT dashboard_revisions_dashboard_id_revision_unique UNIQUE (dashboard_id, revision);

ALTER TABLE ONLY public.dashboard_revisions
    ADD CONSTRAINT dashboard_revisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.dashboard_shares
    ADD CONSTRAINT dashboard_shares_dashboard_id_role_id_unique UNIQUE (dashboard_id, role_id);

ALTER TABLE ONLY public.dashboard_shares
    ADD CONSTRAINT dashboard_shares_dashboard_id_user_id_unique UNIQUE (dashboard_id, user_id);

ALTER TABLE ONLY public.dashboard_shares
    ADD CONSTRAINT dashboard_shares_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.dashboard_user
    ADD CONSTRAINT dashboard_user_pkey PRIMARY KEY (dashboard_id, user_id);

ALTER TABLE ONLY public.dashboards
    ADD CONSTRAINT dashboards_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.dashboards
    ADD CONSTRAINT dashboards_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_candidates
    ADD CONSTRAINT device_adapter_candidates_device_adapter_id_source_device_id_un UNIQUE (device_adapter_id, source_device_id);

ALTER TABLE ONLY public.device_adapter_candidates
    ADD CONSTRAINT device_adapter_candidates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_candidates
    ADD CONSTRAINT device_adapter_candidates_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_credentials
    ADD CONSTRAINT device_adapter_credentials_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_credentials
    ADD CONSTRAINT device_adapter_credentials_username_unique UNIQUE (username);

ALTER TABLE ONLY public.device_adapter_credentials
    ADD CONSTRAINT device_adapter_credentials_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_deliveries
    ADD CONSTRAINT device_adapter_deliveries_device_adapter_id_report_id_unique UNIQUE (device_adapter_id, report_id);

ALTER TABLE ONLY public.device_adapter_deliveries
    ADD CONSTRAINT device_adapter_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_deliveries
    ADD CONSTRAINT device_adapter_deliveries_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_operations
    ADD CONSTRAINT device_adapter_operations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_operations
    ADD CONSTRAINT device_adapter_operations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_outcome_counts
    ADD CONSTRAINT device_adapter_outcome_counts_pkey PRIMARY KEY (device_adapter_id, bucket, outcome);

ALTER TABLE ONLY public.device_adapter_poll_runs
    ADD CONSTRAINT device_adapter_poll_runs_device_adapter_id_run_id_unique UNIQUE (device_adapter_id, run_id);

ALTER TABLE ONLY public.device_adapter_poll_runs
    ADD CONSTRAINT device_adapter_poll_runs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_poll_runs
    ADD CONSTRAINT device_adapter_poll_runs_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_proposals
    ADD CONSTRAINT device_adapter_proposals_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_proposals
    ADD CONSTRAINT device_adapter_proposals_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_reports
    ADD CONSTRAINT device_adapter_reports_pkey PRIMARY KEY (report_id);

ALTER TABLE ONLY public.device_adapter_revisions
    ADD CONSTRAINT device_adapter_revisions_device_adapter_id_revision_unique UNIQUE (device_adapter_id, revision);

ALTER TABLE ONLY public.device_adapter_revisions
    ADD CONSTRAINT device_adapter_revisions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_revisions
    ADD CONSTRAINT device_adapter_revisions_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_tenants
    ADD CONSTRAINT device_adapter_tenants_listen_port_unique UNIQUE (listen_port);

ALTER TABLE ONLY public.device_adapter_tenants
    ADD CONSTRAINT device_adapter_tenants_organization_id_unique UNIQUE (organization_id);

ALTER TABLE ONLY public.device_adapter_tenants
    ADD CONSTRAINT device_adapter_tenants_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_tenants
    ADD CONSTRAINT device_adapter_tenants_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapter_webhook_secrets
    ADD CONSTRAINT device_adapter_webhook_secrets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapter_webhook_secrets
    ADD CONSTRAINT device_adapter_webhook_secrets_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_ingest_id_unique UNIQUE (ingest_id);

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_bulk_onboarding_items
    ADD CONSTRAINT device_bulk_onboarding_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_bulk_onboardings
    ADD CONSTRAINT device_bulk_onboardings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_bulk_onboardings
    ADD CONSTRAINT device_bulk_onboardings_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_device_id_idempotency_key_unique UNIQUE (device_id, idempotency_key);

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_outstanding_key_unique UNIQUE (outstanding_key);

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_configurations
    ADD CONSTRAINT device_configurations_device_id_revision_unique UNIQUE (device_id, revision);

ALTER TABLE ONLY public.device_configurations
    ADD CONSTRAINT device_configurations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_configurations
    ADD CONSTRAINT device_configurations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_discovery_candidates
    ADD CONSTRAINT device_discovery_candidates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_discovery_candidates
    ADD CONSTRAINT device_discovery_candidates_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_inbox
    ADD CONSTRAINT device_inbox_pkey PRIMARY KEY (uuid);

ALTER TABLE ONLY public.device_installations
    ADD CONSTRAINT device_installations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_installations
    ADD CONSTRAINT device_installations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_predecessor_device_id_unique UNIQUE (predecessor_device_id);

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_successor_device_id_unique UNIQUE (successor_device_id);

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_location_bindings
    ADD CONSTRAINT device_location_bindings_organization_id_device_id_unique UNIQUE (organization_id, device_id);

ALTER TABLE ONLY public.device_location_bindings
    ADD CONSTRAINT device_location_bindings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_location_bindings
    ADD CONSTRAINT device_location_bindings_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_move_devices
    ADD CONSTRAINT device_move_devices_outstanding_key_unique UNIQUE (outstanding_key);

ALTER TABLE ONLY public.device_move_devices
    ADD CONSTRAINT device_move_devices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_move_items
    ADD CONSTRAINT device_move_items_device_move_id_kind_source_item_id_unique UNIQUE (device_move_id, kind, source_item_id);

ALTER TABLE ONLY public.device_move_items
    ADD CONSTRAINT device_move_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_moves
    ADD CONSTRAINT device_moves_operation_uuid_unique UNIQUE (operation_uuid);

ALTER TABLE ONLY public.device_moves
    ADD CONSTRAINT device_moves_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_moves
    ADD CONSTRAINT device_moves_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_onboardings
    ADD CONSTRAINT device_onboardings_device_id_unique UNIQUE (device_id);

ALTER TABLE ONLY public.device_onboardings
    ADD CONSTRAINT device_onboardings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_onboardings
    ADD CONSTRAINT device_onboardings_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_operations
    ADD CONSTRAINT device_operations_device_id_generation_unique UNIQUE (device_id, generation);

ALTER TABLE ONLY public.device_operations
    ADD CONSTRAINT device_operations_outstanding_key_unique UNIQUE (outstanding_key);

ALTER TABLE ONLY public.device_operations
    ADD CONSTRAINT device_operations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_operations
    ADD CONSTRAINT device_operations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_outbox
    ADD CONSTRAINT device_outbox_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_outbox
    ADD CONSTRAINT device_outbox_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_profile_artifacts
    ADD CONSTRAINT device_profile_artifacts_device_profile_id_definition_hash_uniq UNIQUE (device_profile_id, definition_hash);

ALTER TABLE ONLY public.device_profile_artifacts
    ADD CONSTRAINT device_profile_artifacts_device_profile_id_revision_unique UNIQUE (device_profile_id, revision);

ALTER TABLE ONLY public.device_profile_artifacts
    ADD CONSTRAINT device_profile_artifacts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_profile_artifacts
    ADD CONSTRAINT device_profile_artifacts_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_profile_copies
    ADD CONSTRAINT device_profile_copies_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_profile_copies
    ADD CONSTRAINT device_profile_copies_source_artifact_id_target_organization_id UNIQUE (source_artifact_id, target_organization_id);

ALTER TABLE ONLY public.device_profile_migration_items
    ADD CONSTRAINT device_profile_migration_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_profile_migrations
    ADD CONSTRAINT device_profile_migrations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_profile_migrations
    ADD CONSTRAINT device_profile_migrations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_profiles
    ADD CONSTRAINT device_profiles_organization_id_code_unique UNIQUE (organization_id, code);

ALTER TABLE ONLY public.device_profiles
    ADD CONSTRAINT device_profiles_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.device_profiles
    ADD CONSTRAINT device_profiles_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_organization_id_code_unique UNIQUE (organization_id, code);

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_reserved_source_uuid_unique UNIQUE (reserved_source_uuid);

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_discovery_candidates
    ADD CONSTRAINT discovered_source_unique UNIQUE (sparkplug_gateway_id, source_device_id);

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.entity_closure
    ADD CONSTRAINT entity_closure_pkey PRIMARY KEY (ancestor_id, descendant_id);

ALTER TABLE ONLY public.entity_memberships
    ADD CONSTRAINT entity_memberships_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.entity_placements
    ADD CONSTRAINT entity_placements_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.entity_placements
    ADD CONSTRAINT entity_placements_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.entity_types
    ADD CONSTRAINT entity_types_organization_id_key_unique UNIQUE (organization_id, key);

ALTER TABLE ONLY public.entity_types
    ADD CONSTRAINT entity_types_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.entity_types
    ADD CONSTRAINT entity_types_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.failed_jobs
    ADD CONSTRAINT failed_jobs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.failed_jobs
    ADD CONSTRAINT failed_jobs_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.geofence_activation_batches
    ADD CONSTRAINT geofence_activation_batches_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.geofence_activation_batches
    ADD CONSTRAINT geofence_activation_batches_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.geofence_activation_items
    ADD CONSTRAINT geofence_activation_item_unique UNIQUE (geofence_activation_batch_id, geofence_assignment_id);

ALTER TABLE ONLY public.geofence_activation_items
    ADD CONSTRAINT geofence_activation_items_operation_uuid_unique UNIQUE (operation_uuid);

ALTER TABLE ONLY public.geofence_activation_items
    ADD CONSTRAINT geofence_activation_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.geofence_assignments
    ADD CONSTRAINT geofence_assignments_geofence_id_device_location_binding_id_uni UNIQUE (geofence_id, device_location_binding_id);

ALTER TABLE ONLY public.geofence_assignments
    ADD CONSTRAINT geofence_assignments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.geofence_assignments
    ADD CONSTRAINT geofence_assignments_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.geofence_events
    ADD CONSTRAINT geofence_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.geofence_events
    ADD CONSTRAINT geofence_events_transition_id_unique UNIQUE (transition_id);

ALTER TABLE ONLY public.geofence_events
    ADD CONSTRAINT geofence_events_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.geofences
    ADD CONSTRAINT geofences_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.geofences
    ADD CONSTRAINT geofences_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.integration_applications
    ADD CONSTRAINT integration_applications_oauth_client_id_unique UNIQUE (oauth_client_id);

ALTER TABLE ONLY public.integration_applications
    ADD CONSTRAINT integration_applications_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.integration_applications
    ADD CONSTRAINT integration_applications_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.integration_events
    ADD CONSTRAINT integration_events_organization_id_sequence_unique UNIQUE (organization_id, sequence);

ALTER TABLE ONLY public.integration_events
    ADD CONSTRAINT integration_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.integration_events
    ADD CONSTRAINT integration_events_resource_uuid_type_unique UNIQUE (resource_uuid, type);

ALTER TABLE ONLY public.integration_events
    ADD CONSTRAINT integration_events_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.integration_stream_sessions
    ADD CONSTRAINT integration_stream_sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.integration_streams
    ADD CONSTRAINT integration_streams_pkey PRIMARY KEY (organization_id);

ALTER TABLE ONLY public.integration_webhook_attempts
    ADD CONSTRAINT integration_webhook_attempts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.integration_webhook_deliveries
    ADD CONSTRAINT integration_webhook_deliveries_integration_webhook_id_integrati UNIQUE (integration_webhook_id, integration_event_id);

ALTER TABLE ONLY public.integration_webhook_deliveries
    ADD CONSTRAINT integration_webhook_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.integration_webhook_deliveries
    ADD CONSTRAINT integration_webhook_deliveries_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.integration_webhooks
    ADD CONSTRAINT integration_webhooks_integration_application_id_unique UNIQUE (integration_application_id);

ALTER TABLE ONLY public.integration_webhooks
    ADD CONSTRAINT integration_webhooks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.integration_webhooks
    ADD CONSTRAINT integration_webhooks_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.job_batches
    ADD CONSTRAINT job_batches_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.jobs
    ADD CONSTRAINT jobs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.kept_sign_ins
    ADD CONSTRAINT kept_sign_ins_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.kept_sign_ins
    ADD CONSTRAINT kept_sign_ins_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.migrations
    ADD CONSTRAINT migrations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.model_has_permissions
    ADD CONSTRAINT model_has_permissions_pkey PRIMARY KEY (organization_id, permission_id, model_id, model_type);

ALTER TABLE ONLY public.model_has_roles
    ADD CONSTRAINT model_has_roles_pkey PRIMARY KEY (organization_id, role_id, model_id, model_type);

ALTER TABLE ONLY public.notification_email_deliveries
    ADD CONSTRAINT notification_email_deliveries_notification_event_id_user_id_uni UNIQUE (notification_event_id, user_id);

ALTER TABLE ONLY public.notification_email_deliveries
    ADD CONSTRAINT notification_email_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.notification_events
    ADD CONSTRAINT notification_events_event_key_unique UNIQUE (event_key);

ALTER TABLE ONLY public.notification_events
    ADD CONSTRAINT notification_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.notification_events
    ADD CONSTRAINT notification_events_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.notification_preferences
    ADD CONSTRAINT notification_preferences_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.notification_preferences
    ADD CONSTRAINT notification_preferences_user_id_unique UNIQUE (user_id);

ALTER TABLE ONLY public.notifications
    ADD CONSTRAINT notifications_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.oauth_access_tokens
    ADD CONSTRAINT oauth_access_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.oauth_auth_codes
    ADD CONSTRAINT oauth_auth_codes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.oauth_clients
    ADD CONSTRAINT oauth_clients_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.oauth_device_codes
    ADD CONSTRAINT oauth_device_codes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.oauth_device_codes
    ADD CONSTRAINT oauth_device_codes_user_code_unique UNIQUE (user_code);

ALTER TABLE ONLY public.oauth_refresh_tokens
    ADD CONSTRAINT oauth_refresh_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.operation_heartbeats
    ADD CONSTRAINT operation_heartbeats_pkey PRIMARY KEY (name);

ALTER TABLE ONLY public.operation_http_buckets
    ADD CONSTRAINT operation_http_buckets_pkey PRIMARY KEY (minute, status_class);

ALTER TABLE ONLY public.organization_invitations
    ADD CONSTRAINT organization_invitations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.organization_invitations
    ADD CONSTRAINT organization_invitations_token_hash_unique UNIQUE (token_hash);

ALTER TABLE ONLY public.organization_invitations
    ADD CONSTRAINT organization_invitations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.organization_permission
    ADD CONSTRAINT organization_permission_pkey PRIMARY KEY (organization_id, permission_id);

ALTER TABLE ONLY public.organization_user
    ADD CONSTRAINT organization_user_organization_id_user_id_unique UNIQUE (organization_id, user_id);

ALTER TABLE ONLY public.organization_user
    ADD CONSTRAINT organization_user_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.organizations
    ADD CONSTRAINT organizations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.organizations
    ADD CONSTRAINT organizations_slug_unique UNIQUE (slug);

ALTER TABLE ONLY public.organizations
    ADD CONSTRAINT organizations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.overrides
    ADD CONSTRAINT overrides_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.overrides
    ADD CONSTRAINT overrides_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.parameter_placements
    ADD CONSTRAINT parameter_placements_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.parameter_placements
    ADD CONSTRAINT parameter_placements_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.passkeys
    ADD CONSTRAINT passkeys_credential_id_unique UNIQUE (credential_id);

ALTER TABLE ONLY public.passkeys
    ADD CONSTRAINT passkeys_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.password_reset_tokens
    ADD CONSTRAINT password_reset_tokens_pkey PRIMARY KEY (email);

ALTER TABLE ONLY public.permissions
    ADD CONSTRAINT permissions_name_guard_name_unique UNIQUE (name, guard_name);

ALTER TABLE ONLY public.permissions
    ADD CONSTRAINT permissions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.personal_access_tokens
    ADD CONSTRAINT personal_access_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.personal_access_tokens
    ADD CONSTRAINT personal_access_tokens_token_unique UNIQUE (token);

ALTER TABLE ONLY public.platform_role_permission
    ADD CONSTRAINT platform_role_permission_pkey PRIMARY KEY (platform_role_id, permission_id);

ALTER TABLE ONLY public.platform_role_user
    ADD CONSTRAINT platform_role_user_pkey PRIMARY KEY (platform_role_id, user_id);

ALTER TABLE ONLY public.platform_roles
    ADD CONSTRAINT platform_roles_key_unique UNIQUE (key);

ALTER TABLE ONLY public.platform_roles
    ADD CONSTRAINT platform_roles_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.portal_addresses
    ADD CONSTRAINT portal_addresses_host_unique UNIQUE (host);

ALTER TABLE ONLY public.portal_addresses
    ADD CONSTRAINT portal_addresses_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.portal_addresses
    ADD CONSTRAINT portal_addresses_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.profile_calculation_inputs
    ADD CONSTRAINT profile_calculation_inputs_alias_unique UNIQUE (profile_calculation_id, alias);

ALTER TABLE ONLY public.profile_calculation_inputs
    ADD CONSTRAINT profile_calculation_inputs_parameter_unique UNIQUE (profile_calculation_id, profile_parameter_id);

ALTER TABLE ONLY public.profile_calculation_inputs
    ADD CONSTRAINT profile_calculation_inputs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.profile_calculations
    ADD CONSTRAINT profile_calculations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.profile_calculations
    ADD CONSTRAINT profile_calculations_target_profile_parameter_id_unique UNIQUE (target_profile_parameter_id);

ALTER TABLE ONLY public.profile_calculations
    ADD CONSTRAINT profile_calculations_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.device_profile_migration_items
    ADD CONSTRAINT profile_migration_item_device_unique UNIQUE (device_profile_migration_id, device_id);

ALTER TABLE ONLY public.profile_parameter_groups
    ADD CONSTRAINT profile_parameter_groups_device_profile_id_code_unique UNIQUE (device_profile_id, code);

ALTER TABLE ONLY public.profile_parameter_groups
    ADD CONSTRAINT profile_parameter_groups_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.profile_parameter_groups
    ADD CONSTRAINT profile_parameter_groups_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.profile_parameters
    ADD CONSTRAINT profile_parameters_device_profile_id_key_unique UNIQUE (device_profile_id, key);

ALTER TABLE ONLY public.profile_parameters
    ADD CONSTRAINT profile_parameters_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.profile_parameters
    ADD CONSTRAINT profile_parameters_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.push_devices
    ADD CONSTRAINT push_devices_endpoint_hash_unique UNIQUE (endpoint_hash);

ALTER TABLE ONLY public.push_devices
    ADD CONSTRAINT push_devices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.push_devices
    ADD CONSTRAINT push_devices_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.push_organization_mutes
    ADD CONSTRAINT push_organization_mutes_pkey PRIMARY KEY (user_id, organization_id);

ALTER TABLE ONLY public.push_summaries
    ADD CONSTRAINT push_summaries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.push_summaries
    ADD CONSTRAINT push_summaries_user_id_organization_id_window_started_at_unique UNIQUE (user_id, organization_id, window_started_at);

ALTER TABLE ONLY public.push_summaries
    ADD CONSTRAINT push_summaries_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.role_has_permissions
    ADD CONSTRAINT role_has_permissions_pkey PRIMARY KEY (permission_id, role_id);

ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_organization_id_name_guard_name_unique UNIQUE (organization_id, name, guard_name);

ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.sign_up_settings
    ADD CONSTRAINT sign_up_settings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.sign_ups
    ADD CONSTRAINT sign_ups_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.sign_ups
    ADD CONSTRAINT sign_ups_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.sparkplug_connections
    ADD CONSTRAINT sparkplug_connections_group_id_unique UNIQUE (group_id);

ALTER TABLE ONLY public.sparkplug_connections
    ADD CONSTRAINT sparkplug_connections_host_id_unique UNIQUE (host_id);

ALTER TABLE ONLY public.sparkplug_connections
    ADD CONSTRAINT sparkplug_connections_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.sparkplug_connections
    ADD CONSTRAINT sparkplug_connections_username_unique UNIQUE (username);

ALTER TABLE ONLY public.sparkplug_connections
    ADD CONSTRAINT sparkplug_connections_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.sparkplug_gateways
    ADD CONSTRAINT sparkplug_gateways_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.sparkplug_gateways
    ADD CONSTRAINT sparkplug_gateways_sparkplug_connection_id_edge_node_id_unique UNIQUE (sparkplug_connection_id, edge_node_id);

ALTER TABLE ONLY public.sparkplug_gateways
    ADD CONSTRAINT sparkplug_gateways_username_unique UNIQUE (username);

ALTER TABLE ONLY public.sparkplug_gateways
    ADD CONSTRAINT sparkplug_gateways_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.support_ticket_attachments
    ADD CONSTRAINT support_ticket_attachments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.support_ticket_attachments
    ADD CONSTRAINT support_ticket_attachments_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.support_ticket_email_deliveries
    ADD CONSTRAINT support_ticket_email_deliveries_action_key_user_id_unique UNIQUE (action_key, user_id);

ALTER TABLE ONLY public.support_ticket_email_deliveries
    ADD CONSTRAINT support_ticket_email_deliveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.support_ticket_events
    ADD CONSTRAINT support_ticket_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.support_ticket_messages
    ADD CONSTRAINT support_ticket_messages_author_id_client_id_unique UNIQUE (author_id, client_id);

ALTER TABLE ONLY public.support_ticket_messages
    ADD CONSTRAINT support_ticket_messages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.support_ticket_messages
    ADD CONSTRAINT support_ticket_messages_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.support_ticket_participants
    ADD CONSTRAINT support_ticket_participants_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.support_ticket_participants
    ADD CONSTRAINT support_ticket_participants_ticket_id_user_id_unique UNIQUE (ticket_id, user_id);

ALTER TABLE ONLY public.support_ticket_reads
    ADD CONSTRAINT support_ticket_reads_pkey PRIMARY KEY (ticket_id, user_id);

ALTER TABLE ONLY public.support_tickets
    ADD CONSTRAINT support_tickets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.support_tickets
    ADD CONSTRAINT support_tickets_reporter_id_client_id_unique UNIQUE (reporter_id, client_id);

ALTER TABLE ONLY public.support_tickets
    ADD CONSTRAINT support_tickets_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.telemetry_retention_floors
    ADD CONSTRAINT telemetry_retention_floors_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.telemetry_retention_settings
    ADD CONSTRAINT telemetry_retention_settings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.telemetry_retention_settings
    ADD CONSTRAINT telemetry_retention_settings_scope_key_unique UNIQUE (scope_key);

ALTER TABLE ONLY public.transport_bindings
    ADD CONSTRAINT transport_bindings_device_profile_id_name_unique UNIQUE (device_profile_id, name);

ALTER TABLE ONLY public.transport_bindings
    ADD CONSTRAINT transport_bindings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.transport_bindings
    ADD CONSTRAINT transport_bindings_uuid_unique UNIQUE (uuid);

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_email_unique UNIQUE (email);

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);

CREATE INDEX activity_log_causer_id_id_index ON public.activity_log USING btree (causer_id, id);

CREATE INDEX activity_log_event_id_index ON public.activity_log USING btree (event, id);

CREATE INDEX activity_log_log_name_index ON public.activity_log USING btree (log_name);

CREATE INDEX activity_log_organization_id_id_index ON public.activity_log USING btree (organization_id, id);

CREATE INDEX activity_log_subject_uuid_created_at_index ON public.activity_log USING btree (subject_uuid, created_at);

CREATE INDEX agent_activity_agent_connection_id_created_at_index ON public.agent_activity USING btree (agent_connection_id, created_at);

CREATE INDEX agent_activity_organization_id_created_at_index ON public.agent_activity USING btree (organization_id, created_at);

CREATE UNIQUE INDEX agent_connections_active_client ON public.agent_connections USING btree (user_id, oauth_client_id) WHERE (revoked_at IS NULL);

CREATE INDEX agent_connections_organization_id_revoked_at_index ON public.agent_connections USING btree (organization_id, revoked_at);

CREATE INDEX agent_connections_wide ON public.agent_connections USING btree (user_id) WHERE ((revoked_at IS NULL) AND ((reach)::text <> 'organization'::text));

CREATE INDEX agent_conversation_messages_conversation_id_index ON public.agent_conversation_messages USING btree (conversation_id);

CREATE INDEX agent_proposals_agent_proposal_group_id_status_index ON public.agent_proposals USING btree (agent_proposal_group_id, status);

CREATE INDEX assistant_conversations_organization_id_user_id_updated_at_inde ON public.assistant_conversations USING btree (organization_id, user_id, updated_at);

CREATE INDEX assistant_conversations_scope_index ON public.assistant_conversations USING btree (scope);

CREATE INDEX assistant_events_conversation_id_id_index ON public.assistant_events USING btree (conversation_id, id);

CREATE INDEX assistant_runs_status_created_at_index ON public.assistant_runs USING btree (status, created_at);

CREATE INDEX automation_actions_status_index ON public.automation_actions USING btree (status);

CREATE INDEX automation_alert_deliveries_push_summary_id_index ON public.automation_alert_deliveries USING btree (push_summary_id);

CREATE INDEX automation_alert_devices_device_id_automation_alert_id_index ON public.automation_alert_devices USING btree (device_id, automation_alert_id);

CREATE INDEX automation_alerts_organization_id_id_index ON public.automation_alerts USING btree (organization_id, id);

CREATE INDEX automation_workflows_organization_id_id_index ON public.automation_workflows USING btree (organization_id, id);

CREATE INDEX billing_account_assignments_billing_account_id_started_at_index ON public.billing_account_assignments USING btree (billing_account_id, started_at);

CREATE UNIQUE INDEX billing_account_assignments_open ON public.billing_account_assignments USING btree (organization_uuid) WHERE (ended_at IS NULL);

CREATE INDEX billing_account_assignments_organization_uuid_started_at_index ON public.billing_account_assignments USING btree (organization_uuid, started_at);

CREATE INDEX billing_account_credits_billing_account_id_index ON public.billing_account_credits USING btree (billing_account_id);

CREATE INDEX billing_account_owners_user_id_index ON public.billing_account_owners USING btree (user_id);

CREATE INDEX billing_accounts_stripe_id_index ON public.billing_accounts USING btree (stripe_id);

CREATE INDEX billing_data_point_buckets_hour_index ON public.billing_data_point_buckets USING btree (hour);

CREATE INDEX billing_invoice_lines_invoice_id_position_index ON public.billing_invoice_lines USING btree (invoice_id, "position");

CREATE INDEX billing_invoices_payment_status_index ON public.billing_invoices USING btree (payment_status);

CREATE INDEX billing_invoices_status_month_index ON public.billing_invoices USING btree (status, month);

CREATE INDEX billing_notices_sent_at_index ON public.billing_notices USING btree (sent_at);

CREATE UNIQUE INDEX billing_overage_key ON public.billing_overage USING btree (billing_account_id, kind, month, plan_assignment_id) NULLS NOT DISTINCT;

CREATE INDEX billing_overage_plan_assignment_id_index ON public.billing_overage USING btree (plan_assignment_id);

CREATE INDEX billing_payments_invoice_id_status_index ON public.billing_payments USING btree (invoice_id, status);

CREATE INDEX billing_plan_assignments_billing_account_id_started_at_index ON public.billing_plan_assignments USING btree (billing_account_id, started_at);

CREATE INDEX billing_plan_assignments_billing_plan_id_index ON public.billing_plan_assignments USING btree (billing_plan_id);

CREATE UNIQUE INDEX billing_plan_assignments_open ON public.billing_plan_assignments USING btree (billing_account_id) WHERE (ended_at IS NULL);

CREATE UNIQUE INDEX billing_plans_name_unique ON public.billing_plans USING btree (lower((name)::text));

CREATE INDEX billing_provider_events_received_at_index ON public.billing_provider_events USING btree (received_at);

CREATE INDEX billing_usage_month_kind_index ON public.billing_usage USING btree (month, kind);

CREATE INDEX billing_usage_shares_organization_id_kind_month_index ON public.billing_usage_shares USING btree (organization_id, kind, month);

CREATE INDEX brand_assets_replaced_at_index ON public.brand_assets USING btree (replaced_at);

CREATE INDEX cache_expiration_index ON public.cache USING btree (expiration);

CREATE INDEX cache_locks_expiration_index ON public.cache_locks USING btree (expiration);

CREATE INDEX causer ON public.activity_log USING btree (causer_type, causer_id);

CREATE INDEX conversation_index ON public.agent_conversation_messages USING btree (conversation_id, participant_type, participant_id, updated_at);

CREATE INDEX device_adapter_deliveries_device_adapter_id_kind_received_at_in ON public.device_adapter_deliveries USING btree (device_adapter_id, kind, received_at);

CREATE INDEX device_adapter_poll_runs_device_adapter_id_started_at_index ON public.device_adapter_poll_runs USING btree (device_adapter_id, started_at);

CREATE INDEX device_adapter_webhook_secrets_device_adapter_id_revoked_at_ind ON public.device_adapter_webhook_secrets USING btree (device_adapter_id, revoked_at);

CREATE INDEX device_bulk_onboardings_organization_id_created_at_index ON public.device_bulk_onboardings USING btree (organization_id, created_at);

CREATE INDEX device_inbox_received_at_index ON public.device_inbox USING btree (received_at);

CREATE INDEX device_installations_device_adapter_candidate_id_index ON public.device_installations USING btree (device_adapter_candidate_id);

CREATE UNIQUE INDEX device_installations_open_candidate_unique ON public.device_installations USING btree (device_adapter_candidate_id) WHERE (ended_at IS NULL);

CREATE INDEX device_move_devices_stop_operation_uuid_index ON public.device_move_devices USING btree (stop_operation_uuid);

CREATE INDEX device_move_devices_successor_device_id_index ON public.device_move_devices USING btree (successor_device_id);

CREATE INDEX device_moves_source_organization_id_status_index ON public.device_moves USING btree (source_organization_id, status);

CREATE INDEX device_moves_target_organization_id_status_index ON public.device_moves USING btree (target_organization_id, status);

CREATE INDEX device_onboardings_sparkplug_gateway_id_source_device_id_index ON public.device_onboardings USING btree (sparkplug_gateway_id, source_device_id);

CREATE INDEX device_outbox_published_at_leased_until_index ON public.device_outbox USING btree (published_at, leased_until);

CREATE INDEX device_profile_artifacts_device_profile_id_status_index ON public.device_profile_artifacts USING btree (device_profile_id, status);

CREATE INDEX device_profile_copies_source_profile_id_target_organization_id_ ON public.device_profile_copies USING btree (source_profile_id, target_organization_id);

CREATE INDEX device_profile_migration_items_operation_uuid_index ON public.device_profile_migration_items USING btree (operation_uuid);

CREATE UNIQUE INDEX device_profile_migrations_one_open ON public.device_profile_migrations USING btree (device_profile_id) WHERE ((status)::text = ANY ((ARRAY['queued'::character varying, 'running'::character varying])::text[]));

CREATE INDEX device_profile_migrations_organization_id_created_at_index ON public.device_profile_migrations USING btree (organization_id, created_at);

CREATE INDEX device_profiles_category_index ON public.device_profiles USING btree (category);

CREATE INDEX device_profiles_organization_id_index ON public.device_profiles USING btree (organization_id);

CREATE UNIQUE INDEX device_profiles_platform_code_unique ON public.device_profiles USING btree (code) WHERE (organization_id IS NULL);

CREATE INDEX device_profiles_status_index ON public.device_profiles USING btree (status);

CREATE INDEX devices_limit_places ON public.devices USING btree (organization_id) WHERE (limit_place_at IS NOT NULL);

CREATE INDEX devices_organization_id_entity_id_index ON public.devices USING btree (organization_id, entity_id);

CREATE INDEX entities_name_trgm ON public.entities USING gin (lower((name)::text) public.gin_trgm_ops);

CREATE INDEX entities_organization_id_parent_id_index ON public.entities USING btree (organization_id, parent_id);

CREATE INDEX entities_path_trgm ON public.entities USING gin (lower(path) public.gin_trgm_ops);

CREATE UNIQUE INDEX entities_sibling_path_name ON public.entities USING btree (organization_id, COALESCE(parent_id, (0)::bigint), lower((path_name)::text)) WHERE (archived_at IS NULL);

CREATE INDEX entity_changes_entity_id_changed_at_index ON public.entity_changes USING btree (entity_id, changed_at);

CREATE INDEX entity_closure_descendant_id_depth_index ON public.entity_closure USING btree (descendant_id, depth);

CREATE UNIQUE INDEX entity_memberships_current ON public.entity_memberships USING btree (member_id, group_type_id) WHERE (ended_at IS NULL);

CREATE INDEX entity_memberships_group_id_ended_at_index ON public.entity_memberships USING btree (group_id, ended_at);

CREATE INDEX entity_memberships_member_id_ended_at_index ON public.entity_memberships USING btree (member_id, ended_at);

CREATE UNIQUE INDEX entity_placements_current ON public.entity_placements USING btree (device_id) WHERE (ended_at IS NULL);

CREATE INDEX entity_placements_current_entity ON public.entity_placements USING btree (entity_id) WHERE (ended_at IS NULL);

CREATE INDEX entity_placements_device_id_ended_at_index ON public.entity_placements USING btree (device_id, ended_at);

CREATE UNIQUE INDEX entity_types_name_unique ON public.entity_types USING btree (organization_id, lower((name)::text));

CREATE INDEX failed_jobs_connection_queue_failed_at_index ON public.failed_jobs USING btree (connection, queue, failed_at);

CREATE INDEX geofence_events_organization_id_occurred_at_index ON public.geofence_events USING btree (organization_id, occurred_at);

CREATE INDEX geofences_organization_id_name_index ON public.geofences USING btree (organization_id, name);

CREATE INDEX integration_events_organization_id_device_uuid_sequence_index ON public.integration_events USING btree (organization_id, device_uuid, sequence);

CREATE INDEX integration_stream_sessions_organization_id_closed_at_last_seen ON public.integration_stream_sessions USING btree (organization_id, closed_at, last_seen_at);

CREATE INDEX jobs_queue_index ON public.jobs USING btree (queue);

CREATE INDEX kept_sign_ins_expires_at_index ON public.kept_sign_ins USING btree (expires_at);

CREATE INDEX kept_sign_ins_user_id_index ON public.kept_sign_ins USING btree (user_id);

CREATE INDEX model_has_permissions_model_id_model_type_index ON public.model_has_permissions USING btree (model_id, model_type);

CREATE INDEX model_has_permissions_team_foreign_key_index ON public.model_has_permissions USING btree (organization_id);

CREATE INDEX model_has_roles_model_id_model_type_index ON public.model_has_roles USING btree (model_id, model_type);

CREATE INDEX model_has_roles_team_foreign_key_index ON public.model_has_roles USING btree (organization_id);

CREATE INDEX notification_events_incident_key_index ON public.notification_events USING btree (incident_key);

CREATE INDEX notification_events_organization_id_occurred_at_index ON public.notification_events USING btree (organization_id, occurred_at);

CREATE INDEX notification_events_source_active_severity_index ON public.notification_events USING btree (source, active, severity);

CREATE INDEX notifications_alert_inbox ON public.notifications USING btree (notifiable_id, ((data ->> 'organization_uuid'::text)), id DESC) WHERE ((type)::text = 'alert'::text);

CREATE INDEX notifications_alert_unread ON public.notifications USING btree (notifiable_id, ((data ->> 'organization_uuid'::text)), id DESC) WHERE (((type)::text = 'alert'::text) AND (read_at IS NULL));

CREATE INDEX notifications_notifiable_type_notifiable_id_index ON public.notifications USING btree (notifiable_type, notifiable_id);

CREATE INDEX notifications_type_created_at_index ON public.notifications USING btree (type, created_at);

CREATE INDEX oauth_access_tokens_user_id_index ON public.oauth_access_tokens USING btree (user_id);

CREATE INDEX oauth_auth_codes_user_id_index ON public.oauth_auth_codes USING btree (user_id);

CREATE INDEX oauth_clients_owner_type_owner_id_index ON public.oauth_clients USING btree (owner_type, owner_id);

CREATE INDEX oauth_device_codes_client_id_index ON public.oauth_device_codes USING btree (client_id);

CREATE INDEX oauth_device_codes_user_id_index ON public.oauth_device_codes USING btree (user_id);

CREATE INDEX oauth_refresh_tokens_access_token_id_index ON public.oauth_refresh_tokens USING btree (access_token_id);

CREATE UNIQUE INDEX onboarding_source_unique ON public.device_onboardings USING btree (sparkplug_gateway_id, source_device_id) WHERE (released_at IS NULL);

CREATE INDEX organization_invitations_organization_id_email_index ON public.organization_invitations USING btree (organization_id, email);

CREATE INDEX organizations_billing_account_id_index ON public.organizations USING btree (billing_account_id);

CREATE UNIQUE INDEX overrides_open_unique ON public.overrides USING btree (device_id, parameter_uuid) WHERE (released_at IS NULL);

CREATE INDEX overrides_organization_id_released_at_index ON public.overrides USING btree (organization_id, released_at);

CREATE INDEX overrides_released_at_release_at_index ON public.overrides USING btree (released_at, release_at);

CREATE UNIQUE INDEX parameter_placements_current ON public.parameter_placements USING btree (device_id, parameter_uuid) WHERE (ended_at IS NULL);

CREATE INDEX parameter_placements_current_entity ON public.parameter_placements USING btree (entity_id) WHERE (ended_at IS NULL);

CREATE INDEX parameter_placements_device_id_ended_at_index ON public.parameter_placements USING btree (device_id, ended_at);

CREATE INDEX participant_index ON public.agent_conversation_messages USING btree (participant_type, participant_id, agent);

CREATE INDEX participant_updated_at_index ON public.agent_conversations USING btree (participant_type, participant_id, updated_at);

CREATE INDEX passkeys_relying_party_id_index ON public.passkeys USING btree (relying_party_id);

CREATE INDEX passkeys_user_id_index ON public.passkeys USING btree (user_id);

CREATE INDEX permissions_group_index ON public.permissions USING btree ("group");

CREATE INDEX personal_access_tokens_expires_at_index ON public.personal_access_tokens USING btree (expires_at);

CREATE INDEX personal_access_tokens_tokenable_type_tokenable_id_index ON public.personal_access_tokens USING btree (tokenable_type, tokenable_id);

CREATE UNIQUE INDEX portal_addresses_one_live_per_kind ON public.portal_addresses USING btree (billing_account_id, kind) WHERE ((state)::text <> ALL ((ARRAY['released'::character varying, 'lapsed'::character varying])::text[]));

CREATE INDEX profile_parameters_device_profile_id_sort_order_index ON public.profile_parameters USING btree (device_profile_id, sort_order);

CREATE INDEX push_devices_user_id_index ON public.push_devices USING btree (user_id);

CREATE INDEX roles_team_foreign_key_index ON public.roles USING btree (organization_id);

CREATE INDEX sessions_last_activity_index ON public.sessions USING btree (last_activity);

CREATE INDEX sessions_user_id_index ON public.sessions USING btree (user_id);

CREATE INDEX sign_ups_state_created_at_index ON public.sign_ups USING btree (state, created_at);

CREATE UNIQUE INDEX sign_ups_token_hash_unique ON public.sign_ups USING btree (token_hash) WHERE (token_hash IS NOT NULL);

CREATE UNIQUE INDEX sign_ups_waiting_email_unique ON public.sign_ups USING btree (email) WHERE ((state)::text = 'waiting'::text);

CREATE INDEX subject ON public.activity_log USING btree (subject_type, subject_id);

CREATE INDEX support_ticket_attachments_message_id_index ON public.support_ticket_attachments USING btree (message_id);

CREATE INDEX support_ticket_attachments_ticket_id_index ON public.support_ticket_attachments USING btree (ticket_id);

CREATE INDEX support_ticket_email_deliveries_ticket_id_index ON public.support_ticket_email_deliveries USING btree (ticket_id);

CREATE INDEX support_ticket_events_ticket_id_id_index ON public.support_ticket_events USING btree (ticket_id, id);

CREATE INDEX support_ticket_messages_ticket_id_id_index ON public.support_ticket_messages USING btree (ticket_id, id);

CREATE INDEX support_ticket_participants_user_id_index ON public.support_ticket_participants USING btree (user_id);

CREATE INDEX support_ticket_reads_user_id_index ON public.support_ticket_reads USING btree (user_id);

CREATE INDEX support_tickets_assignee_id_index ON public.support_tickets USING btree (assignee_id);

CREATE INDEX support_tickets_organization_id_last_activity_at_index ON public.support_tickets USING btree (organization_id, last_activity_at);

CREATE INDEX support_tickets_status_awaiting_team_last_activity_at_index ON public.support_tickets USING btree (status, awaiting_team, last_activity_at);

CREATE INDEX telemetry_retention_floors_organization_id_until_index ON public.telemetry_retention_floors USING btree (organization_id, until);

CREATE INDEX transport_bindings_device_profile_id_adapter_key_index ON public.transport_bindings USING btree (device_profile_id, adapter_key);

ALTER TABLE ONLY public.activity_log
    ADD CONSTRAINT activity_log_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.adapter_connections
    ADD CONSTRAINT adapter_connections_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.adapter_connections
    ADD CONSTRAINT adapter_connections_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.adapter_connections
    ADD CONSTRAINT adapter_connections_unencrypted_confirmed_by_foreign FOREIGN KEY (unencrypted_confirmed_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.adapter_connections
    ADD CONSTRAINT adapter_connections_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.agent_activity
    ADD CONSTRAINT agent_activity_agent_connection_id_foreign FOREIGN KEY (agent_connection_id) REFERENCES public.agent_connections(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_activity
    ADD CONSTRAINT agent_activity_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_activity
    ADD CONSTRAINT agent_activity_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_connection_stops
    ADD CONSTRAINT agent_connection_stops_agent_connection_id_foreign FOREIGN KEY (agent_connection_id) REFERENCES public.agent_connections(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_connection_stops
    ADD CONSTRAINT agent_connection_stops_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_connection_stops
    ADD CONSTRAINT agent_connection_stops_stopped_by_user_id_foreign FOREIGN KEY (stopped_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.agent_connections
    ADD CONSTRAINT agent_connections_integration_application_id_foreign FOREIGN KEY (integration_application_id) REFERENCES public.integration_applications(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_connections
    ADD CONSTRAINT agent_connections_oauth_client_id_foreign FOREIGN KEY (oauth_client_id) REFERENCES public.oauth_clients(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.agent_connections
    ADD CONSTRAINT agent_connections_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_connections
    ADD CONSTRAINT agent_connections_revoked_by_user_id_foreign FOREIGN KEY (revoked_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.agent_connections
    ADD CONSTRAINT agent_connections_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_proposal_groups
    ADD CONSTRAINT agent_proposal_groups_agent_connection_id_foreign FOREIGN KEY (agent_connection_id) REFERENCES public.agent_connections(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.agent_proposal_groups
    ADD CONSTRAINT agent_proposal_groups_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_proposal_groups
    ADD CONSTRAINT agent_proposal_groups_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_proposals
    ADD CONSTRAINT agent_proposals_agent_proposal_group_id_foreign FOREIGN KEY (agent_proposal_group_id) REFERENCES public.agent_proposal_groups(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.agent_proposals
    ADD CONSTRAINT agent_proposals_applied_by_user_id_foreign FOREIGN KEY (applied_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_conversations
    ADD CONSTRAINT assistant_conversations_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_conversations
    ADD CONSTRAINT assistant_conversations_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_conversations
    ADD CONSTRAINT assistant_conversations_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_conversations
    ADD CONSTRAINT assistant_conversations_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_conversations
    ADD CONSTRAINT assistant_conversations_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_events
    ADD CONSTRAINT assistant_events_conversation_id_foreign FOREIGN KEY (conversation_id) REFERENCES public.assistant_conversations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_events
    ADD CONSTRAINT assistant_events_run_id_foreign FOREIGN KEY (run_id) REFERENCES public.assistant_runs(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_profile_audits
    ADD CONSTRAINT assistant_profile_audits_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_profile_audits
    ADD CONSTRAINT assistant_profile_audits_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_profile_audits
    ADD CONSTRAINT assistant_profile_audits_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_proposals
    ADD CONSTRAINT assistant_proposals_conversation_id_foreign FOREIGN KEY (conversation_id) REFERENCES public.assistant_conversations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_proposals
    ADD CONSTRAINT assistant_proposals_run_id_foreign FOREIGN KEY (run_id) REFERENCES public.assistant_runs(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_provider_keys
    ADD CONSTRAINT assistant_provider_keys_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_runs
    ADD CONSTRAINT assistant_runs_conversation_id_foreign FOREIGN KEY (conversation_id) REFERENCES public.assistant_conversations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.assistant_settings
    ADD CONSTRAINT assistant_settings_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.assistant_sources
    ADD CONSTRAINT assistant_sources_conversation_id_foreign FOREIGN KEY (conversation_id) REFERENCES public.assistant_conversations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.automation_actions
    ADD CONSTRAINT automation_actions_automation_deployment_id_foreign FOREIGN KEY (automation_deployment_id) REFERENCES public.automation_deployments(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_actions
    ADD CONSTRAINT automation_actions_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alert_comments
    ADD CONSTRAINT automation_alert_comments_automation_alert_id_foreign FOREIGN KEY (automation_alert_id) REFERENCES public.automation_alerts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alert_comments
    ADD CONSTRAINT automation_alert_comments_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alert_deliveries
    ADD CONSTRAINT automation_alert_deliveries_automation_alert_id_foreign FOREIGN KEY (automation_alert_id) REFERENCES public.automation_alerts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alert_deliveries
    ADD CONSTRAINT automation_alert_deliveries_push_summary_id_foreign FOREIGN KEY (push_summary_id) REFERENCES public.push_summaries(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.automation_alert_deliveries
    ADD CONSTRAINT automation_alert_deliveries_recipient_id_foreign FOREIGN KEY (recipient_id) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alert_delivery_attempts
    ADD CONSTRAINT automation_alert_delivery_attempts_automation_alert_delivery_id FOREIGN KEY (automation_alert_delivery_id) REFERENCES public.automation_alert_deliveries(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alert_devices
    ADD CONSTRAINT automation_alert_devices_automation_alert_id_foreign FOREIGN KEY (automation_alert_id) REFERENCES public.automation_alerts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alert_devices
    ADD CONSTRAINT automation_alert_devices_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_acknowledged_by_foreign FOREIGN KEY (acknowledged_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_assigned_to_foreign FOREIGN KEY (assigned_to) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_automation_deployment_id_foreign FOREIGN KEY (automation_deployment_id) REFERENCES public.automation_deployments(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_subject_adapter_id_foreign FOREIGN KEY (subject_adapter_id) REFERENCES public.device_adapters(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_subject_device_id_foreign FOREIGN KEY (subject_device_id) REFERENCES public.devices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_alerts
    ADD CONSTRAINT automation_alerts_subject_gateway_id_foreign FOREIGN KEY (subject_gateway_id) REFERENCES public.sparkplug_gateways(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_command_reconciliations
    ADD CONSTRAINT automation_command_reconciliations_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_command_targets
    ADD CONSTRAINT automation_command_targets_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_deployments
    ADD CONSTRAINT automation_deployments_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_deployments
    ADD CONSTRAINT automation_deployments_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_scenario_runs
    ADD CONSTRAINT automation_scenario_runs_automation_scenario_id_foreign FOREIGN KEY (automation_scenario_id) REFERENCES public.automation_scenarios(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.automation_scenario_runs
    ADD CONSTRAINT automation_scenario_runs_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.automation_scenarios
    ADD CONSTRAINT automation_scenarios_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.automation_scenarios
    ADD CONSTRAINT automation_scenarios_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.automation_settings
    ADD CONSTRAINT automation_settings_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.automation_transitions
    ADD CONSTRAINT automation_transitions_automation_deployment_id_foreign FOREIGN KEY (automation_deployment_id) REFERENCES public.automation_deployments(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_workflow_revisions
    ADD CONSTRAINT automation_workflow_revisions_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_workflow_revisions
    ADD CONSTRAINT automation_workflow_revisions_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_workflows
    ADD CONSTRAINT automation_workflows_archived_by_foreign FOREIGN KEY (archived_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.automation_workflows
    ADD CONSTRAINT automation_workflows_archived_by_move_id_foreign FOREIGN KEY (archived_by_move_id) REFERENCES public.device_moves(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.automation_workflows
    ADD CONSTRAINT automation_workflows_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.automation_workflows
    ADD CONSTRAINT automation_workflows_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_account_assignments
    ADD CONSTRAINT billing_account_assignments_assigned_by_foreign FOREIGN KEY (assigned_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_account_assignments
    ADD CONSTRAINT billing_account_assignments_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_account_assignments
    ADD CONSTRAINT billing_account_assignments_ended_by_foreign FOREIGN KEY (ended_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_account_assignments
    ADD CONSTRAINT billing_account_assignments_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_account_credits
    ADD CONSTRAINT billing_account_credits_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_account_credits
    ADD CONSTRAINT billing_account_credits_credit_note_id_foreign FOREIGN KEY (credit_note_id) REFERENCES public.billing_credit_notes(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_account_credits
    ADD CONSTRAINT billing_account_credits_invoice_id_foreign FOREIGN KEY (invoice_id) REFERENCES public.billing_invoices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_account_owners
    ADD CONSTRAINT billing_account_owners_added_by_foreign FOREIGN KEY (added_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_account_owners
    ADD CONSTRAINT billing_account_owners_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_account_owners
    ADD CONSTRAINT billing_account_owners_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_accounts
    ADD CONSTRAINT billing_accounts_billing_tax_rate_id_foreign FOREIGN KEY (billing_tax_rate_id) REFERENCES public.billing_tax_rates(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_allowance_overrides
    ADD CONSTRAINT billing_allowance_overrides_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_allowance_overrides
    ADD CONSTRAINT billing_allowance_overrides_set_by_foreign FOREIGN KEY (set_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_credit_notes
    ADD CONSTRAINT billing_credit_notes_invoice_id_foreign FOREIGN KEY (invoice_id) REFERENCES public.billing_invoices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_credit_notes
    ADD CONSTRAINT billing_credit_notes_issued_by_foreign FOREIGN KEY (issued_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_data_point_buckets
    ADD CONSTRAINT billing_data_point_buckets_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_device_peaks
    ADD CONSTRAINT billing_device_peaks_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_invoice_lines
    ADD CONSTRAINT billing_invoice_lines_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_invoice_lines
    ADD CONSTRAINT billing_invoice_lines_invoice_id_foreign FOREIGN KEY (invoice_id) REFERENCES public.billing_invoices(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_invoice_lines
    ADD CONSTRAINT billing_invoice_lines_plan_assignment_id_foreign FOREIGN KEY (plan_assignment_id) REFERENCES public.billing_plan_assignments(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_invoice_usage
    ADD CONSTRAINT billing_invoice_usage_invoice_id_foreign FOREIGN KEY (invoice_id) REFERENCES public.billing_invoices(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_invoices
    ADD CONSTRAINT billing_invoices_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_invoices
    ADD CONSTRAINT billing_invoices_drafted_by_foreign FOREIGN KEY (drafted_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_invoices
    ADD CONSTRAINT billing_invoices_issued_by_foreign FOREIGN KEY (issued_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_notices
    ADD CONSTRAINT billing_notices_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_overage
    ADD CONSTRAINT billing_overage_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_overage
    ADD CONSTRAINT billing_overage_plan_assignment_id_foreign FOREIGN KEY (plan_assignment_id) REFERENCES public.billing_plan_assignments(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_payments
    ADD CONSTRAINT billing_payments_invoice_id_foreign FOREIGN KEY (invoice_id) REFERENCES public.billing_invoices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_payments
    ADD CONSTRAINT billing_payments_recorded_by_foreign FOREIGN KEY (recorded_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_plan_allowances
    ADD CONSTRAINT billing_plan_allowances_billing_plan_id_foreign FOREIGN KEY (billing_plan_id) REFERENCES public.billing_plans(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_plan_assignments
    ADD CONSTRAINT billing_plan_assignments_assigned_by_foreign FOREIGN KEY (assigned_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_plan_assignments
    ADD CONSTRAINT billing_plan_assignments_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_plan_assignments
    ADD CONSTRAINT billing_plan_assignments_billing_plan_id_foreign FOREIGN KEY (billing_plan_id) REFERENCES public.billing_plans(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.billing_plan_assignments
    ADD CONSTRAINT billing_plan_assignments_ended_by_foreign FOREIGN KEY (ended_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_plan_prices
    ADD CONSTRAINT billing_plan_prices_billing_plan_id_foreign FOREIGN KEY (billing_plan_id) REFERENCES public.billing_plans(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_plan_prices
    ADD CONSTRAINT billing_plan_prices_set_by_foreign FOREIGN KEY (set_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_price_overrides
    ADD CONSTRAINT billing_price_overrides_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_price_overrides
    ADD CONSTRAINT billing_price_overrides_set_by_foreign FOREIGN KEY (set_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_settings
    ADD CONSTRAINT billing_settings_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.billing_usage
    ADD CONSTRAINT billing_usage_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_usage_shares
    ADD CONSTRAINT billing_usage_shares_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.billing_usage_shares
    ADD CONSTRAINT billing_usage_shares_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.binding_parameter_mappings
    ADD CONSTRAINT binding_parameter_mappings_profile_parameter_id_foreign FOREIGN KEY (profile_parameter_id) REFERENCES public.profile_parameters(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.binding_parameter_mappings
    ADD CONSTRAINT binding_parameter_mappings_transport_binding_id_foreign FOREIGN KEY (transport_binding_id) REFERENCES public.transport_bindings(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.brand_assets
    ADD CONSTRAINT brand_assets_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.brand_assets
    ADD CONSTRAINT brand_assets_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.brand_assets
    ADD CONSTRAINT brand_assets_uploaded_by_foreign FOREIGN KEY (uploaded_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_icon_asset_id_foreign FOREIGN KEY (icon_asset_id) REFERENCES public.brand_assets(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_logo_asset_id_foreign FOREIGN KEY (logo_asset_id) REFERENCES public.brand_assets(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_logo_dark_asset_id_foreign FOREIGN KEY (logo_dark_asset_id) REFERENCES public.brand_assets(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.brands
    ADD CONSTRAINT brands_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.dashboard_revisions
    ADD CONSTRAINT dashboard_revisions_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.dashboard_revisions
    ADD CONSTRAINT dashboard_revisions_dashboard_id_foreign FOREIGN KEY (dashboard_id) REFERENCES public.dashboards(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.dashboard_shares
    ADD CONSTRAINT dashboard_shares_dashboard_id_foreign FOREIGN KEY (dashboard_id) REFERENCES public.dashboards(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.dashboard_shares
    ADD CONSTRAINT dashboard_shares_role_id_foreign FOREIGN KEY (role_id) REFERENCES public.roles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.dashboard_shares
    ADD CONSTRAINT dashboard_shares_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.dashboard_user
    ADD CONSTRAINT dashboard_user_dashboard_id_foreign FOREIGN KEY (dashboard_id) REFERENCES public.dashboards(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.dashboard_user
    ADD CONSTRAINT dashboard_user_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.dashboards
    ADD CONSTRAINT dashboards_archived_by_foreign FOREIGN KEY (archived_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.dashboards
    ADD CONSTRAINT dashboards_archived_by_move_id_foreign FOREIGN KEY (archived_by_move_id) REFERENCES public.device_moves(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.dashboards
    ADD CONSTRAINT dashboards_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.dashboards
    ADD CONSTRAINT dashboards_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.dashboards
    ADD CONSTRAINT dashboards_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_adapter_candidates
    ADD CONSTRAINT device_adapter_candidates_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_candidates
    ADD CONSTRAINT device_adapter_candidates_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_credentials
    ADD CONSTRAINT device_adapter_credentials_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_adapter_credentials
    ADD CONSTRAINT device_adapter_credentials_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_credentials
    ADD CONSTRAINT device_adapter_credentials_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_deliveries
    ADD CONSTRAINT device_adapter_deliveries_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_deliveries
    ADD CONSTRAINT device_adapter_deliveries_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_operations
    ADD CONSTRAINT device_adapter_operations_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_adapter_operations
    ADD CONSTRAINT device_adapter_operations_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_operations
    ADD CONSTRAINT device_adapter_operations_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_outcome_counts
    ADD CONSTRAINT device_adapter_outcome_counts_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_outcome_counts
    ADD CONSTRAINT device_adapter_outcome_counts_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_poll_runs
    ADD CONSTRAINT device_adapter_poll_runs_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_poll_runs
    ADD CONSTRAINT device_adapter_poll_runs_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_proposals
    ADD CONSTRAINT device_adapter_proposals_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_proposals
    ADD CONSTRAINT device_adapter_proposals_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_proposals
    ADD CONSTRAINT device_adapter_proposals_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_adapter_revisions
    ADD CONSTRAINT device_adapter_revisions_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_adapter_revisions
    ADD CONSTRAINT device_adapter_revisions_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_tenants
    ADD CONSTRAINT device_adapter_tenants_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_webhook_secrets
    ADD CONSTRAINT device_adapter_webhook_secrets_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_adapter_webhook_secrets
    ADD CONSTRAINT device_adapter_webhook_secrets_device_adapter_id_foreign FOREIGN KEY (device_adapter_id) REFERENCES public.device_adapters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapter_webhook_secrets
    ADD CONSTRAINT device_adapter_webhook_secrets_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_adapter_connection_id_foreign FOREIGN KEY (adapter_connection_id) REFERENCES public.adapter_connections(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_device_profile_artifact_id_foreign FOREIGN KEY (device_profile_artifact_id) REFERENCES public.device_profile_artifacts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_adapters
    ADD CONSTRAINT device_adapters_sparkplug_gateway_id_foreign FOREIGN KEY (sparkplug_gateway_id) REFERENCES public.sparkplug_gateways(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_bulk_onboarding_items
    ADD CONSTRAINT device_bulk_onboarding_items_device_bulk_onboarding_id_foreign FOREIGN KEY (device_bulk_onboarding_id) REFERENCES public.device_bulk_onboardings(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_bulk_onboarding_items
    ADD CONSTRAINT device_bulk_onboarding_items_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_bulk_onboarding_items
    ADD CONSTRAINT device_bulk_onboarding_items_discovery_candidate_id_foreign FOREIGN KEY (discovery_candidate_id) REFERENCES public.device_discovery_candidates(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_bulk_onboardings
    ADD CONSTRAINT device_bulk_onboardings_device_profile_artifact_id_foreign FOREIGN KEY (device_profile_artifact_id) REFERENCES public.device_profile_artifacts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_bulk_onboardings
    ADD CONSTRAINT device_bulk_onboardings_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_bulk_onboardings
    ADD CONSTRAINT device_bulk_onboardings_sparkplug_gateway_id_foreign FOREIGN KEY (sparkplug_gateway_id) REFERENCES public.sparkplug_gateways(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_device_configuration_id_foreign FOREIGN KEY (device_configuration_id) REFERENCES public.device_configurations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_commands
    ADD CONSTRAINT device_commands_integration_application_id_foreign FOREIGN KEY (integration_application_id) REFERENCES public.integration_applications(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_configurations
    ADD CONSTRAINT device_configurations_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_configurations
    ADD CONSTRAINT device_configurations_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_configurations
    ADD CONSTRAINT device_configurations_device_profile_artifact_id_foreign FOREIGN KEY (device_profile_artifact_id) REFERENCES public.device_profile_artifacts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_discovery_candidates
    ADD CONSTRAINT device_discovery_candidates_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_discovery_candidates
    ADD CONSTRAINT device_discovery_candidates_sparkplug_gateway_id_foreign FOREIGN KEY (sparkplug_gateway_id) REFERENCES public.sparkplug_gateways(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_installations
    ADD CONSTRAINT device_installations_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_installations
    ADD CONSTRAINT device_installations_device_adapter_candidate_id_foreign FOREIGN KEY (device_adapter_candidate_id) REFERENCES public.device_adapter_candidates(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_installations
    ADD CONSTRAINT device_installations_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_installations
    ADD CONSTRAINT device_installations_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_device_move_id_foreign FOREIGN KEY (device_move_id) REFERENCES public.device_moves(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_history_stopped_by_foreign FOREIGN KEY (history_stopped_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_predecessor_device_id_foreign FOREIGN KEY (predecessor_device_id) REFERENCES public.devices(id);

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_source_organization_id_foreign FOREIGN KEY (source_organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_successor_device_id_foreign FOREIGN KEY (successor_device_id) REFERENCES public.devices(id);

ALTER TABLE ONLY public.device_links
    ADD CONSTRAINT device_links_target_organization_id_foreign FOREIGN KEY (target_organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_location_bindings
    ADD CONSTRAINT device_location_bindings_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_location_bindings
    ADD CONSTRAINT device_location_bindings_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_location_bindings
    ADD CONSTRAINT device_location_bindings_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_move_devices
    ADD CONSTRAINT device_move_devices_device_move_id_foreign FOREIGN KEY (device_move_id) REFERENCES public.device_moves(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_move_devices
    ADD CONSTRAINT device_move_devices_predecessor_device_id_foreign FOREIGN KEY (predecessor_device_id) REFERENCES public.devices(id);

ALTER TABLE ONLY public.device_move_devices
    ADD CONSTRAINT device_move_devices_successor_device_id_foreign FOREIGN KEY (successor_device_id) REFERENCES public.devices(id);

ALTER TABLE ONLY public.device_move_devices
    ADD CONSTRAINT device_move_devices_target_entity_id_foreign FOREIGN KEY (target_entity_id) REFERENCES public.entities(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_move_items
    ADD CONSTRAINT device_move_items_device_move_id_foreign FOREIGN KEY (device_move_id) REFERENCES public.device_moves(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_moves
    ADD CONSTRAINT device_moves_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id);

ALTER TABLE ONLY public.device_moves
    ADD CONSTRAINT device_moves_mover_id_foreign FOREIGN KEY (mover_id) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_moves
    ADD CONSTRAINT device_moves_source_organization_id_foreign FOREIGN KEY (source_organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_moves
    ADD CONSTRAINT device_moves_target_organization_id_foreign FOREIGN KEY (target_organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_onboardings
    ADD CONSTRAINT device_onboardings_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_onboardings
    ADD CONSTRAINT device_onboardings_device_profile_artifact_id_foreign FOREIGN KEY (device_profile_artifact_id) REFERENCES public.device_profile_artifacts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_onboardings
    ADD CONSTRAINT device_onboardings_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_onboardings
    ADD CONSTRAINT device_onboardings_sparkplug_gateway_id_foreign FOREIGN KEY (sparkplug_gateway_id) REFERENCES public.sparkplug_gateways(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_operations
    ADD CONSTRAINT device_operations_actor_id_foreign FOREIGN KEY (actor_id) REFERENCES public.users(id);

ALTER TABLE ONLY public.device_operations
    ADD CONSTRAINT device_operations_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id);

ALTER TABLE ONLY public.device_profile_artifacts
    ADD CONSTRAINT device_profile_artifacts_compiled_by_foreign FOREIGN KEY (compiled_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_profile_artifacts
    ADD CONSTRAINT device_profile_artifacts_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_profile_copies
    ADD CONSTRAINT device_profile_copies_source_artifact_id_foreign FOREIGN KEY (source_artifact_id) REFERENCES public.device_profile_artifacts(id);

ALTER TABLE ONLY public.device_profile_copies
    ADD CONSTRAINT device_profile_copies_source_profile_id_foreign FOREIGN KEY (source_profile_id) REFERENCES public.device_profiles(id);

ALTER TABLE ONLY public.device_profile_copies
    ADD CONSTRAINT device_profile_copies_target_artifact_id_foreign FOREIGN KEY (target_artifact_id) REFERENCES public.device_profile_artifacts(id);

ALTER TABLE ONLY public.device_profile_copies
    ADD CONSTRAINT device_profile_copies_target_organization_id_foreign FOREIGN KEY (target_organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_profile_copies
    ADD CONSTRAINT device_profile_copies_target_profile_id_foreign FOREIGN KEY (target_profile_id) REFERENCES public.device_profiles(id);

ALTER TABLE ONLY public.device_profile_migration_items
    ADD CONSTRAINT device_profile_migration_items_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_profile_migration_items
    ADD CONSTRAINT device_profile_migration_items_device_profile_migration_id_fore FOREIGN KEY (device_profile_migration_id) REFERENCES public.device_profile_migrations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_profile_migrations
    ADD CONSTRAINT device_profile_migrations_device_profile_artifact_id_foreign FOREIGN KEY (device_profile_artifact_id) REFERENCES public.device_profile_artifacts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.device_profile_migrations
    ADD CONSTRAINT device_profile_migrations_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_profile_migrations
    ADD CONSTRAINT device_profile_migrations_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.device_profiles
    ADD CONSTRAINT device_profiles_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_profiles
    ADD CONSTRAINT device_profiles_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.device_profiles
    ADD CONSTRAINT device_profiles_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_device_discovery_candidate_id_foreign FOREIGN KEY (device_discovery_candidate_id) REFERENCES public.device_discovery_candidates(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_entity_id_foreign FOREIGN KEY (entity_id) REFERENCES public.entities(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_site_id_foreign FOREIGN KEY (site_id) REFERENCES public.entities(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.devices
    ADD CONSTRAINT devices_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_archived_by_foreign FOREIGN KEY (archived_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_entity_type_id_foreign FOREIGN KEY (entity_type_id) REFERENCES public.entity_types(id);

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_parent_id_foreign FOREIGN KEY (parent_id) REFERENCES public.entities(id);

ALTER TABLE ONLY public.entities
    ADD CONSTRAINT entities_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_entity_id_foreign FOREIGN KEY (entity_id) REFERENCES public.entities(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_new_parent_id_foreign FOREIGN KEY (new_parent_id) REFERENCES public.entities(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_new_type_id_foreign FOREIGN KEY (new_type_id) REFERENCES public.entity_types(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_old_parent_id_foreign FOREIGN KEY (old_parent_id) REFERENCES public.entities(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_old_type_id_foreign FOREIGN KEY (old_type_id) REFERENCES public.entity_types(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_changes
    ADD CONSTRAINT entity_changes_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_closure
    ADD CONSTRAINT entity_closure_ancestor_id_foreign FOREIGN KEY (ancestor_id) REFERENCES public.entities(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_closure
    ADD CONSTRAINT entity_closure_descendant_id_foreign FOREIGN KEY (descendant_id) REFERENCES public.entities(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_memberships
    ADD CONSTRAINT entity_memberships_ended_by_foreign FOREIGN KEY (ended_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_memberships
    ADD CONSTRAINT entity_memberships_group_id_foreign FOREIGN KEY (group_id) REFERENCES public.entities(id);

ALTER TABLE ONLY public.entity_memberships
    ADD CONSTRAINT entity_memberships_group_type_id_foreign FOREIGN KEY (group_type_id) REFERENCES public.entity_types(id);

ALTER TABLE ONLY public.entity_memberships
    ADD CONSTRAINT entity_memberships_member_id_foreign FOREIGN KEY (member_id) REFERENCES public.entities(id);

ALTER TABLE ONLY public.entity_memberships
    ADD CONSTRAINT entity_memberships_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_memberships
    ADD CONSTRAINT entity_memberships_started_by_foreign FOREIGN KEY (started_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_placements
    ADD CONSTRAINT entity_placements_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_placements
    ADD CONSTRAINT entity_placements_ended_by_foreign FOREIGN KEY (ended_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_placements
    ADD CONSTRAINT entity_placements_entity_id_foreign FOREIGN KEY (entity_id) REFERENCES public.entities(id);

ALTER TABLE ONLY public.entity_placements
    ADD CONSTRAINT entity_placements_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_placements
    ADD CONSTRAINT entity_placements_started_by_foreign FOREIGN KEY (started_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_types
    ADD CONSTRAINT entity_types_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.entity_types
    ADD CONSTRAINT entity_types_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.entity_types
    ADD CONSTRAINT entity_types_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.geofence_activation_batches
    ADD CONSTRAINT geofence_activation_batches_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_activation_batches
    ADD CONSTRAINT geofence_activation_batches_geofence_id_foreign FOREIGN KEY (geofence_id) REFERENCES public.geofences(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_activation_batches
    ADD CONSTRAINT geofence_activation_batches_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_activation_items
    ADD CONSTRAINT geofence_activation_items_geofence_activation_batch_id_foreign FOREIGN KEY (geofence_activation_batch_id) REFERENCES public.geofence_activation_batches(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_activation_items
    ADD CONSTRAINT geofence_activation_items_geofence_assignment_id_foreign FOREIGN KEY (geofence_assignment_id) REFERENCES public.geofence_assignments(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.geofence_assignments
    ADD CONSTRAINT geofence_assignments_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_assignments
    ADD CONSTRAINT geofence_assignments_device_location_binding_id_foreign FOREIGN KEY (device_location_binding_id) REFERENCES public.device_location_bindings(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_assignments
    ADD CONSTRAINT geofence_assignments_geofence_id_foreign FOREIGN KEY (geofence_id) REFERENCES public.geofences(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_assignments
    ADD CONSTRAINT geofence_assignments_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_events
    ADD CONSTRAINT geofence_events_geofence_assignment_id_foreign FOREIGN KEY (geofence_assignment_id) REFERENCES public.geofence_assignments(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.geofence_events
    ADD CONSTRAINT geofence_events_geofence_id_foreign FOREIGN KEY (geofence_id) REFERENCES public.geofences(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofence_events
    ADD CONSTRAINT geofence_events_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofences
    ADD CONSTRAINT geofences_created_by_foreign FOREIGN KEY (created_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofences
    ADD CONSTRAINT geofences_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.geofences
    ADD CONSTRAINT geofences_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_applications
    ADD CONSTRAINT integration_applications_oauth_client_id_foreign FOREIGN KEY (oauth_client_id) REFERENCES public.oauth_clients(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.integration_applications
    ADD CONSTRAINT integration_applications_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_events
    ADD CONSTRAINT integration_events_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_stream_sessions
    ADD CONSTRAINT integration_stream_sessions_integration_application_id_foreign FOREIGN KEY (integration_application_id) REFERENCES public.integration_applications(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_stream_sessions
    ADD CONSTRAINT integration_stream_sessions_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_streams
    ADD CONSTRAINT integration_streams_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_webhook_attempts
    ADD CONSTRAINT integration_webhook_attempts_integration_webhook_delivery_id_fo FOREIGN KEY (integration_webhook_delivery_id) REFERENCES public.integration_webhook_deliveries(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_webhook_deliveries
    ADD CONSTRAINT integration_webhook_deliveries_integration_event_id_foreign FOREIGN KEY (integration_event_id) REFERENCES public.integration_events(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_webhook_deliveries
    ADD CONSTRAINT integration_webhook_deliveries_integration_webhook_id_foreign FOREIGN KEY (integration_webhook_id) REFERENCES public.integration_webhooks(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.integration_webhooks
    ADD CONSTRAINT integration_webhooks_integration_application_id_foreign FOREIGN KEY (integration_application_id) REFERENCES public.integration_applications(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.kept_sign_ins
    ADD CONSTRAINT kept_sign_ins_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.model_has_permissions
    ADD CONSTRAINT model_has_permissions_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.model_has_permissions
    ADD CONSTRAINT model_has_permissions_permission_id_foreign FOREIGN KEY (permission_id) REFERENCES public.permissions(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.model_has_roles
    ADD CONSTRAINT model_has_roles_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.model_has_roles
    ADD CONSTRAINT model_has_roles_role_id_foreign FOREIGN KEY (role_id) REFERENCES public.roles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.notification_email_deliveries
    ADD CONSTRAINT notification_email_deliveries_notification_event_id_foreign FOREIGN KEY (notification_event_id) REFERENCES public.notification_events(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.notification_email_deliveries
    ADD CONSTRAINT notification_email_deliveries_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.notification_events
    ADD CONSTRAINT notification_events_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.notification_preferences
    ADD CONSTRAINT notification_preferences_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.organization_invitations
    ADD CONSTRAINT organization_invitations_invited_by_user_id_foreign FOREIGN KEY (invited_by_user_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.organization_invitations
    ADD CONSTRAINT organization_invitations_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.organization_permission
    ADD CONSTRAINT organization_permission_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.organization_permission
    ADD CONSTRAINT organization_permission_permission_id_foreign FOREIGN KEY (permission_id) REFERENCES public.permissions(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.organization_user
    ADD CONSTRAINT organization_user_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.organization_user
    ADD CONSTRAINT organization_user_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.organizations
    ADD CONSTRAINT organizations_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.organizations
    ADD CONSTRAINT organizations_logo_asset_id_foreign FOREIGN KEY (logo_asset_id) REFERENCES public.brand_assets(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.organizations
    ADD CONSTRAINT organizations_logo_dark_asset_id_foreign FOREIGN KEY (logo_dark_asset_id) REFERENCES public.brand_assets(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.overrides
    ADD CONSTRAINT overrides_automation_workflow_id_foreign FOREIGN KEY (automation_workflow_id) REFERENCES public.automation_workflows(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.overrides
    ADD CONSTRAINT overrides_device_command_id_foreign FOREIGN KEY (device_command_id) REFERENCES public.device_commands(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.overrides
    ADD CONSTRAINT overrides_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.overrides
    ADD CONSTRAINT overrides_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.overrides
    ADD CONSTRAINT overrides_release_command_id_foreign FOREIGN KEY (release_command_id) REFERENCES public.device_commands(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.parameter_placements
    ADD CONSTRAINT parameter_placements_device_id_foreign FOREIGN KEY (device_id) REFERENCES public.devices(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.parameter_placements
    ADD CONSTRAINT parameter_placements_ended_by_foreign FOREIGN KEY (ended_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.parameter_placements
    ADD CONSTRAINT parameter_placements_entity_id_foreign FOREIGN KEY (entity_id) REFERENCES public.entities(id);

ALTER TABLE ONLY public.parameter_placements
    ADD CONSTRAINT parameter_placements_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.parameter_placements
    ADD CONSTRAINT parameter_placements_started_by_foreign FOREIGN KEY (started_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.passkeys
    ADD CONSTRAINT passkeys_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.platform_role_permission
    ADD CONSTRAINT platform_role_permission_permission_id_foreign FOREIGN KEY (permission_id) REFERENCES public.permissions(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.platform_role_permission
    ADD CONSTRAINT platform_role_permission_platform_role_id_foreign FOREIGN KEY (platform_role_id) REFERENCES public.platform_roles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.platform_role_user
    ADD CONSTRAINT platform_role_user_platform_role_id_foreign FOREIGN KEY (platform_role_id) REFERENCES public.platform_roles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.platform_role_user
    ADD CONSTRAINT platform_role_user_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.portal_addresses
    ADD CONSTRAINT portal_addresses_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.portal_addresses
    ADD CONSTRAINT portal_addresses_claimed_by_foreign FOREIGN KEY (claimed_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.portal_addresses
    ADD CONSTRAINT portal_addresses_redirect_to_id_foreign FOREIGN KEY (redirect_to_id) REFERENCES public.portal_addresses(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.portal_addresses
    ADD CONSTRAINT portal_addresses_suspended_by_foreign FOREIGN KEY (suspended_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.profile_calculation_inputs
    ADD CONSTRAINT profile_calculation_inputs_profile_calculation_id_foreign FOREIGN KEY (profile_calculation_id) REFERENCES public.profile_calculations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.profile_calculation_inputs
    ADD CONSTRAINT profile_calculation_inputs_profile_parameter_id_foreign FOREIGN KEY (profile_parameter_id) REFERENCES public.profile_parameters(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.profile_calculations
    ADD CONSTRAINT profile_calculations_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.profile_calculations
    ADD CONSTRAINT profile_calculations_target_profile_parameter_id_foreign FOREIGN KEY (target_profile_parameter_id) REFERENCES public.profile_parameters(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.profile_parameter_groups
    ADD CONSTRAINT profile_parameter_groups_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.profile_parameters
    ADD CONSTRAINT profile_parameters_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.profile_parameters
    ADD CONSTRAINT profile_parameters_parameter_group_id_foreign FOREIGN KEY (parameter_group_id) REFERENCES public.profile_parameter_groups(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.push_devices
    ADD CONSTRAINT push_devices_kept_sign_in_id_foreign FOREIGN KEY (kept_sign_in_id) REFERENCES public.kept_sign_ins(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.push_devices
    ADD CONSTRAINT push_devices_portal_address_id_foreign FOREIGN KEY (portal_address_id) REFERENCES public.portal_addresses(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.push_devices
    ADD CONSTRAINT push_devices_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.push_organization_mutes
    ADD CONSTRAINT push_organization_mutes_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.push_organization_mutes
    ADD CONSTRAINT push_organization_mutes_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.push_summaries
    ADD CONSTRAINT push_summaries_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.push_summaries
    ADD CONSTRAINT push_summaries_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.role_has_permissions
    ADD CONSTRAINT role_has_permissions_permission_id_foreign FOREIGN KEY (permission_id) REFERENCES public.permissions(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.role_has_permissions
    ADD CONSTRAINT role_has_permissions_role_id_foreign FOREIGN KEY (role_id) REFERENCES public.roles(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.sign_up_settings
    ADD CONSTRAINT sign_up_settings_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.sign_ups
    ADD CONSTRAINT sign_ups_billing_account_id_foreign FOREIGN KEY (billing_account_id) REFERENCES public.billing_accounts(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.sign_ups
    ADD CONSTRAINT sign_ups_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.sign_ups
    ADD CONSTRAINT sign_ups_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.sparkplug_connections
    ADD CONSTRAINT sparkplug_connections_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.sparkplug_gateways
    ADD CONSTRAINT sparkplug_gateways_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.sparkplug_gateways
    ADD CONSTRAINT sparkplug_gateways_sparkplug_connection_id_foreign FOREIGN KEY (sparkplug_connection_id) REFERENCES public.sparkplug_connections(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.support_ticket_attachments
    ADD CONSTRAINT support_ticket_attachments_message_id_foreign FOREIGN KEY (message_id) REFERENCES public.support_ticket_messages(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_attachments
    ADD CONSTRAINT support_ticket_attachments_ticket_id_foreign FOREIGN KEY (ticket_id) REFERENCES public.support_tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_email_deliveries
    ADD CONSTRAINT support_ticket_email_deliveries_event_id_foreign FOREIGN KEY (event_id) REFERENCES public.support_ticket_events(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_email_deliveries
    ADD CONSTRAINT support_ticket_email_deliveries_message_id_foreign FOREIGN KEY (message_id) REFERENCES public.support_ticket_messages(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_email_deliveries
    ADD CONSTRAINT support_ticket_email_deliveries_ticket_id_foreign FOREIGN KEY (ticket_id) REFERENCES public.support_tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_email_deliveries
    ADD CONSTRAINT support_ticket_email_deliveries_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_events
    ADD CONSTRAINT support_ticket_events_actor_id_foreign FOREIGN KEY (actor_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.support_ticket_events
    ADD CONSTRAINT support_ticket_events_message_id_foreign FOREIGN KEY (message_id) REFERENCES public.support_ticket_messages(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_events
    ADD CONSTRAINT support_ticket_events_ticket_id_foreign FOREIGN KEY (ticket_id) REFERENCES public.support_tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_messages
    ADD CONSTRAINT support_ticket_messages_author_id_foreign FOREIGN KEY (author_id) REFERENCES public.users(id);

ALTER TABLE ONLY public.support_ticket_messages
    ADD CONSTRAINT support_ticket_messages_ticket_id_foreign FOREIGN KEY (ticket_id) REFERENCES public.support_tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_participants
    ADD CONSTRAINT support_ticket_participants_added_by_foreign FOREIGN KEY (added_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.support_ticket_participants
    ADD CONSTRAINT support_ticket_participants_ticket_id_foreign FOREIGN KEY (ticket_id) REFERENCES public.support_tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_participants
    ADD CONSTRAINT support_ticket_participants_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_reads
    ADD CONSTRAINT support_ticket_reads_ticket_id_foreign FOREIGN KEY (ticket_id) REFERENCES public.support_tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_ticket_reads
    ADD CONSTRAINT support_ticket_reads_user_id_foreign FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.support_tickets
    ADD CONSTRAINT support_tickets_assignee_id_foreign FOREIGN KEY (assignee_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.support_tickets
    ADD CONSTRAINT support_tickets_last_public_actor_id_foreign FOREIGN KEY (last_public_actor_id) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.support_tickets
    ADD CONSTRAINT support_tickets_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.support_tickets
    ADD CONSTRAINT support_tickets_reporter_id_foreign FOREIGN KEY (reporter_id) REFERENCES public.users(id);

ALTER TABLE ONLY public.telemetry_retention_floors
    ADD CONSTRAINT telemetry_retention_floors_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE CASCADE;

ALTER TABLE ONLY public.telemetry_retention_settings
    ADD CONSTRAINT telemetry_retention_settings_organization_id_foreign FOREIGN KEY (organization_id) REFERENCES public.organizations(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.telemetry_retention_settings
    ADD CONSTRAINT telemetry_retention_settings_updated_by_foreign FOREIGN KEY (updated_by) REFERENCES public.users(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.transport_bindings
    ADD CONSTRAINT transport_bindings_device_profile_id_foreign FOREIGN KEY (device_profile_id) REFERENCES public.device_profiles(id) ON DELETE RESTRICT;
