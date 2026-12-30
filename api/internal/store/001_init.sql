-- All money is integer paise. Every balance change goes through one of the
-- functions below, so the ledger always adds up to advertisers.balance_paise.

create table advertisers (
  id            uuid primary key default gen_random_uuid(),
  email         text not null unique check (email = lower(email) and email ~ '^[^@\s]+@[^@\s]+\.[^@\s]+$'),
  password_hash text not null,
  company_name  text not null check (length(company_name) between 1 and 100),
  balance_paise bigint not null default 0,
  created_at    timestamptz not null default now()
);

create table sessions (
  token_hash    bytea primary key,
  advertiser_id uuid not null references advertisers(id) on delete cascade,
  expires_at    timestamptz not null
);

create table publishers (
  id         uuid primary key default gen_random_uuid(),
  name       text not null,
  domain     text not null unique check (domain ~ '^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$'),
  created_at timestamptz not null default now()
);

create table slots (
  id           uuid primary key default gen_random_uuid(),
  publisher_id uuid not null references publishers(id) on delete cascade,
  name         text not null,
  floor_paise  bigint not null default 100 check (floor_paise > 0)
);

create table campaigns (
  id                   uuid primary key default gen_random_uuid(),
  advertiser_id        uuid not null references advertisers(id),
  name                 text not null check (length(name) between 1 and 80),
  title                text not null check (length(title) between 1 and 60),
  body                 text not null check (length(body) between 1 and 140),
  image_url            text check (image_url ~ '^https://'),
  landing_url          text not null check (landing_url ~ '^https://'),
  bid_paise            bigint not null check (bid_paise between 100 and 1000000),
  daily_budget_paise   bigint not null check (daily_budget_paise >= bid_paise),
  include_url_patterns text[] not null default '{}',
  exclude_url_patterns text[] not null default '{}',
  device               text not null default 'any' check (device in ('any', 'mobile', 'desktop')),
  status               text not null default 'active' check (status in ('active', 'paused')),
  review_status        text not null check (review_status in ('approved', 'pending', 'rejected')),
  review_notes         text[] not null default '{}',
  created_at           timestamptz not null default now()
);
create index campaigns_advertiser on campaigns (advertiser_id);

create table daily_spend (
  campaign_id uuid not null references campaigns(id),
  day         date not null,
  spent_paise bigint not null default 0,
  primary key (campaign_id, day)
);

create table topups (
  order_id      text primary key check (order_id ~ '^order_[A-Za-z0-9]+$'),
  advertiser_id uuid not null references advertisers(id),
  amount_paise  bigint not null check (amount_paise > 0),
  status        text not null default 'created' check (status in ('created', 'paid')),
  payment_id    text unique check (payment_id ~ '^pay_[A-Za-z0-9]+$'),
  created_at    timestamptz not null default now(),
  paid_at       timestamptz,
  checks        int not null default 0,
  next_check_at timestamptz not null default now() + interval '2 minutes'
);
create index topups_pending on topups (next_check_at) where status = 'created';

create table ledger (
  id            bigint generated always as identity primary key,
  advertiser_id uuid not null references advertisers(id),
  kind          text not null check (kind in ('topup', 'refund', 'click')),
  amount_paise  bigint not null check (amount_paise <> 0),
  ref           text not null,
  created_at    timestamptz not null default now(),
  unique (kind, ref)
);
create index ledger_advertiser on ledger (advertiser_id, id desc);

create table webhook_events (
  event_id    text primary key,
  event       text not null,
  received_at timestamptz not null default now()
);

create table impressions (
  id           uuid primary key,
  campaign_id  uuid not null references campaigns(id),
  slot_id      uuid not null references slots(id),
  price_paise  bigint not null check (price_paise > 0),
  visitor_hash text not null,
  device       text not null,
  hour_ist     smallint not null check (hour_ist between 0 and 23),
  created_at   timestamptz not null default now()
);
create index impressions_campaign on impressions (campaign_id, created_at);
create index impressions_created on impressions (created_at);

