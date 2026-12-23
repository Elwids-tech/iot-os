-- What people ask of dashboards that no panel does yet (spec 045 US5, FR-034): how often a
-- day, by category. Never by whom or in which words.
create table public.assistant_unmet_requests (
    day date not null,
    category varchar(32) not null,
    count integer not null,
    primary key (day, category)
);

-- The feature request a reply offers its person: {category, title, body}. Theirs to edit and
-- send, and deleted with the conversation.
alter table public.assistant_runs add column feature_request jsonb;
