-- A shop earns from every click, so some will make fake ones. Three things slow
-- that down: earnings wait a week before they can be paid out, a new shop can
-- earn only a little each day, and a shop with far too many clicks is held until
-- a person has looked.

alter table publishers
  -- Held by the platform. Only an admin can end it, unlike `status`.
  add column held_at     timestamptz,
  add column held_reason text not null default '',
  -- When an admin last released it. Clicks before that are not judged again.
  add column released_at timestamptz;

create table site_days (
  publisher_id uuid not null references publishers(id) on delete cascade,
  day          date not null,
  billed_paise bigint not null,
  primary key (publisher_id, day)
);

alter table ledger drop constraint ledger_kind_check,
  add constraint ledger_kind_check check (kind in ('topup', 'refund', 'click', 'click_refund'));
alter table publisher_ledger drop constraint publisher_ledger_kind_check,
  add constraint publisher_ledger_kind_check check (kind in ('earning', 'payout', 'reversal'));
alter table documents drop constraint documents_kind_check,
  add constraint documents_kind_check check (kind in ('receipt_voucher', 'refund_voucher', 'tax_invoice', 'credit_note'));
create index publisher_ledger_recent on publisher_ledger (publisher_id, created_at) where kind = 'earning';

-- What can be paid out now. Earnings of the last seven days wait.
create function payable_paise(p_publisher uuid) returns bigint
language sql stable as $$
  select case when p.held_at is not null then 0 else greatest(0, p.balance_paise - (
    select coalesce(sum(e.amount_paise), 0) from publisher_ledger e
    where e.publisher_id = p.id and e.kind = 'earning' and e.created_at > now() - interval '7 days'
      and not exists (select 1 from publisher_ledger r where r.kind = 'reversal' and r.ref = e.ref)))::bigint end
  from publishers p where p.id = p_publisher
$$;

create or replace function record_payout(p_publisher uuid, p_amount bigint, p_ref text) returns text
language plpgsql as $$
begin
  perform 1 from publishers where id = p_publisher for update;
  if not found then return 'unknown_publisher'; end if;
  if exists (select 1 from publisher_ledger where kind = 'payout' and ref = p_ref) then return 'already_recorded'; end if;
  if p_amount > payable_paise(p_publisher) then return 'more_than_payable'; end if;
  insert into publisher_ledger (publisher_id, kind, amount_paise, ref) values (p_publisher, 'payout', -p_amount, p_ref);
  update publishers set balance_paise = balance_paise - p_amount where id = p_publisher;
  return 'recorded';
end $$;

-- As in 005, plus 'site_held' and 'site_limit'.
create or replace function charge_click(p_impression uuid, p_visitor text, p_bot boolean) returns text
language plpgsql as $$
declare
  -- A shop in its first 30 days that no admin has checked brings in at most this much a day.
  new_site_paise constant bigint := 100000;
  i impressions; c campaigns; site publishers; bal bigint; spent bigint; site_spent bigint; verdict text; earned bigint;
  today date := (now() at time zone 'Asia/Kolkata')::date;
begin
  select * into i from impressions where id = p_impression;
  if not found then return 'no_impression'; end if;
  -- Always the advertiser first and then the shop, so two clicks cannot block each other.
  select a.balance_paise into bal
    from advertisers a join campaigns k on k.advertiser_id = a.id
    where k.id = i.campaign_id for update of a;
  select p.* into site from publishers p join slots s on s.publisher_id = p.id where s.id = i.slot_id for update of p;
  if exists (select 1 from clicks where impression_id = p_impression) then return 'repeat'; end if;
  select * into c from campaigns where id = i.campaign_id;
  select coalesce((select spent_paise from daily_spend where campaign_id = c.id and day = today), 0) into spent;
  select coalesce((select billed_paise from site_days where publisher_id = site.id and day = today), 0) into site_spent;

  verdict := case
    when p_bot then 'bot'
    when i.price_paise > c.bid_paise and not exists (select 1 from old_bids o where o.campaign_id = c.id
         and o.bid_paise >= i.price_paise and o.replaced_at > i.created_at - interval '65 minutes') then 'bad_price'
    when site.held_at is not null then 'site_held'
    when exists (select 1 from clicks k where k.visitor_hash = p_visitor and k.campaign_id = c.id
                 and k.billed and k.created_at > now() - interval '1 hour') then 'repeat_visitor'
    when c.status <> 'active' or c.review_status <> 'approved' then 'campaign_off'
    when bal < i.price_paise then 'no_balance'
    when spent + i.price_paise > c.daily_budget_paise then 'over_budget'
    when not site.checked and site.created_at > now() - interval '30 days'
         and site_spent + i.price_paise > new_site_paise then 'site_limit'
    else 'billed' end;

  insert into clicks (impression_id, campaign_id, billed, reason, price_paise, visitor_hash)
    values (p_impression, c.id, verdict = 'billed', verdict, i.price_paise, p_visitor);
  if verdict = 'billed' then
    insert into ledger (advertiser_id, kind, amount_paise, ref)
      values (c.advertiser_id, 'click', -i.price_paise, p_impression::text);
    update advertisers set balance_paise = balance_paise - i.price_paise where id = c.advertiser_id;
    insert into daily_spend (campaign_id, day, spent_paise) values (c.id, today, i.price_paise)
      on conflict (campaign_id, day) do update set spent_paise = daily_spend.spent_paise + excluded.spent_paise;
    insert into site_days values (site.id, today, i.price_paise)
      on conflict (publisher_id, day) do update set billed_paise = site_days.billed_paise + excluded.billed_paise;
    earned := i.price_paise * site.share_bps / 10000;
    if earned > 0 then
      insert into publisher_ledger (publisher_id, kind, amount_paise, ref) values (site.id, 'earning', earned, p_impression::text);
      update publishers set balance_paise = balance_paise + earned where id = site.id;
    end if;
  end if;
  return verdict;
