-- A click never costs more than the campaign was bidding when the ad was shown.
-- The ad server already keeps to that. This is the second lock, in case someone
-- gets hold of the secret that signs its tickets.

create table old_bids (
  campaign_id uuid not null references campaigns(id) on delete cascade,
  bid_paise   bigint not null,
  replaced_at timestamptz not null default now()
);
create index old_bids_campaign on old_bids (campaign_id, replaced_at);

create function keep_old_bid() returns trigger language plpgsql as $$
begin
  insert into old_bids (campaign_id, bid_paise) values (old.id, old.bid_paise);
  return null;
end $$;
create trigger keep_old_bid after update of bid_paise on campaigns
  for each row when (old.bid_paise > new.bid_paise) execute function keep_old_bid();

-- As in 002, plus 'bad_price'. An ad can be open for an hour before it is seen,
-- so a bid that was lowered in that time still counts.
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
    when i.price_paise > c.bid_paise and not exists (select 1 from old_bids o where o.campaign_id = c.id
         and o.bid_paise >= i.price_paise and o.replaced_at > i.created_at - interval '65 minutes') then 'bad_price'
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
