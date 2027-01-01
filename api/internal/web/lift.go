package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// hashShopper must match Signer::shopper in the ad server.
func hashShopper(secret, id string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("shopper\n" + id))
	return "s" + base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

// shopKey is what a shop signs its shopper tokens with. It must match
// Signer::shop_key in the ad server.
func shopKey(secret, shop string, version int) string {
	m := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(m, "shop key\n%s\n%d", shop, version)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

var (
	shopperPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	orderPattern   = regexp.MustCompile(`^[A-Za-z0-9_./#-]{1,64}$`)
)

// newConversionKey replaces any earlier key. It is shown once.
func (a *App) newConversionKey(w http.ResponseWriter, r *http.Request, advertiser string) error {
	key, hash := newToken()
	if _, err := a.db.Exec(r.Context(), `update advertisers set conversion_key_hash = $2 where id = $1`, advertiser, hash); err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]string{"key": key})
}

// addConversion takes one sale from an advertiser's own server. Sending the
// same order again changes nothing.
func (a *App) addConversion(w http.ResponseWriter, r *http.Request) error {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var advertiser string
	err := pgx.ErrNoRows
	if ok {
		err = a.db.QueryRow(r.Context(), `select id::text from advertisers where conversion_key_hash = $1`, hashToken(key)).Scan(&advertiser)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if !a.limits.admin.allow("sales " + a.clientIP(r)) {
			return errTooMany
		}
		return userError{http.StatusUnauthorized, "That sales key is not right"}
	}
	if err != nil {
		return err
	}
	var in struct {
		OrderID     string `json:"order_id"`
		Shopper     string `json:"shopper"`
		AmountPaise int64  `json:"amount_paise"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if !orderPattern.MatchString(in.OrderID) || !shopperPattern.MatchString(in.Shopper) || in.AmountPaise < 1 || in.AmountPaise > 1_00_00_000_00 {
		return bad("Send order_id, amount_paise, and shopper: the SHA-256 of the phone number, such as +919876543210, in small hex letters")
	}
	tag, err := a.db.Exec(r.Context(), `insert into conversions (advertiser_id, order_id, shopper_hash, amount_paise)
		values ($1, $2, $3, $4) on conflict do nothing`, advertiser, in.OrderID, hashShopper(a.cfg.ShopperSecret, in.Shopper), in.AmountPaise)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"new": tag.RowsAffected() == 1})
}

// lift compares shoppers who could see an ad with shoppers it was held back from.
type lift struct {
	Shown       int64 `json:"shown"`
	ShownBought int64 `json:"shown_bought"`
	Held        int64 `json:"held"`
	HeldBought  int64 `json:"held_bought"`

	// Extra buyers for every 100 shoppers in the ad's group, with the range that
	// holds the true value 95 times out of 100, however often it is looked at.
	ExtraPer100 float64 `json:"extra_per_100"`
	Low         float64 `json:"low"`
	High        float64 `json:"high"`
	ExtraBuyers float64 `json:"extra_buyers"`
	// "too_early", "more", "fewer" or "no_difference_seen"
	Verdict string `json:"verdict"`

	SpentPaise        int64  `json:"spent_paise"`
	PaisePerExtraSale *int64 `json:"paise_per_extra_buyer"`
}

// liftScale is about how large a lift usually is: one buyer for every 100
// shoppers. The range is tightest for lifts near it, and right for any.
const liftScale = 0.01

// liftMargin is how far the true difference may be from the measured one. The
// usual 1.96 standard errors hold for one look on a day chosen beforehand. People
// look every day and stop when they like the answer, which finds a difference
// that is not there far more often than 5 times out of 100. This is the margin of
// a mixture sequential probability ratio test, which holds for all looks together.
func liftMargin(variance float64) float64 {
	const scale = liftScale * liftScale
	return math.Sqrt(variance * (variance + scale) / scale * (2*math.Log(1/0.05) + math.Log((variance+scale)/variance)))
}

// work fills in the results. The range needs a few buyers and non-buyers in each
// group to be any good.
func (l *lift) work() {
	l.Verdict = "too_early"
	if l.Shown == 0 || l.Held == 0 {
		return
	}
	p, q := float64(l.ShownBought)/float64(l.Shown), float64(l.HeldBought)/float64(l.Held)
	l.ExtraPer100, l.ExtraBuyers = 100*(p-q), (p-q)*float64(l.Shown)
	if min(l.ShownBought, l.HeldBought, l.Shown-l.ShownBought, l.Held-l.HeldBought) < 10 {
		l.Low, l.High = -100, 100
		return
	}
	margin := liftMargin(p*(1-p)/float64(l.Shown) + q*(1-q)/float64(l.Held))
	l.Low, l.High = 100*(p-q-margin), 100*(p-q+margin)
	switch {
	case l.Low > 0:
		l.Verdict = "more"
		cost := int64(math.Round(float64(l.SpentPaise) / l.ExtraBuyers))
		l.PaisePerExtraSale = &cost
	case l.High < 0:
		l.Verdict = "fewer"
	default:
		l.Verdict = "no_difference_seen"
	}
}

// showLift counts a sale when it came within seven days after the shopper joined the test.
func (a *App) showLift(w http.ResponseWriter, r *http.Request, advertiser string) error {
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	var l lift
	err := a.db.QueryRow(r.Context(), `with c as (select id, advertiser_id from campaigns where id = $1 and advertiser_id = $2),
		p as (select l.held_back, l.first_at, exists (select 1 from conversions v where v.advertiser_id = c.advertiser_id
			and v.shopper_hash = l.shopper_hash and v.created_at between l.first_at and l.first_at + interval '7 days') as bought
			from lift_people l join c on c.id = l.campaign_id)
		select count(*) filter (where not held_back), count(*) filter (where not held_back and bought),
			count(*) filter (where held_back), count(*) filter (where held_back and bought),
			coalesce((select sum(k.price_paise) from clicks k join impressions i on i.id = k.impression_id
				join lift_people t on t.campaign_id = k.campaign_id and t.shopper_hash = i.shopper_hash
				where k.campaign_id = (select id from c) and k.billed and k.created_at >= t.first_at), 0)::bigint
		from p having exists (select 1 from c)`, id, advertiser).
		Scan(&l.Shown, &l.ShownBought, &l.Held, &l.HeldBought, &l.SpentPaise)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	l.work()
	return reply(w, http.StatusOK, l)
}
