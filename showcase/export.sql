select json_build_object(
  'views', (select count(*) from impressions),
  'clicks', (select count(*) from clicks where billed),
  'free', (select count(*) from clicks where not billed),
  'spent', (select sum(price_paise) from clicks where billed),
  'owners', (select sum(amount_paise) from publisher_ledger),
  'days', (select json_agg(json_build_array(n, spent) order by n) from (
    select dense_rank() over (order by (created_at at time zone 'Asia/Kolkata')::date) n, sum(price_paise) spent
    from clicks where billed group by (created_at at time zone 'Asia/Kolkata')::date) d),
  'ads', (select json_agg(json_build_array(a.company_name, (select count(*) from impressions where campaign_id = c.id),
      (select count(*) from clicks where campaign_id = c.id and billed),
      (select coalesce(sum(price_paise), 0) from clicks where campaign_id = c.id and billed)) order by a.company_name)
    from campaigns c join advertisers a on a.id = c.advertiser_id),
  'lift', (select json_agg(json_build_object('shop', shop, 'shown', shown, 'shownBought', shown_bought, 'held', held, 'heldBought', held_bought,
      'spent', (select sum(k.price_paise) from clicks k join impressions i on i.id = k.impression_id
        join lift_people t on t.campaign_id = k.campaign_id and t.shopper_hash = i.shopper_hash where k.campaign_id = l.id and k.billed)) order by shop) from (
    select c.id, a.company_name shop, count(*) filter (where not held_back) shown, count(*) filter (where not held_back and bought) shown_bought,
      count(*) filter (where held_back) held, count(*) filter (where held_back and bought) held_bought
    from (select p.*, exists (select 1 from conversions v join campaigns o on o.advertiser_id = v.advertiser_id
            where o.id = p.campaign_id and v.shopper_hash = p.shopper_hash
              and v.created_at between p.first_at and p.first_at + interval '7 days') bought from lift_people p) p
    join campaigns c on c.id = p.campaign_id join advertisers a on a.id = c.advertiser_id group by 1, 2) l),
  'adverts', (select json_agg(json_build_object('id', c.id, 'shop', a.company_name, 'title', c.title, 'body', c.body, 'bid', c.bid_paise,
      'include', c.include_url_patterns, 'exclude', c.exclude_url_patterns, 'reward', c.reward_text, 'code', c.reward_shared_code, 'cap', c.frequency_cap)
      order by a.company_name) from campaigns c join advertisers a on a.id = c.advertiser_id),
  'websites', (select json_agg(json_build_object('slot', s.id, 'name', p.name, 'domain', p.domain, 'block', p.block_patterns) order by p.name)
    from publishers p join slots s on s.publisher_id = p.id));