end $$;

-- Holds shops that people click in far more often than in all others. With few
-- clicks a high rate is often luck, so the lowest rate that fits what was seen
-- (Wilson score, 3 standard deviations) must be over three times the usual one.
-- The usual rate starts at 2% and moves to the real one as views come in.
create function hold_strange_sites() returns table (id uuid, domain text, owner_id uuid, reason text)
language sql as $$
  with seen as (
    select s.publisher_id as site, count(*)::float8 as views,
           count(k.impression_id) filter (where k.reason <> 'bot')::float8 as clicks
    from impressions i join slots s on s.id = i.slot_id join publishers p on p.id = s.publisher_id
    left join clicks k on k.impression_id = i.id
    where i.created_at > now() - interval '1 day' and i.created_at > coalesce(p.released_at, '-infinity') and p.held_at is null
    group by 1),
  rates as (
    select site, views, clicks, clicks / views as rate,
           (coalesce(sum(clicks) over () - clicks, 0) + 20) / (sum(views) over () - views + 1000) as usual
    from seen),
  odd as (
    select site, rate, usual from rates
    where clicks >= 20
      and (rate + 9 / (2 * views) - 3 * sqrt(rate * (1 - rate) / views + 9 / (4 * views * views))) / (1 + 9 / views) > 3 * usual)
  update publishers p set held_at = now(),
    held_reason = format('%s%% of views were clicked in one day. In other shops it was %s%%', round((odd.rate * 100)::numeric, 1), round((odd.usual * 100)::numeric, 1))
  from odd where p.id = odd.site and p.held_at is null
  returning p.id, p.domain, p.owner_id, p.held_reason
$$;

-- Gives brands their money back for every click in a held shop that has not been
-- paid out yet, and takes the shop's share back. Clicks that are already on a tax
-- invoice get a credit note.
create function reverse_clicks(p_publisher uuid, out clicks bigint, out paise bigint)
language plpgsql as $$
declare r record; d documents; before bigint; x bigint; today date := (now() at time zone 'Asia/Kolkata')::date;
begin
  perform pg_advisory_xact_lock(727274002); -- no invoice is made in the meantime
  create temp table bad on commit drop as
    select k.impression_id as id, k.campaign_id, c.advertiser_id, k.price_paise, k.created_at
    from clicks k join impressions i on i.id = k.impression_id join slots s on s.id = i.slot_id join campaigns c on c.id = k.campaign_id
    where s.publisher_id = p_publisher and k.billed and k.created_at > now() - interval '7 days';
  perform 1 from advertisers a where a.id in (select advertiser_id from bad) order by a.id for update;
  perform 1 from publishers p where p.id = p_publisher and p.held_at is not null for update;
  if not found then raise exception 'only the clicks of a held shop can be reversed'; end if;

  update clicks k set billed = false, reason = 'fraud' from bad where k.impression_id = bad.id;
  insert into ledger (advertiser_id, kind, amount_paise, ref) select advertiser_id, 'click_refund', price_paise, id::text from bad;
  update advertisers a set balance_paise = balance_paise + b.sum
    from (select advertiser_id, sum(price_paise) from bad group by 1) b where a.id = b.advertiser_id;
  update daily_spend s set spent_paise = spent_paise - b.sum
    from (select campaign_id, sum(price_paise) from bad where (created_at at time zone 'Asia/Kolkata')::date = today group by 1) b
    where s.campaign_id = b.campaign_id and s.day = today;
  with taken as (
    insert into publisher_ledger (publisher_id, kind, amount_paise, ref)
      select p_publisher, 'reversal', -e.amount_paise, e.ref from publisher_ledger e join bad on bad.id::text = e.ref where e.kind = 'earning'
      returning amount_paise)
  update publishers set balance_paise = balance_paise + (select coalesce(sum(amount_paise), 0) from taken) where id = p_publisher;

  for r in select advertiser_id, to_char(created_at at time zone 'Asia/Kolkata', 'YYYY-MM') as month, sum(price_paise)::bigint as back, count(*) as n
           from bad group by 1, 2 loop
    select * into d from documents where kind = 'tax_invoice' and ref = r.advertiser_id || ':' || r.month;
    continue when not found;
    -- From running totals, so that crediting a whole invoice credits exactly its tax.
    select coalesce(sum(taxable_paise), 0), count(*) into before, x from documents where kind = 'credit_note' and ref like d.id || ':%';
    perform issue_document('credit_note', r.advertiser_id, d.id || ':' || x, 'Credit for ' || r.n || ' clicks that were not real, on tax invoice ' || d.number,
      d.seller, d.buyer, r.back,
      case when d.cgst_paise > 0 then round((before + r.back) * 0.09) - round(before * 0.09) else 0 end::bigint,
      case when d.sgst_paise > 0 then round((before + r.back) * 0.09) - round(before * 0.09) else 0 end::bigint,
      case when d.igst_paise > 0 then round((before + r.back) * 0.18) - round(before * 0.18) else 0 end::bigint);
  end loop;
  select count(*), coalesce(sum(price_paise), 0) into clicks, paise from bad;
  drop table bad;
