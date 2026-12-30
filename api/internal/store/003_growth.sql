-- Rewards, frequency caps, even pacing, lift tests, and sites run by their owners.

alter table campaigns
  add column frequency_cap      smallint not null default 3 check (frequency_cap between 0 and 50), -- views a day for one shopper, 0 for no cap
  add column pacing             text not null default 'even' check (pacing in ('even', 'asap')),
  add column holdout_pct        smallint not null default 0 check (holdout_pct between 0 and 50),
  add column reward_text        text not null default '' check (length(reward_text) <= 60),
  add column reward_shared_code text not null default '' check (length(reward_shared_code) <= 40);

-- shopper_hash is a keyed hash of an id that the website sends, so a copy of
-- this table alone does not give away anyone's phone number.
alter table impressions
  add column shopper_hash text,
  add column order_ref    text;
create index impressions_order on impressions (slot_id, created_at desc) where order_ref is not null;

-- One code for each shopper. The code never travels with the ad.
create table reward_codes (
  campaign_id   uuid not null references campaigns(id),
  code          text not null check (length(code) between 1 and 40),
  person        text,
  claimed_at    timestamptz,
  primary key (campaign_id, code),
  unique (campaign_id, person)
);
create index reward_codes_free on reward_codes (campaign_id) where person is null;

-- Gives a reward only after a click that charge_click recorded, and not to bots.
create function claim_reward(p_impression uuid, p_visitor text) returns text
language plpgsql as $$
declare i impressions; c campaigns; who text; found_code text;
begin
  select * into i from impressions where id = p_impression;
  if not found or not exists (select 1 from clicks where impression_id = p_impression and reason <> 'bot') then return null; end if;
  select * into c from campaigns where id = i.campaign_id;
  if c.reward_text = '' then return null; end if;
  if c.reward_shared_code <> '' then return c.reward_shared_code; end if;
  who := coalesce(i.shopper_hash, p_visitor);
  perform pg_advisory_xact_lock(hashtextextended(c.id::text || who, 0));
  select code into found_code from reward_codes where campaign_id = c.id and person = who;
  if found then return found_code; end if;
  update reward_codes set person = who, claimed_at = now()
    where campaign_id = c.id and code = (select code from reward_codes where campaign_id = c.id and person is null
                                         limit 1 for update skip locked)
    returning code into found_code;
  return found_code;
end $$;

-- Lift tests. Both groups are written down at the same moment, when the
-- campaign wins the auction, so the only difference between them is the ad.
create table lift_people (
  campaign_id  uuid not null references campaigns(id),
  shopper_hash text not null,
  held_back    boolean not null,
  first_at     timestamptz not null default now(),
  primary key (campaign_id, shopper_hash)
);

create table conversions (
  advertiser_id uuid not null references advertisers(id),
  order_id      text not null check (length(order_id) between 1 and 64),
  shopper_hash  text not null,
  amount_paise  bigint not null check (amount_paise > 0),
  created_at    timestamptz not null default now(),
  primary key (advertiser_id, order_id)
);
create index conversions_shopper on conversions (advertiser_id, shopper_hash, created_at);
alter table advertisers add column conversion_key_hash bytea unique;

-- Websites that their owners run themselves.
alter table publishers
  add column owner_id        uuid references advertisers(id),
  add column status          text not null default 'active' check (status in ('active', 'paused')),
  add column brand_mode      text not null default 'open' check (brand_mode in ('open', 'chosen')),
  add column min_order_paise bigint not null default 0 check (min_order_paise >= 0);
create index publishers_owner on publishers (owner_id);

create table publisher_brands (
  publisher_id  uuid not null references publishers(id) on delete cascade,
  advertiser_id uuid not null references advertisers(id),
  choice        text not null check (choice in ('allow', 'block')),
  primary key (publisher_id, advertiser_id)
);

-- A site belongs to whoever can put this token in the domain's DNS.
create table site_claims (
  id         uuid primary key default gen_random_uuid(),
  account_id uuid not null references advertisers(id),
  name       text not null check (length(name) between 1 and 100),
  domain     text not null,
  token      text not null,
  created_at timestamptz not null default now(),
  unique (account_id, domain)
);
