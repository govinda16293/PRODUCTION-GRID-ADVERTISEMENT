-- Recommendations from past orders, only for shoppers who agreed to them.

-- True when the website said that this shopper agreed. Nothing else is learned from.
alter table impressions
  add column personal boolean not null default false,
  add constraint impressions_personal_shopper check (not personal or shopper_hash is not null);
create index impressions_personal on impressions (created_at) where personal;
create index impressions_shopper on impressions (shopper_hash) where shopper_hash is not null;
create index clicks_created on clicks (created_at);

-- Kept for a day, so that every copy of the ad server also forgets the shopper
-- and an ad that was already open cannot bring them back.
create table forgotten_shoppers (
  shopper_hash text primary key,
  forgotten_at timestamptz not null default now()
);

-- Views and clicks stay, because money moved on them, but no longer say whose they were.
create function forget_shopper(p_shopper text) returns bigint
language plpgsql as $$
declare n bigint;
begin
  insert into forgotten_shoppers values (p_shopper) on conflict (shopper_hash) do update set forgotten_at = now();
  update impressions set shopper_hash = null, personal = false where shopper_hash = p_shopper;
  get diagnostics n = row_count;
  delete from lift_people where shopper_hash = p_shopper;
  delete from conversions where shopper_hash = p_shopper;
  update reward_codes set person = 'forgotten ' || gen_random_uuid() where person = p_shopper;
  return n;
end $$;
