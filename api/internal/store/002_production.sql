-- Accounts: email verification, password reset, outgoing mail.
alter table advertisers
  add column email_verified_at timestamptz,
  add column billing jsonb; -- {name, address, state_code, gstin}

create table email_tokens (
  token_hash    bytea primary key,
  advertiser_id uuid not null references advertisers(id) on delete cascade,
  purpose       text not null check (purpose in ('verify', 'reset')),
  expires_at    timestamptz not null
);
create index email_tokens_owner on email_tokens (advertiser_id, purpose);

-- Mail waits here until it is sent and is then deleted, because it holds links.
create table outbox (
  id          bigint generated always as identity primary key,
  recipient   text not null,
  subject     text not null,
  body        text not null,
  tries       int not null default 0,
  next_try_at timestamptz not null default now()
);

create table audit_log (
  id         bigint generated always as identity primary key,
  action     text not null,
  target     text not null,
  detail     jsonb not null default '{}',
  ip         text not null,
  created_at timestamptz not null default now()
);

-- Regex rules that an admin adds without a new release.
create table review_rules (
  id         uuid primary key default gen_random_uuid(),
  field      text not null check (field in ('copy', 'landing')),
  pattern    text not null check (length(pattern) between 1 and 200),
  result     text not null check (result in ('pending', 'rejected')),
  note       text not null check (length(note) between 1 and 200),
  created_at timestamptz not null default now(),
  unique (field, pattern)
);

-- GST. A top-up is an advance, so it gets a receipt voucher; a refund of it gets
-- a refund voucher; clicks are the service and get one tax invoice a month.
alter table topups
  add column cgst_paise     bigint not null default 0,
  add column sgst_paise     bigint not null default 0,
  add column igst_paise     bigint not null default 0,
  add column refunded_paise bigint not null default 0,
  add column seller         jsonb,
  add column buyer          jsonb,
  add constraint refund_within_payment check (refunded_paise between 0 and amount_paise);

create table document_counters (
  series text not null,
  fy     text not null,
  last   bigint not null,
  primary key (series, fy)
);

create table documents (
  id            uuid primary key default gen_random_uuid(),
  number        text not null unique check (number ~ '^[A-Z0-9/-]{1,16}$'),
  kind          text not null check (kind in ('receipt_voucher', 'refund_voucher', 'tax_invoice')),
  advertiser_id uuid not null references advertisers(id),
  ref           text not null,
  about         text not null,
  seller        jsonb not null,
  buyer         jsonb not null,
  taxable_paise bigint not null,
  cgst_paise    bigint not null,
  sgst_paise    bigint not null,
  igst_paise    bigint not null,
  issued_at     timestamptz not null default now(),
  unique (kind, ref)
);
create index documents_advertiser on documents (advertiser_id, issued_at desc);
create index ledger_clicks_by_time on ledger (created_at) where kind = 'click';

-- Numbers run without gaps because the counter and the document commit together.
create function issue_document(p_kind text, p_advertiser uuid, p_ref text, p_about text, p_seller jsonb, p_buyer jsonb,
                               p_taxable bigint, p_cgst bigint, p_sgst bigint, p_igst bigint) returns void
language plpgsql as $$
declare
  today date := (now() at time zone 'Asia/Kolkata')::date;
  y int := extract(year from today)::int - case when extract(month from today) < 4 then 1 else 0 end;
  f text := to_char(y % 100, 'FM00') || to_char((y + 1) % 100, 'FM00');
  s text := case p_kind when 'receipt_voucher' then 'RV' when 'refund_voucher' then 'FV' else 'INV' end;
  n bigint;
begin
  insert into document_counters values (s, f, 1)
    on conflict (series, fy) do update set last = document_counters.last + 1 returning last into n;
  insert into documents (number, kind, advertiser_id, ref, about, seller, buyer, taxable_paise, cgst_paise, sgst_paise, igst_paise)
    values (s || '/' || f || '/' || lpad(n::text, 7, '0'), p_kind, p_advertiser, p_ref, p_about, p_seller, p_buyer, p_taxable, p_cgst, p_sgst, p_igst);
end $$;

