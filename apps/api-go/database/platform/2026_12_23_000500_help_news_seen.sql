-- What is new on a page (spec 045 US6, FR-037), kept once a person has opened or dismissed
-- it. News and tours themselves are in the guides.
create table public.help_news_seen (
    user_id bigint not null references public.users (id) on delete cascade,
    news_id varchar(80) not null,
    seen_at timestamp(0) not null,
    primary key (user_id, news_id)
);

-- The tour a reply offers its person: its id in the guides.
alter table public.assistant_runs add column tour varchar(80);
