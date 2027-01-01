-- Shoppers with a history are split at random: for one group it helps to pick
-- their ads, for the other it does not. Empty when there was nothing to use.
alter table impressions add column history_used boolean;
create index impressions_history_used on impressions (slot_id) where history_used is not null;

-- When a click was found to be fake, so that the ad servers can unlearn it.
alter table clicks add column reversed_at timestamptz;
create index clicks_reversed on clicks (reversed_at) where reversed_at is not null;
create function note_reversal() returns trigger language plpgsql as $$
begin
  new.reversed_at := now();
  return new;
end $$;
create trigger clicks_note_reversal before update on clicks for each row
  when (new.reason = 'fraud' and old.reason <> 'fraud') execute function note_reversal();
