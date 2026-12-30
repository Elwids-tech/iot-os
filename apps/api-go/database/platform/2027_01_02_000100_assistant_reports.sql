-- Reports drafted in a conversation (spec 046 US2): a report is a subject of the conversation
-- as a dashboard is, and its figures are read before anything is saved.
alter table public.assistant_subjects drop constraint assistant_subjects_kind;
alter table public.assistant_subjects add constraint assistant_subjects_kind check (kind in ('general', 'profile', 'onboarding', 'automation', 'dashboard', 'report'));
alter table public.assistant_subjects add column report_id bigint references public.reports (id) on delete set null;
create unique index assistant_subjects_report_unique on public.assistant_subjects (conversation_id, report_id) where kind = 'report';
create index assistant_subjects_report_id_index on public.assistant_subjects (report_id);

-- The words of a report that is not saved. Null for the calculation of a draft, whose words are
-- with the draft.
alter table public.report_calculations add column texts jsonb constraint report_calculations_texts check (jsonb_typeof(texts) = 'object');
