# Hoarding: an ad platform for payment success pages

After a shopper pays, the shop's payment success page shows one ad. The brand
pays only for a click, and the shop earns a share of it. Hoarding is the whole
system behind that: the brand's dashboard, the shop's page, the ad server, the
wallet and the click prediction.

It is an independent project made to show Razorpay. It is not made by or linked
to Razorpay. "Hoarding" is a placeholder name, and all the shops, ads and sales in
the demo are made up.

Project by [govinda16293](https://github.com/govinda16293).

**What makes it different:** it can tell a brand how many sales the ad *caused*, not
only how many clicks it got. See [lift tests](#rewards-limits-and-lift-tests). It also
learns which ads suit each shopper from their past orders, if they agreed. See
[recommendations](#recommendations).

- [What it does](#what-it-does)
- [Compared with Razorpay Engage](#compared-with-razorpay-engage)
- [How it works](#how-it-works)
- [Recommendations](#recommendations)
- [Run the demo](#run-the-demo)
- [Going live](#going-live)
- [Not built](#not-built)
- [Tests](#tests)

## What it does

**For brands**

- Add money through Razorpay Checkout, with GST receipts, refund vouchers and monthly invoices.
- Create an ad, choose pages by regex, and set a bid and a daily budget.
- Offer a reward code, limit how often one shopper sees the ad, and spread the budget over the day.
- Hold the ad back from some shoppers and see whether it brought extra sales.
- Reach the shoppers most likely to want the ad, from [what they bought and clicked before](#recommendations).

**For shops**

- Join without help by proving the domain through DNS.
- Allow or block each brand, block ads by regex, and set a smallest order value.
- See what every order showed and earned, and stop ads at any time.

**For the team that runs it**

- Ads are reviewed by regex as soon as they are saved, in English and Hindi. Doubtful ones wait for a person.
- New review rules can be tried on running ads first, and need no release.
- A ledger row for every paisa, alerts, and daily backups that are restored and checked.

## Compared with Razorpay Engage

Razorpay's product here is [Engage Ad Max](https://razorpay.com/engage/ad-max/faq-merchants/),
which shows brand ads on merchants' payment success pages. When we read its public
FAQ on 30 December 2026, the copy we got showed the questions without the answers,
so its features could not be compared one by one.

The table uses Razorpay's engineering article on
[its ad network](https://engineering.razorpay.com/inside-razorpays-ad-network-from-offline-campaigns-to-real-time-ad-serving-ad64dcb8599c)
from November 2026 instead. That article does not name Ad Max, and the real network
may do more than it says.

| | Razorpay's article | Hoarding | Ahead |
| --- | --- | --- | --- |
| Extra sales caused by an ad | Records views, clicks and redirects. Holding ads back to compare is not mentioned | Compares buyers who got the ad with shoppers it was held back from, with a 95% range | Hoarding |
| Choosing the ad | Business priority and randomisation. Click performance is on the roadmap | Bid × predicted click rate, for each shopper who agreed and on average for the rest. New ads share 5% of requests | Hoarding |
| Joining | Set up by Razorpay's team. Self-serve is on the roadmap | Brands and shops join by themselves | Hoarding |
| Price | No bidding, by choice. How prices are set is not said | Second-price auction: the winner pays just enough to beat the next brand | Different choice |
| Ad review | Every campaign is reviewed. How is not said | Regex rules decide at once, and a person checks doubtful ads | Can't tell |
| Brand blocking | Shops can block advertisers and categories | Shops can allow or block brands, and block words by regex. No categories | About even |
| Rewards, daily limits, budget pacing | Yes | Yes | About even |
| Speed | Over 4,000 requests a second in production, tested to 12,000 | About 9,100 a second in a test on one 4-core machine, or 7,700 when every shopper has a history | Can't compare: different machines and tests |
| Using payment data | Audience segments built from payment data | A model learns from past orders in shops that use Hoarding. So far those orders are made up | Razorpay: it has real payments |
| Real traffic | Live with several publishers | None yet | Razorpay |

**In short:** Hoarding goes further in proving extra sales, ranking by click
performance and letting everyone join by themselves. Razorpay goes further in payment
data and in being proven with real shoppers. The two fit together: lift tests need the
same shopper to be recognised in two shops, and a payment company already sees both
payments.

## How it works

1. The payment success page loads one script, which asks the ad server for an ad.
2. The ad server checks every campaign's regex patterns in one pass, then the shop's rules, the shopper's daily limit and the budget.
3. The remaining ads meet in an auction. The answer carries a signed ticket with the price, so nobody can change it.
4. The view is counted once half the ad is on screen.
5. A click charges the brand once, credits the shop, shows the reward code if there is one, and opens the brand's page.
6. Once a day, Python learns from past orders, views and clicks which ads suit whom, and the ad server picks up the new model.

| Part | Language | What it does |
| --- | --- | --- |
| `api/` | Go | Accounts, wallet, Razorpay, campaigns, reports, dashboard |
| `adserver/` | Rust | Picks the ad, counts views, charges for clicks |
| `ml/` | Python | Trains the click prediction and recommendation model. Never runs while an ad is served |
| `ops/` | Config | HTTPS, alerts and database backups |
| `showcase/` | JavaScript | One-page demo that runs in a browser without the servers |
| `contracts/` | JSON | Cases that two languages both test, so they stay in agreement |

## Run the demo

You need Docker. This uses a pretend Razorpay and a mail catcher, so no account
is needed, no money moves and no real email is sent.

```sh
sh ops/make-env.sh
docker compose --profile demo up --build
```

The first start adds six made-up advertisers, four shops and two weeks of clicks
(`api/cmd/demoseed`). It runs only with the pretend Razorpay.

1. Open http://localhost:8080 and sign in as `chai@example.com` with `demo password` to see ads and lift results, or as `dukaan@example.com` for the shops. The other advertisers are `khel`, `safar`, `pustak`, `gully` and `mitti`. Or create your own: the email with the confirmation link is at http://localhost:8025.
2. Add money and create a campaign.
3. Open http://localhost:8080/admin.html with the `ADMIN_TOKEN` from `.env` and add a website. Use the domain `localhost` for a page you serve yourself, and paste the HTML it gives you into that page.

## The one-page demo

`node showcase/build.js` writes `showcase/dist/index.html`, a single file to open or
send. It holds browser copies of the review, matching and auction rules;
`node showcase/check.js` compares the review rules with the Go code and the auction
and prediction with the Rust test cases. Its data comes from
`demoseed`, through `showcase/export.sh`.

## Rewards, limits and lift tests

- **Which ad wins.** Bid × predicted click rate. Campaigns seen fewer than 500 times get 5% of requests between them at the floor price, so a new ad is not starved. `EXPLORE_PERCENT` on the ad server changes that.
- **Rewards.** An ad can promise a reward. The code never travels with the ad: it appears after a recorded click, from one shared code or a list where each code goes to one shopper.
- **Daily limit.** One shopper sees a campaign 3 times a day unless the advertiser sets another number. Copies of the ad server learn of each other's views within about two seconds, so the limit can be passed by a view or two in that time.
- **Even pacing.** A campaign spends no faster than the day passes, plus a tenth of its budget. Advertisers can turn it off.
- **Lift tests.** An advertiser can hold an ad back from a share of shoppers. Both groups are written down when the ad wins the auction. The advertiser's server sends its sales to `POST /api/conversions`, and the results compare buyers in the two groups over seven days, with a 95% range. With fewer than 10 buyers in a group it says that it is too early.
- **Shopper ids.** Limits work best, and lift tests only, when the shop says who the shopper is in a [signed token](#telling-hoarding-who-the-shopper-is) and the advertiser sends the same id with its sales. The id is the SHA-256 of the phone number. The platform keeps only a keyed hash of that, made with `SHOPPER_SECRET`, and deletes lift and sales records after 180 days. Such ids are still personal data, so check consent under India's DPDP Act before using them.

## Websites run by their owners

Any account can add a website at `/sites.html`. The owner proves the domain with a
DNS TXT record, then chooses brands, blocks ads by regex, sets a smallest order
value, stops ads at any time, and sees what each order showed and earned.

### Telling Hoarding who the shopper is

The ad server is open to everyone, so it believes nothing about a shopper that comes
from the page. The shop's own server signs a short-lived token with the shop's key,
which the owner sees on `/sites.html`, and prints it into `data-ad-token`. Any JWT
library can do it. In Node:

```js
const { createHash, createHmac } = require("node:crypto");
const b64 = (x) => Buffer.from(x).toString("base64url");

function adToken(key, phone, agreed, order, rupees) {
  const claims = {
    sub: createHash("sha256").update(phone).digest("hex"), // phone such as +919876543210
    exp: Math.floor(Date.now() / 1000) + 600,              // at most 15 minutes ahead
    personal: agreed,                                      // may past orders choose the ad?
    order, amount: rupees,
  };
  const body = b64('{"alg":"HS256","typ":"JWT"}') + "." + b64(JSON.stringify(claims));
  return body + "." + createHmac("sha256", key).update(body).digest("base64url");
}
```

Without a token the page still gets an ad, and the daily limit follows the browser
for a day instead of the shopper.

A signature proves which shop sent an id, not that the shopper agreed, and anyone can
run a shop here. So a shop's tokens reach only what happened in that shop, until an
admin has looked at it and marked it as checked.

## Where regex is used

- **Page targeting.** Advertisers write patterns for pages to show on or avoid. Go checks them on save and Rust runs them on each request (`adserver/src/targeting.rs`).
- **Ad review.** Patterns refuse claims such as "guaranteed returns" or "पैसा डबल", and hold phone numbers or shortened links for a person (`api/internal/policy/policy.go`). Styled letters, invisible characters and spellings such as "gu@r4nteed" are undone first. Admins add their own rules on the admin page, try them on running ads first, and need no new release. They cannot catch everything, so look at ads yourself too.
- **Website owners' wishes.** Each website can have patterns for ads it does not want.
- **Speed.** All campaigns' patterns are checked in one pass over the page address, 256 at a time.
- **Bots and devices.** Patterns on the browser's user agent (`adserver/src/targeting.rs`).
- **Input checks.** Emails, domains, GST numbers and Razorpay ids, in Go and in the database.

Both regex engines run in linear time, so an advertiser's pattern cannot hang the servers.

## How the money works

- Amounts are whole paise. Wallets change only through the database functions in `api/internal/store/`, and each change has a ledger row. Balances are compared with the ledger every minute.
- A top-up is credited once, whether the browser, a webhook, a repeated webhook or the background check reports it first. The background check asks Razorpay about unconfirmed orders for about a day and a half.
- A refund made in the Razorpay dashboard is taken out of the wallet.
- A click is charged only if the ad was seen, the visitor is not a bot and has not had a paid click on that campaign in the last hour, and both wallet and daily budget cover it. Days follow Indian time.
- The website owner gets a share of each paid click, 70% unless you set another. Send the money from your bank, then record the transfer on the admin page.
- The winner of an auction pays just enough to beat the next advertiser, never more than its bid.

## Fake clicks

A shop earns from every click, so some will try to make them. Beyond the click rules above:

- **Earnings wait seven days** before they can be paid out.
- **A new shop can bring in ₹1,000 of paid clicks a day** in its first 30 days, until an admin has checked it. Clicks after that cost the brand nothing.
- **A shop with far too many clicks is put on hold.** Every five minutes each shop's click rate of the last day is compared with the rate in all other shops. If even the lowest rate that fits its numbers is over three times theirs, its ads and payouts stop, its owner gets an email, and an alert fires. Only an admin can release it.
- **Brands get their money back.** For a held shop, an admin can undo every paid click of the last seven days. The shop's share goes too, and clicks that are already invoiced get a credit note.
- **The model does not learn from them.** Undone clicks, and everything in a held shop, are left out of training.

This stops the cheap kind of fraud. Someone with many real phones who keeps the click
rate believable gets past it, for as long as they stay under those limits.

## GST

Fill in the three `SELLER_` settings once the business has a GST number. Then 18%
is added on top of each top-up, split into CGST and SGST or charged as IGST by
state. Every top-up gets a receipt voucher, every refund a refund voucher, fake clicks
that were invoiced a credit note, and
each finished month with clicks one tax invoice, all with unbroken numbers.

Have a chartered accountant check these before you charge real customers. Ask
about signatures on documents, refunds of money that was already spent, e-invoicing,
and TDS and GST on payouts to website owners. Set GST up before the first real
top-up: money added earlier carried no tax, but clicks paid from it would be invoiced.

## Going live

You need a server with Docker, two domain names pointing to it (one for the
dashboard, one for ads), a Razorpay account and an SMTP mail account.

1. In the Razorpay dashboard, turn on automatic capture and create API keys. Do everything below with test keys (`rzp_test_`) first.
2. Add a webhook to `https://DASHBOARD-DOMAIN/api/razorpay/webhook` for `payment.captured`, `order.paid` and `refund.processed`, with a random secret.
3. Make `.env` with `sh ops/make-env.sh`, which also creates random secrets. In it, set the three `RAZORPAY_` keys, both `https://` addresses, the mail settings, the `SELLER_` settings if you have a GST number, and the last three lines. Delete `RAZORPAY_BASE_URL`, `RAZORPAY_CHECKOUT_JS` and `SMTP_INSECURE`. Never put `.env` in git.
4. Use secrets that no other server has. `POSTGRES_PASSWORD`, `ADMIN_TOKEN`, `TOKEN_SECRET` and `SHOPPER_SECRET` each need their own, such as from `openssl rand -hex 32`. Both servers refuse to start with the example values.
5. `docker compose -f docker-compose.yml -f docker-compose.prod.yml up -d --build`
6. Add money, refund it from the Razorpay dashboard, and check that the wallet follows both times.
7. Switch to live keys. The API refuses to start with live keys while any demo setting is left.

## Running it

- **Backups.** Every day a copy is saved in `backups/`, restored into a scratch database and checked against the ledger. Copies older than 14 days go. They stay on the same server, so also copy the folder somewhere else every day. Restore with `pg_restore --clean --if-exists -d ads FILE`.
- **Alerts.** Prometheus checks `ops/alerts.yml`. Open it with `ssh -L 9090:localhost:9090 SERVER`. It does not message anyone until you connect an Alertmanager.
- **Logs.** `docker compose logs api adserver`, in JSON.
- **Admin.** Everyone who works on it shares one token. Changes are kept in the `audit_log` table with time and address.
- **Speed.** With 1,000 campaigns, each with three regex patterns, one ad server answered about 9,100 ad requests a second, 99% within 9 ms, on a 4-core test machine that also ran the database and the load generator. When every shopper had a history to use, it was about 7,700 a second, 99% within 10 ms.
- **More copies.** The API and ad server can run in several copies. Their rate limits count per copy.

## Recommendations

A shopper's past orders and clicks change which ad they get. The model learns
patterns such as "people who ordered plants click candles more, and cricket bats
less". It reads four things:

- the shop they are ordering from now, which needs no shopper id
- the shops they ordered from in the last 60 days, and how many times
- the ads they clicked
- the ads they saw and did not click

These change the click chance of each ad, and the auction does the rest, so a
better match wins more often but never skips the auction. A new view or click counts
within about two seconds. The model itself is trained once a day.

**Consent and deletion**

- History is used and learned from only when the shop's signed token says `personal: true`, which it may do only if the shopper agreed. Without it the shopper gets the same ad as everyone else.
- History from other shops is used only between shops that an admin has checked. Their question to the shopper must say that orders in other shops count.
- An ad picked this way says "Ad, picked using your past orders".
- Sales that brands report are never used, so no brand's customer list helps another brand.
- A pattern is learned only from 20 or more different shoppers.
- `POST /api/admin/shoppers/forget` with `{"shopper": "SHA-256 of the phone number"}` removes a shopper's id from views, lift tests, sales and rewards. Views and clicks stay without a name, because money moved on them. Database backups keep the id until they are deleted after 14 days.

**Does it help?** Training compares the model with and without history on newer data
it has not seen, and uses history only if it predicts better. In the made-up data the
true tastes are known, so the ads it picks can be scored too:

| Made-up data | Clicks | Worth to brands (bid × click) | Paid by brands |
| --- | --- | --- | --- |
| 23,000 views, as in the demo | +3% | +7% | −6% |
| 92,000 views | +8% | +10% | +6% |

With little data the shops can earn less: a better matched ad beats the next one more
easily, and in a second-price auction it then pays less for each click. These numbers
say nothing about real shoppers. Before relying on it, compare two groups of real
shoppers, one with recommendations and one without. That comparison is not built.

## Click prediction

The `train` service learns once a day from the last 30 days. It needs 2,000 views
and 50 clicks, and saves a model only if it beats the average click rate on newer
data it has not seen. The ad server picks up a new model within seconds. Until
then every ad is treated as equally likely to be clicked.

## Not built

Sending payouts automatically, separate admin accounts, a page where shoppers delete
their own data, a live comparison of recommendations on and off, and signals from the
browser that tell people from scripts.

## Tests

```sh
(cd adserver && cargo test && cargo build --release)
(cd api && go test ./...)
(cd ml && pip install -r requirements.txt && python -m unittest)
# Needs an empty throwaway Postgres database:
(cd api && DATABASE_URL=... ADSERVER_BIN=$PWD/../adserver/target/release/adserver go test -count=1 -tags e2e ./tests)
```
