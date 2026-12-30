-- Whether an organization's and a person's activity is recorded for product analytics (spec
-- 055). An organization that never chose is included unless its billing account has a brand
-- or a portal address of its own; branded_at is when it first had one, and is never cleared,
-- so taking an address away does not begin the recording of a customer's customers.
alter table public.organizations add column if not exists product_analytics boolean;
alter table public.users
    add column if not exists product_analytics_opted_out_at timestamp(0) with time zone,
    add column if not exists product_analytics_notice_seen_at timestamp(0) with time zone;
alter table public.billing_accounts add column if not exists branded_at timestamp(0) with time zone;
update public.billing_accounts account
set branded_at = first.at
from (
    select billing_account_id, coalesce(min(at), now()) as at
    from (
        select billing_account_id, created_at as at from public.brands
        union all
        select billing_account_id, created_at from public.portal_addresses
    ) every
    where billing_account_id is not null
    group by billing_account_id
) first
where account.id = first.billing_account_id and account.branded_at is null;
