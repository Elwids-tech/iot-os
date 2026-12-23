-- Charts and comparisons below a reply (spec 045 US4, FR-026): what each one shows, never
-- a reading. Opening one reads again as the person who opens it.
create table public.assistant_views (
    id uuid primary key,
    conversation_id uuid not null references public.assistant_conversations (id) on delete cascade,
    run_id uuid not null references public.assistant_runs (id) on delete cascade,
    position smallint not null,
    kind varchar(16) not null constraint assistant_views_kind check (kind in ('panel', 'comparison')),
    title varchar(120) not null,
    definition jsonb not null constraint assistant_views_definition check (jsonb_typeof(definition) = 'object'),
    period jsonb not null constraint assistant_views_period check (jsonb_typeof(period) = 'object'),
    created_at timestamp(0) not null,
    constraint assistant_views_run_id_position_unique unique (run_id, position)
);
create index assistant_views_conversation_id_index on public.assistant_views (conversation_id);

-- Figures of an answer that match nothing the platform returned (FR-022), as written.
alter table public.assistant_runs add column unconfirmed jsonb;
