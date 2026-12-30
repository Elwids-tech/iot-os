-- Dashboards shown on a place's page in the hierarchy. A dashboard can be on many places,
-- and attaching one gives nobody access to it: each person sees those they can open.
create table public.entity_dashboards (
    id bigserial primary key,
    entity_id bigint not null references public.entities (id) on delete cascade,
    dashboard_id bigint not null references public.dashboards (id) on delete cascade,
    created_by bigint references public.users (id) on delete set null,
    created_at timestamp(0) not null,
    constraint entity_dashboards_unique unique (entity_id, dashboard_id)
);
create index entity_dashboards_dashboard_id_index on public.entity_dashboards (dashboard_id);
create index entity_dashboards_created_by_index on public.entity_dashboards (created_by);
