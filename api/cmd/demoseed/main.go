// Command demoseed fills an empty demo database with made-up shops, ads and two
// weeks of made-up views, clicks and payments. The same data comes out each time,
// apart from the dates. It refuses to run outside the demo.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"adplatform/api/internal/policy"
	"adplatform/api/internal/store"
)

const (
	password = "demo password"
	days     = 14
	people   = 4500 // shoppers who come back
	floor    = 100
	share    = 7000
)

type advert struct {
	shop, email, title, body    string
	bid, budget, topup, quality int64 // quality is the made-up click rate in 1/10000
	include, exclude            []string
	reward, code                string
	holdout                     int   // percent of shoppers in the lift test who do not get the ad
	buys, buysAnyway            int64 // made-up buyers in 10000 shoppers, with the ad and without it
	id                          uuid.UUID
	owner                       uuid.UUID
}

var adverts = []*advert{
	{shop: "Chai Baksa", email: "chai", title: "Assam chai, first box ₹99", body: "Fresh from the garden. Free delivery on your first order.", bid: 900, budget: 900_00, topup: 15000_00, quality: 700,
		reward: "Free masala tin with your first box", holdout: 20, buys: 760, buysAnyway: 280},
	{shop: "Khel Ghar", email: "khel", title: "Cricket bats from ₹1,499", body: "English and Kashmir willow, knocked in and ready to play.", bid: 1400, budget: 1200_00, topup: 18000_00, quality: 450, reward: "₹150 off any bat", code: "BALLA150", include: []string{`[?&]cat=(sports|books|mobile)(&|$)`}},
	{shop: "Safar Bags", email: "safar", title: "Cabin bags with a 5 year warranty", body: "Light, tough and made to fit the overhead bin.", bid: 3000, budget: 1500_00, topup: 24000_00, quality: 200, holdout: 20, buys: 300, buysAnyway: 290, include: []string{`[?&]amount=\d{4,}`}},
	{shop: "Pustak Adda", email: "pustak", title: "Buy 2 books, get 1 free", body: "Hindi, English and Punjabi titles, sent the same day.", bid: 700, budget: 750_00, topup: 12000_00, quality: 500},
	{shop: "Gully Kicks", email: "gully", title: "Sneakers under ₹1,999", body: "New drops every Friday. Easy size exchange.", bid: 1600, budget: 1200_00, topup: 18000_00, quality: 300, exclude: []string{`[?&]cat=(kitchen|garden)(&|$)`}},
	{shop: "Mitti Diya", email: "mitti", title: "Hand-poured candles, ₹249", body: "Made by a women's collective in Jaipur.", bid: 1000, budget: 750_00, topup: 12000_00, quality: 400, include: []string{`[?&]cat=(garden|kitchen|fashion)(&|$)`}},
}

type website struct {
	name, domain, cat string
	block             []string
	perDay            int
	id, slot          uuid.UUID
}

var websites = []*website{
	{name: "Suti Kurta", domain: "suti-kurta.example", cat: "fashion", block: []string{`sneakers?|kurtas?`}, perDay: 390},
	{name: "Phone Wala", domain: "phone-wala.example", cat: "mobile", block: []string{`phones?|mobiles?`}, perDay: 510},
	{name: "Harit Plants", domain: "harit-plants.example", cat: "garden", perDay: 240},
	{name: "Rasoi Steel", domain: "rasoi-steel.example", cat: "kitchen", block: []string{`warranty`}, perDay: 300},
}

// Made-up kinds of shopper: how often they order from each shop, and how much
// more or less than others they click each brand's ads.
type kind struct{ orders, likes map[string]float64 }

var kinds = []kind{
	{map[string]float64{"mobile": 1, "fashion": 0.35, "garden": 0.1, "kitchen": 0.1}, map[string]float64{"khel": 2.6, "gully": 2, "chai": 0.5, "mitti": 0.3, "pustak": 0.5, "safar": 0.6}},
	{map[string]float64{"mobile": 0.15, "fashion": 0.3, "garden": 1, "kitchen": 1}, map[string]float64{"khel": 0.3, "gully": 0.4, "chai": 1.5, "mitti": 2.6, "pustak": 0.6, "safar": 0.4}},
	{map[string]float64{"mobile": 0.5, "fashion": 0.2, "garden": 0.7, "kitchen": 0.2}, map[string]float64{"khel": 0.4, "gully": 0.4, "chai": 1, "mitti": 0.6, "pustak": 2.8, "safar": 0.5}},
	{map[string]float64{"mobile": 0.5, "fashion": 1, "garden": 0.1, "kitchen": 0.2}, map[string]float64{"khel": 0.5, "gully": 1.6, "chai": 0.6, "mitti": 0.5, "pustak": 0.5, "safar": 3}},
}

