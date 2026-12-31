-- What the figures of an issued edition were made from (spec 046 US4): the answer to every
-- question about its own period. The next period compares with them once the readings are no
-- longer kept. Null for a draft, and for an edition issued before this.
alter table public.report_editions add column answers jsonb constraint report_editions_answers check (jsonb_typeof(answers) = 'object');
alter table public.report_editions add constraint report_editions_answers_issued check (state = 'issued' or answers is null);

create or replace function public.report_editions_keep_issued() returns trigger language plpgsql as $$
begin
    if old.state = 'issued' and (new.state, new.report_id, new.organization_id, new.starts_on, new.ends_on, new.timezone, new.version, new.texts,
            new.content, new.pdf_path, new.pdf_sha256, new.pdf_bytes, new.issued_at, new.answers)
        is distinct from (old.state, old.report_id, old.organization_id, old.starts_on, old.ends_on, old.timezone, old.version, old.texts,
            old.content, old.pdf_path, old.pdf_sha256, old.pdf_bytes, old.issued_at, old.answers) then
        raise exception 'an issued edition of a report cannot change' using errcode = 'restrict_violation';
    end if;

    return new;
end $$;
