package web

import (
	"math"
	"net/http"
)

// historyTest compares shoppers whose history helps to pick their ads with a
// random group whose history is left alone. Only views where there was a history
// to use count, in both groups.
type historyTest struct {
	On      group          `json:"on"`
	Off     group          `json:"off"`
	Numbers []historyCount `json:"numbers"`
}

type group struct {
	Shoppers int64 `json:"shoppers"`
	Views    int64 `json:"views"`
	Clicks   int64 `json:"clicks"`
}

// historyCount is what 1,000 views bring in each group. Low and High hold the
// true difference 95 times out of 100, however often it is looked at.
type historyCount struct {
	What    string  `json:"what"` // "clicks", or "worth", "paid" and "earned" in paise
	On      float64 `json:"on"`
	Off     float64 `json:"off"`
	Low     float64 `json:"low"`
	High    float64 `json:"high"`
	Verdict string  `json:"verdict"` // as in lift
}

// sums are over shoppers, for some amount x and their number of views v.
type sums struct{ x, xx, xv float64 }

// perView gives the amount for each view, and the variance of that. One person's
// views are alike, so the shopper is what counts as one observation, not the view.
func perView(s sums, v, vv float64) (rate, variance float64) {
	rate = s.x / v
	return rate, (s.xx - 2*rate*s.xv + rate*rate*vv) / (v * v)
}

func compare(what string, on, off sums, v, vv [2]float64, scale float64, enough bool) historyCount {
	c := historyCount{What: what, Verdict: "too_early"}
	if v[0] == 0 || v[1] == 0 {
		return c
	}
	p, pVar := perView(on, v[0], vv[0])
	q, qVar := perView(off, v[1], vv[1])
	c.On, c.Off = 1000*p, 1000*q
	if !enough || pVar+qVar <= 0 {
		return c
	}
	m := margin(pVar+qVar, scale)
	c.Low, c.High = 1000*(p-q-m), 1000*(p-q+m)
	c.Verdict = verdict(c.Low, c.High)
	return c
}

func (a *App) showHistoryTest(w http.ResponseWriter, r *http.Request) error {
	// Bots, repeats and fake clicks do not count, nor does a shop on hold.
	rows, err := a.db.Query(r.Context(), `with person as (
			select i.history_used as used, count(*)::float8 as v, count(k.impression_id)::float8 as c,
				coalesce(sum(a.bid_paise) filter (where k.impression_id is not null), 0)::float8 as w,
				coalesce(sum(k.price_paise) filter (where k.billed), 0)::float8 as p,
				coalesce(sum(e.amount_paise), 0)::float8 as e
			from impressions i join campaigns a on a.id = i.campaign_id join slots s on s.id = i.slot_id
			join publishers b on b.id = s.publisher_id and b.held_at is null
			left join clicks k on k.impression_id = i.id and k.reason not in ('bot', 'repeat_visitor', 'bad_price', 'fraud')
			left join publisher_ledger e on e.ref = k.impression_id::text and e.kind = 'earning'
			where i.history_used is not null and i.shopper_hash is not null group by i.history_used, i.shopper_hash)
		select used, count(*), sum(v), sum(v * v), sum(c), sum(c * c), sum(c * v), sum(w), sum(w * w), sum(w * v),
			sum(p), sum(p * p), sum(p * v), sum(e), sum(e * e), sum(e * v) from person group by used`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var people [2]group
	var v, vv [2]float64
	var s [2][4]sums
	for rows.Next() {
		var used bool
		var n int64
		var x [14]float64
		to := []any{&used, &n}
		for i := range x {
			to = append(to, &x[i])
		}
		if err := rows.Scan(to...); err != nil {
			return err
		}
		g := 1
		if used {
			g = 0
		}
		v[g], vv[g] = x[0], x[1]
		for i := range s[g] {
			s[g][i] = sums{x[2+3*i], x[3+3*i], x[4+3*i]}
		}
		people[g] = group{n, int64(x[0]), int64(x[2])}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	out := historyTest{On: people[0], Off: people[1]}
	enough := min(people[0].Clicks, people[1].Clicks) >= 10
	// The scales are about how large a difference could be: half a click for every
	// 100 views, and a paisa for each view.
	for i, what := range []string{"clicks", "worth", "paid", "earned"} {
		scale := 1.0
		if what == "clicks" {
			scale = 0.005
		}
		out.Numbers = append(out.Numbers, compare(what, s[0][i], s[1][i], v, vv, scale, enough))
	}
	return reply(w, http.StatusOK, out)
}

// margin is how far a measured difference may be from the true one. The usual
// 1.96 standard errors hold for one look on a day chosen beforehand. People look
// every day and stop when they like the answer, which finds a difference that is
// not there far more often than 5 times out of 100. This is the margin of a
// mixture sequential probability ratio test, which holds for all looks together.
// It is tightest for differences near `scale`, and right for any.
func margin(variance, scale float64) float64 {
	scale *= scale
	return math.Sqrt(variance * (variance + scale) / scale * (2*math.Log(1/0.05) + math.Log((variance+scale)/variance)))
}

func verdict(low, high float64) string {
	switch {
	case low > 0:
		return "more"
	case high < 0:
		return "fewer"
	}
	return "no_difference_seen"
}
