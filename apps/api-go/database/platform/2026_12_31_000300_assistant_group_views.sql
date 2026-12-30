-- Figures by place below a reply (spec 046 US8): the places, devices, readings, figure and
-- periods, never a value. Opening one reads again as the person who opens it.
alter table public.assistant_views drop constraint assistant_views_kind;
alter table public.assistant_views add constraint assistant_views_kind check (kind in ('panel', 'comparison', 'groups'));