create table clicks (
  impression_id uuid primary key references impressions(id),
  campaign_id   uuid not null references campaigns(id),
  billed        boolean not null,
  reason        text not null,
  price_paise   bigint not null,
  visitor_hash  text not null,
  created_at    timestamptz not null default now()
);
create index clicks_campaign on clicks (campaign_id, created_at);
create index clicks_visitor on clicks (visitor_hash, campaign_id, created_at) where billed;

-- Credits a wallet once per order, however many times the payment is reported
-- (checkout callback, webhook, webhook retry, reconciliation).
create function credit_topup(p_order text, p_payment text, p_amount bigint) returns text
language plpgsql as $$
declare t topups;
begin
  select * into t from topups where order_id = p_order for update;
  if not found then return 'unknown_order'; end if;
  if t.status = 'paid' then
    return case when t.payment_id = p_payment then 'already_credited' else 'other_payment' end;
  end if;
  if t.amount_paise <> p_amount then return 'amount_mismatch'; end if;
  update topups set status = 'paid', payment_id = p_payment, paid_at = now() where order_id = p_order;
  insert into ledger (advertiser_id, kind, amount_paise, ref) values (t.advertiser_id, 'topup', p_amount, p_payment);
  update advertisers set balance_paise = balance_paise + p_amount where id = t.advertiser_id;
  return 'credited';
end $$;

-- A refund made in the Razorpay dashboard takes the money back out of the
-- wallet. The balance may go below zero if it was already spent; ads then stop.
create function debit_refund(p_refund text, p_payment text, p_amount bigint) returns text
language plpgsql as $$
declare a uuid; n int;
begin
  select advertiser_id into a from topups where payment_id = p_payment;
  if not found then return 'unknown_payment'; end if;
  insert into ledger (advertiser_id, kind, amount_paise, ref) values (a, 'refund', -p_amount, p_refund)
    on conflict (kind, ref) do nothing;
  get diagnostics n = row_count;
  if n = 0 then return 'already_debited'; end if;
  update advertisers set balance_paise = balance_paise - p_amount where id = a;
  return 'debited';
end $$;

-- Records a click and charges for it if every rule allows. Locking the
-- advertiser row makes clicks for one wallet run one at a time, so neither the
-- balance nor a daily budget can be overspent by clicks that arrive together.
create function charge_click(p_impression uuid, p_visitor text, p_bot boolean) returns text
language plpgsql as $$
declare
  i impressions; c campaigns; bal bigint; spent bigint; verdict text;
  today date := (now() at time zone 'Asia/Kolkata')::date;
begin
  select * into i from impressions where id = p_impression;
  if not found then return 'no_impression'; end if;
  select a.balance_paise into bal
    from advertisers a join campaigns k on k.advertiser_id = a.id
    where k.id = i.campaign_id for update of a;
  if exists (select 1 from clicks where impression_id = p_impression) then return 'repeat'; end if;
  select * into c from campaigns where id = i.campaign_id;
  select coalesce((select spent_paise from daily_spend where campaign_id = c.id and day = today), 0) into spent;

  verdict := case
    when p_bot then 'bot'
    when exists (select 1 from clicks k where k.visitor_hash = p_visitor and k.campaign_id = c.id
                 and k.billed and k.created_at > now() - interval '1 hour') then 'repeat_visitor'
    when c.status <> 'active' or c.review_status <> 'approved' then 'campaign_off'
    when bal < i.price_paise then 'no_balance'
    when spent + i.price_paise > c.daily_budget_paise then 'over_budget'
    else 'billed' end;

  insert into clicks (impression_id, campaign_id, billed, reason, price_paise, visitor_hash)
    values (p_impression, c.id, verdict = 'billed', verdict, i.price_paise, p_visitor);
  if verdict = 'billed' then
    insert into ledger (advertiser_id, kind, amount_paise, ref)
      values (c.advertiser_id, 'click', -i.price_paise, p_impression::text);
    update advertisers set balance_paise = balance_paise - i.price_paise where id = c.advertiser_id;
    insert into daily_spend (campaign_id, day, spent_paise) values (c.id, today, i.price_paise)
      on conflict (campaign_id, day) do update set spent_paise = daily_spend.spent_paise + excluded.spent_paise;
  end if;
  return verdict;
end $$;