end $$;

-- As in 002, plus credit notes.
create or replace function issue_document(p_kind text, p_advertiser uuid, p_ref text, p_about text, p_seller jsonb, p_buyer jsonb,
                               p_taxable bigint, p_cgst bigint, p_sgst bigint, p_igst bigint) returns void
language plpgsql as $$
declare
  today date := (now() at time zone 'Asia/Kolkata')::date;
  y int := extract(year from today)::int - case when extract(month from today) < 4 then 1 else 0 end;
  f text := to_char(y % 100, 'FM00') || to_char((y + 1) % 100, 'FM00');
  s text := case p_kind when 'receipt_voucher' then 'RV' when 'refund_voucher' then 'FV' when 'credit_note' then 'CN' else 'INV' end;
  n bigint;
begin
  insert into document_counters values (s, f, 1)
    on conflict (series, fy) do update set last = document_counters.last + 1 returning last into n;
  insert into documents (number, kind, advertiser_id, ref, about, seller, buyer, taxable_paise, cgst_paise, sgst_paise, igst_paise)
    values (s || '/' || f || '/' || lpad(n::text, 7, '0'), p_kind, p_advertiser, p_ref, p_about, p_seller, p_buyer, p_taxable, p_cgst, p_sgst, p_igst);
end $$;

-- As in 002, without clicks that were given back.
create or replace function issue_invoices(p_seller jsonb) returns int
language plpgsql as $$
declare
  this_month timestamp := date_trunc('month', now() at time zone 'Asia/Kolkata');
  r record; half bigint; n int := 0; local boolean;
begin
  perform pg_advisory_xact_lock(727274002);
  for r in
    select l.advertiser_id, to_char(l.created_at at time zone 'Asia/Kolkata', 'YYYY-MM') as month,
           a.billing, -sum(l.amount_paise)::bigint as spent, count(*) as clicks
    from ledger l join advertisers a on a.id = l.advertiser_id
    where l.kind = 'click' and a.billing is not null
      and not exists (select 1 from ledger b where b.kind = 'click_refund' and b.ref = l.ref)
      and l.created_at >= (this_month - interval '3 months') at time zone 'Asia/Kolkata'
      and l.created_at < this_month at time zone 'Asia/Kolkata'
    group by 1, 2, 3 order by 2, 1
  loop
    continue when exists (select 1 from documents where kind = 'tax_invoice' and ref = r.advertiser_id || ':' || r.month);
    local := r.billing->>'state_code' = p_seller->>'state_code';
    half := round(r.spent * 0.09);
    perform issue_document('tax_invoice', r.advertiser_id, r.advertiser_id || ':' || r.month,
      'Internet advertising in ' || r.month || ', ' || r.clicks || ' clicks', p_seller, r.billing, r.spent,
      case when local then half else 0 end, case when local then half else 0 end,
      case when local then 0 else round(r.spent * 0.18)::bigint end);
    n := n + 1;
  end loop;
  return n;
end $$;
