-- Each shop signs who its shopper is, with a key of its own.
alter table publishers
  -- The key is worked out from SHOPPER_SECRET and this number, so that a copy of
  -- the database cannot sign anything. A new number makes a new key.
  add column shopper_key_version int not null default 1,
  -- Anyone can run a shop here, and a signature proves only which shop sent an
  -- id. So history crosses between shops only for those that an admin checked.
  add column checked boolean not null default false;
