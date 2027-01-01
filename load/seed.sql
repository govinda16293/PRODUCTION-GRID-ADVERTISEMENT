-- 1,000 more campaigns in 200 accounts, each with three regex patterns, on top of
-- the demo data. About a third of them fit the page that k6 asks for.
insert into advertisers (id, email, password_hash, company_name, email_verified_at)
  select md5('load' || n)::uuid, 'load' || n || '@example.com', '-', 'Load ' || n, now() from generate_series(1, 200) n;
insert into ledger (advertiser_id, kind, amount_paise, ref)
  select id, 'topup', 100000000, 'load-' || email from advertisers;
update advertisers a set balance_paise = (select sum(amount_paise) from ledger where advertiser_id = a.id);
-- So that no ad runs out of budget in the middle of the test.
update campaigns set daily_budget_paise = 100000000;
insert into campaigns (advertiser_id, name, title, body, landing_url, bid_paise, daily_budget_paise,
                       include_url_patterns, exclude_url_patterns, review_status, pacing, frequency_cap)
  select md5('load' || n % 200 + 1)::uuid, 'Load ' || n, 'Load ad ' || n, 'Made up for a speed test.', 'https://load.example.com/' || n,
         200 + n % 700, 100000000,
         array['[?&]cat=' || (array['mobile', 'garden', 'books'])[n % 3 + 1] || '(&|$)', '/offers/' || n || '(/|$)'],
         array['[?&]amount=' || n || '(&|$)'], 'approved', 'asap', 3
  from generate_series(1, 1000) n;
