# Hoarding: an ad platform for payment success pages

After a shopper pays, the shop's payment success page shows one ad. The brand
pays only for a click, and the shop earns a share of it. Hoarding is the whole
system behind that: the brand's dashboard, the shop's page, the ad server, the
wallet and the click prediction.

It is an independent project made to show Razorpay. It is not made by or linked
to Razorpay. "Hoarding" is a placeholder name, and all the shops, ads and sales in
the demo are made up.

Project by [govinda16293](https://github.com/govinda16293).

**All data is made up, and there has been no live traffic.** What I most wanted to get
right: telling a brand how many sales the ad *caused*, not only how many clicks it got
([lift tests](#rewards-limits-and-lift-tests)), and picking ads from past orders only
for shoppers who agreed ([recommendations](#recommendations)).

- [What it does](#what-it-does)
- [Choices and trade-offs](#choices-and-trade-offs)
- [How it works](#how-it-works)
- [How fast it is](#how-fast-it-is)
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

## Choices and trade-offs

| What I chose | What it costs | Why |
| --- | --- | --- |
| Postgres holds everything, and ad servers keep a copy in memory that is two seconds old | Each ad server holds all campaigns and recent shopper histories, so memory grows with both | Choosing an ad never waits for the database, and there is one system to run and back up |
| A click is charged in one database transaction that locks the brand and then the shop | Clicks for one brand, or in one shop, go through one at a time | Wallets, budgets and the ledger can never disagree, even with clicks at the same moment |
| Second-price auction on bid × predicted click rate | With few brands the winner often pays the floor price, and shops earn less | A brand can bid what a click is worth to it, without guessing what others bid |
| Logistic regression, trained once a day | It cannot learn that three things matter together, and a new ad waits a day | 20 lines of Rust run it in microseconds, every weight can be read, and training takes seconds |
| Regex for ad review | It knows words, not meaning | A decision is instant, can be explained to the brand, and a new rule needs no release |
| Lift tests hold the ad back from shoppers who would have won it | The brand pays with sales it might have had | Clicks say who noticed an ad. Only a comparison says what it caused |

**What I would change at a payment company's scale**

- **Views through a queue.** Each view is one row in Postgres now. At thousands of views a second they belong in a log such as Kafka, written in batches, with reports from a column store. Clicks stay in Postgres, because money moves on them.
- **Shopper histories in a shared store** such as Redis or Valkey, looked up once for each request, instead of a copy in every ad server.
- **Budgets split between ad servers** in small parts, so a popular brand's row is not locked for each click.
- **No shopper ids from shops at all.** A payment company already knows who paid. It can sign the page itself, and ask for consent once, in checkout.
- **Recommendations proven first.** So far they are measured only on made-up shoppers.

Razorpay runs a real product here, [Engage Ad Max](https://razorpay.com/engage/ad-max/faq-merchants/),
and its engineers have written about
[their ad network](https://engineering.razorpay.com/inside-razorpays-ad-network-from-offline-campaigns-to-real-time-ad-serving-ad64dcb8599c).
Hoarding has had no live traffic, so it is a study of the same problem and not a rival.

## How it works

1. The payment success page loads one script, which asks the ad server for an ad.
2. The ad server checks every campaign's regex patterns in one pass, then the shop's rules, the shopper's daily limit and the budget.
3. The remaining ads meet in an auction. The answer carries a sealed ticket with the price, which nobody else can read or change.
4. The view is counted once half the ad is on screen.
5. A click charges the brand once, credits the shop, shows the reward code if there is one, and opens the brand's page.
6. Once a day, Python learns from past orders, views and clicks which ads suit whom, and the ad server picks up the new model.

| Part | Language | What it does |
| --- | --- | --- |
| `api/` | Go | Accounts, wallet, Razorpay, campaigns, reports, dashboard |
| `adserver/` | Rust | Picks the ad, counts views, charges for clicks |
| `ml/` | Python | Trains the click prediction and recommendation model. Never runs while an ad is served |
| `ops/` | Config | HTTPS, alerts and database backups |
| `load/` | JavaScript | Speed test with k6 |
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
- **Lift tests.** An advertiser can hold an ad back from a share of shoppers. Both groups are written down when the ad wins the auction. The advertiser's server sends its sales to `POST /api/conversions`, and the results compare buyers in the two groups over seven days, with a 95% range. The range is made for people who look every day and stop when they like the answer: an ad that does nothing is called good or bad in under 2 of 100 tests that way, against 27 of 100 with the usual range. With fewer than 10 buyers in a group it says that it is too early.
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
- **Scams and restricted goods.** Ads are refused when they read like a fake bank message ("your KYC has expired"), ask for an OTP, offer a loan without checks, or sell betting, real-money games, alcohol, tobacco or disease cures. Loans, investments, income promises and government names wait for a person. These lists follow common Indian ad rules, but a lawyer has not checked them.
- **Pictures.** No pattern can read one, so every ad with a picture waits for a person. Pictures are stored here under the hash of the file, so a reviewed one cannot be swapped.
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
- **Admin.** `ADMIN_TOKEN` is the owner's. The owner gives each other person a token of their own on the admin page, and can take it back. The page lists the latest changes with who made them. The `audit_log` table keeps them all, with the address they came from.
- **Speed.** See [how fast it is](#how-fast-it-is).
- **More copies.** The API and ad server can run in several copies. Their rate limits count per copy.

## How fast it is

`load/run.sh` measures it with [k6](https://k6.io): 1,000 campaigns with three regex
patterns each, a trained model, and 32 users who each ask again as soon as they get an
answer. One run on 1 January 2027, 15 seconds for each row:

| What | A second | Step | Half within | 99% within |
| --- | --- | --- | --- | --- |
| Choosing an ad, shopper not known | 14,362 | ad | 1.8 ms | 8.0 ms |
| Choosing an ad from the shopper's history | 10,409 | ad | 2.3 ms | 10.5 ms |
| An ad, then counting it as seen | 3,049 | ad | 2.4 ms | 12.7 ms |
| | | view | 6.1 ms | 18.4 ms |
| An ad, its view, and a charged click | 979 | ad | 0.7 ms | 3.0 ms |
| | | view | 8.9 ms | 14.6 ms |
| | | click | 18.0 ms | 73.4 ms |

What that does and does not say:

- k6, the ad server and Postgres shared one 4-core virtual machine, with no network between them. It is not a production figure, and the answer times include waiting for a busy processor.
- Choosing an ad uses only memory. Views and clicks write to Postgres, so they are the real limit.
- Clicks are the slowest because most of them went to a few winning brands, and one brand's clicks are charged one at a time.
- All 507,103 answers were checked, and every wallet matched its ledger afterwards.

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
- An ad says "Ad, picked using your past orders" when the history raised its chance, or is why it won.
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
shoppers, one with recommendations and one without.

**On and off, side by side.** That comparison runs from the start. Shoppers with a
history are split at random, and it is used for only half of them (`HISTORY_PERCENT`).
The admin page compares clicks, worth to brands, money paid and shop earnings for
every 1,000 views. It counts shoppers, not views, because one person's views are
alike, and its ranges hold for people who look every day. Set `HISTORY_PERCENT=100`
once it says that history helps, or 0 if it does not.

**Memory.** Each ad server keeps the histories of the 200,000 shoppers seen last
(`HISTORY_SHOPPERS`), and a shopper's last 50 views. A new server reads them one day
at a time.

## Click prediction

The `train` service learns once a day from the last 30 days. It needs 2,000 views
and 50 clicks, and saves a model only if it beats the average click rate on newer
data it has not seen. The ad server picks up a new model within seconds. Until
then every ad is treated as equally likely to be clicked.

Beating the average is easy, so each run also reports a harder test: counting past
clicks for each ad in each shop on each device, with no model. Lower is better:

| On the demo data (log loss) | |
| --- | --- |
| The average click rate | 0.2039 |
| Counting for each ad, shop and device | 0.1960 |
| The model without histories | 0.1961 |
| The model with histories | 0.1947 |

So on this data most of the gain is there for anyone who counts. Without histories
the model only ties with that, and histories add a little. They are also what the
demo data was made to show, so only real shoppers can settle it. `beats_counting` in the `train` log says how it went.

## Not built

Sending payouts automatically, a page where shoppers delete
their own data, and signals from the browser that tell people from scripts.

## Tests

```sh
(cd adserver && cargo test && cargo build --release)
(cd api && go test ./...)
(cd ml && pip install -r requirements.txt && python -m unittest)
# Needs an empty throwaway Postgres database:
(cd api && DATABASE_URL=... ADSERVER_BIN=$PWD/../adserver/target/release/adserver go test -count=1 -tags e2e ./tests)
```

GitHub Actions runs these on every push, with golangci-lint and clippy. It also looks
for known holes in the libraries (govulncheck, cargo-audit, pip-audit) and for secrets
in any commit (gitleaks), once more every Monday.