func id(kind, name string) uuid.UUID { return uuid.NewSHA1(uuid.NameSpaceURL, []byte(kind+":"+name)) }

func main() {
	if os.Getenv("RAZORPAY_KEY_ID") != "rzp_test_fake" {
		log.Fatal("demoseed runs only with the pretend Razorpay (RAZORPAY_KEY_ID=rzp_test_fake)")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return seed(ctx, tx) })
	if errors.Is(err, errNotEmpty) {
		log.Print("the database already has accounts, so nothing was added")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("demo data added. Sign in as chai@example.com (ads) or dukaan@example.com (websites) with %q", password)
}

var errNotEmpty = errors.New("not empty")

func seed(ctx context.Context, tx pgx.Tx) error {
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from advertisers`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errNotEmpty
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	today := time.Now().In(time.FixedZone("IST", 19800)).Truncate(time.Hour)
	first := time.Date(today.Year(), today.Month(), today.Day()-days, 0, 0, 0, 0, today.Location())

	var b pgx.Batch
	for i, a := range adverts {
		a.owner, a.id = id("advertiser", a.email), id("campaign", a.email)
		status, notes := policy.Review(a.title, a.body+"\n"+a.reward, "https://"+a.email+".example.com/", nil)
		if status != policy.Approved {
			return fmt.Errorf("%s: %s %v", a.title, status, notes)
		}
		b.Queue(`insert into advertisers (id, email, password_hash, company_name, created_at, email_verified_at) values ($1, $2, $3, $4, $5, $5)`,
			a.owner, a.email+"@example.com", string(hash), a.shop, first)
		b.Queue(`insert into campaigns (id, advertiser_id, name, title, body, landing_url, bid_paise, daily_budget_paise, include_url_patterns, exclude_url_patterns, review_status, created_at,
			reward_text, reward_shared_code, holdout_pct) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'approved', $11, $12, $13, $14)`, a.id, a.owner, "Always on", a.title, a.body,
			"https://"+a.email+".example.com/", a.bid, a.budget, list(a.include), list(a.exclude), first, a.reward, a.code, a.holdout)
		if a.reward != "" && a.code == "" {
			b.Queue(`insert into reward_codes (campaign_id, code) select $1, 'CHAI-' || upper(substr(md5(n::text), 1, 6)) from generate_series(1, 400) n on conflict do nothing`, a.id)
		}
		order, payment := fmt.Sprintf("order_demo%02d", i), fmt.Sprintf("pay_demo%02d", i)
		b.Queue(`insert into topups (order_id, advertiser_id, amount_paise, status, payment_id, created_at, paid_at) values ($1, $2, $3, 'paid', $4, $5, $5)`,
			order, a.owner, a.topup, payment, first)
		b.Queue(`insert into ledger (advertiser_id, kind, amount_paise, ref, created_at) values ($1, 'topup', $2, $3, $4)`, a.owner, a.topup, payment, first)
	}
	owner := id("advertiser", "dukaan")
	b.Queue(`insert into advertisers (id, email, password_hash, company_name, created_at, email_verified_at) values ($1, 'dukaan@example.com', $2, 'Four Shops', $3, $3)`,
		owner, string(hash), first)
	for _, w := range websites {
		w.id, w.slot = id("website", w.domain), id("slot", w.domain)
		b.Queue(`insert into publishers (id, name, domain, share_bps, block_patterns, created_at, owner_id, checked) values ($1, $2, $3, $4, $5, $6, $7, true)`,
			w.id, w.name, w.domain, share, list(w.block), first, owner)
		b.Queue(`insert into slots (id, publisher_id, name, floor_paise) values ($1, $2, 'Payment success page', $3)`, w.slot, w.id, floor)
	}
	if err := views(&b, first); err != nil {
		return err
	}
	b.Queue(`update advertisers a set balance_paise = (select coalesce(sum(amount_paise), 0) from ledger where advertiser_id = a.id)`)
	b.Queue(`update publishers p set balance_paise = (select coalesce(sum(amount_paise), 0) from publisher_ledger where publisher_id = p.id)`)
	b.Queue(`insert into site_days select s.publisher_id, (k.created_at at time zone 'Asia/Kolkata')::date, sum(k.price_paise) from clicks k
		join impressions i on i.id = k.impression_id join slots s on s.id = i.slot_id where k.billed group by 1, 2`)
	b.Queue(`insert into daily_spend select campaign_id, (created_at at time zone 'Asia/Kolkata')::date, sum(price_paise) from clicks where billed group by 1, 2`)
	return tx.SendBatch(ctx, &b).Close()
}

func list(s []string) []string { return append([]string{}, s...) }

// views plays two weeks of shoppers through the same rules as the ad server:
// page patterns, the website's block patterns, then a second-price auction.
func views(b *pgx.Batch, first time.Time) error {
	rng := rand.New(rand.NewPCG(7, 27))
	orders := 0
	type test struct{ who, advert int }
	groups := map[test]bool{} // who is in a lift test, and whether the ad is held back
	for day := range days {
		spent := map[uuid.UUID]int64{}
		for _, w := range websites {
			block, err := policy.Compile(w.block)
			if err != nil {
				return err
			}
			count := int(float64(w.perDay) * (0.85 + 0.03*float64(day) + 0.2*rng.Float64()))
			for range count {
				hour := min(23, max(0, int(15+5*rng.NormFloat64())))
				at := first.AddDate(0, 0, day).Add(time.Duration(hour)*time.Hour + time.Duration(rng.IntN(3600))*time.Second)
				page := fmt.Sprintf("https://%s/order/success?cat=%s&amount=%d", w.domain, w.cat, 199+int(math.Abs(rng.NormFloat64())*1400))
				device, boost := "mobile", 1.2
				if rng.IntN(5) == 0 {
					device, boost = "desktop", 0.35
				}

				orders++
				who := rng.IntN(people)
				for rng.Float64() > kinds[who%len(kinds)].orders[w.cat] {
					who = rng.IntN(people)
				}
				// Four in five agreed to recommendations.
				likes, agreed := kinds[who%len(kinds)].likes, who/len(kinds)%5 != 0
				shopper, order := fmt.Sprintf("sdemo%d", who), fmt.Sprintf("DEMO-%05d", orders)
				var held *advert // the campaign that would have won, had it not stepped aside

			again:
				var best *advert
				place := 0
				var top, second float64
				for n, a := range adverts {
					in, err := policy.Compile(a.include)
					if err != nil {
						return err
					}
					out, err := policy.Compile(a.exclude)
					if err != nil {
						return err
					}
					if !policy.Matches(page, in, out) || a == held || !policy.Matches(a.title+"\n"+a.body+"\n"+a.reward, nil, block) || spent[a.id]+a.bid > a.budget {
						continue
					}
					// Some noise, as if the click model were still learning.
					score := float64(a.bid*a.quality) * (0.6 + 0.8*rng.Float64())
					if score > top {
						best, place, top, second = a, n, score, top
					} else {
						second = max(second, score)
					}
				}
				if best == nil {
					continue
				}
				if best.holdout > 0 && held == nil {
					back, known := groups[test{who, place}]
					if !known {
						back = rng.IntN(100) < best.holdout
						groups[test{who, place}] = back
						b.Queue(`insert into lift_people values ($1, $2, $3, $4)`, best.id, shopper, back, at)
					}
					rate := best.buys
					if back {
						rate = best.buysAnyway
					}
					if !known && rng.Int64N(10000) < rate {
						b.Queue(`insert into conversions values ($1, $2, $3, $4, least($5, now()))`, best.owner, "SALE-"+order, shopper,
							9900+100*rng.Int64N(900), at.Add(time.Duration(1+rng.IntN(600))*time.Minute))
					}
					if back {
						held = best
						goto again
					}
				}
				price := min(best.bid, max(floor, int64(math.Ceil(float64(best.bid)*second/top))))
				var raw [16]byte
				for i := range raw {
					raw[i] = byte(rng.UintN(256))
				}
				view, err := uuid.FromBytes(raw[:])
				if err != nil {
					return err
				}
				visitor := fmt.Sprintf("demo%d", rng.IntN(1_000_000))
				b.Queue(`insert into impressions values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, view, best.id, w.slot, price, visitor, device, hour, at, shopper, order, agreed)
				if rng.Float64() > float64(best.quality)/10000*boost*likes[best.email] {
					continue
				}
				if rng.IntN(12) == 0 {
					b.Queue(`insert into clicks values ($1, $2, false, 'bot', $3, $4, $5)`, view, best.id, price, visitor, at)
					continue
				}
				spent[best.id] += price
				b.Queue(`insert into clicks values ($1, $2, true, 'billed', $3, $4, $5)`, view, best.id, price, visitor, at)
				b.Queue(`insert into ledger (advertiser_id, kind, amount_paise, ref, created_at) values ($1, 'click', $2, $3, $4)`, best.owner, -price, view.String(), at)
				b.Queue(`insert into publisher_ledger (publisher_id, kind, amount_paise, ref, created_at) values ($1, 'earning', $2, $3, $4)`, w.id, price*share/10000, view.String(), at)
			}
		}
	}
	return nil
}