create or replace function credit_topup(p_order text, p_payment text, p_amount bigint) returns text
language plpgsql as $$
declare t topups; net bigint;
begin
  select * into t from topups where order_id = p_order for update;
  if not found then return 'unknown_order'; end if;
  if t.status = 'paid' then
    return case when t.payment_id = p_payment then 'already_credited' else 'other_payment' end;
  end if;
  if t.amount_paise <> p_amount then return 'amount_mismatch'; end if;
  net := t.amount_paise - t.cgst_paise - t.sgst_paise - t.igst_paise;
  update topups set status = 'paid', payment_id = p_payment, paid_at = now() where order_id = p_order;
  insert into ledger (advertiser_id, kind, amount_paise, ref) values (t.advertiser_id, 'topup', net, p_payment);
  update advertisers set balance_paise = balance_paise + net where id = t.advertiser_id;
  if t.seller is not null then
    perform issue_document('receipt_voucher', t.advertiser_id, p_payment, 'Advance for internet advertising, payment ' || p_payment,
                           t.seller, t.buyer, net, t.cgst_paise, t.sgst_paise, t.igst_paise);
  end if;
  return 'credited';
end $$;

-- Splits each refund between wallet and tax. Working from running totals means
-- several part refunds add up to exactly the tax that was charged.
create or replace function debit_refund(p_refund text, p_payment text, p_amount bigint) returns text
language plpgsql as $$
declare t topups; b numeric; c bigint; s bigint; i bigint; net bigint;
begin
  select * into t from topups where payment_id = p_payment for update;
  if not found then return 'unknown_payment'; end if;
  if exists (select 1 from ledger where kind = 'refund' and ref = p_refund) then return 'already_debited'; end if;
  if t.refunded_paise + p_amount > t.amount_paise then return 'more_than_paid'; end if;
  b := t.refunded_paise;
  c := round((b + p_amount) * t.cgst_paise / t.amount_paise) - round(b * t.cgst_paise / t.amount_paise);
  s := round((b + p_amount) * t.sgst_paise / t.amount_paise) - round(b * t.sgst_paise / t.amount_paise);
  i := round((b + p_amount) * t.igst_paise / t.amount_paise) - round(b * t.igst_paise / t.amount_paise);
  net := p_amount - c - s - i;
  update topups set refunded_paise = refunded_paise + p_amount where order_id = t.order_id;
  if net > 0 then
    insert into ledger (advertiser_id, kind, amount_paise, ref) values (t.advertiser_id, 'refund', -net, p_refund);
    update advertisers set balance_paise = balance_paise - net where id = t.advertiser_id;
  end if;
  if t.seller is not null then
    perform issue_document('refund_voucher', t.advertiser_id, p_refund, 'Refund ' || p_refund || ' of advance, payment ' || p_payment,
                           t.seller, t.buyer, net, c, s, i);
  end if;
  return 'debited';
end $$;

-- One invoice per advertiser for every finished month (Indian time) with clicks.
create function issue_invoices(p_seller jsonb) returns int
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

-- Website owners: their share of every paid click, and what has been paid out.
alter table publishers
  add column share_bps      int not null default 7000 check (share_bps between 0 and 10000),
  add column balance_paise  bigint not null default 0 check (balance_paise >= 0),
  add column block_patterns text[] not null default '{}';

create table publisher_ledger (
  id           bigint generated always as identity primary key,
  publisher_id uuid not null references publishers(id),
  kind         text not null check (kind in ('earning', 'payout')),
  amount_paise bigint not null check (amount_paise <> 0),
  ref          text not null,
  created_at   timestamptz not null default now(),
  unique (kind, ref)
);
create index publisher_ledger_owner on publisher_ledger (publisher_id, id desc);

create or replace function charge_click(p_impression uuid, p_visitor text, p_bot boolean) returns text
language plpgsql as $$
declare
  i impressions; c campaigns; bal bigint; spent bigint; verdict text; owner uuid; earned bigint;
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
    select p.id, i.price_paise * p.share_bps / 10000 into owner, earned
      from slots s join publishers p on p.id = s.publisher_id where s.id = i.slot_id;
    if earned > 0 then
      insert into publisher_ledger (publisher_id, kind, amount_paise, ref) values (owner, 'earning', earned, p_impression::text);
      update publishers set balance_paise = balance_paise + earned where id = owner;
    end if;
  end if;
  return verdict;
end $$;

-- Notes a bank transfer that was already made. The same reference counts once.
create function record_payout(p_publisher uuid, p_amount bigint, p_ref text) returns text
language plpgsql as $$
declare bal bigint;
begin
  select balance_paise into bal from publishers where id = p_publisher for update;
  if not found then return 'unknown_publisher'; end if;
  if exists (select 1 from publisher_ledger where kind = 'payout' and ref = p_ref) then return 'already_recorded'; end if;
  if p_amount > bal then return 'more_than_owed'; end if;
  insert into publisher_ledger (publisher_id, kind, amount_paise, ref) values (p_publisher, 'payout', -p_amount, p_ref);
  update publishers set balance_paise = balance_paise - p_amount where id = p_publisher;
  return 'recorded';
end $$;
