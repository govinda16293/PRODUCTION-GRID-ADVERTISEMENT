package web

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"testing"
)

func TestShopperContract(t *testing.T) {
	b, err := os.ReadFile("../../../contracts/shopper.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Secret string
		Cases  []struct{ Shopper, Hash string }
		Token  struct {
			Shop, Key string
			Version   int
		} `json:"shop_token"`
	}
	if err := json.Unmarshal(b, &f); err != nil || len(f.Cases) == 0 {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		if got := hashShopper(f.Secret, c.Shopper); got != c.Hash {
			t.Errorf("%s: got %s, want %s", c.Shopper, got, c.Hash)
		}
	}
	if got := shopKey(f.Secret, f.Token.Shop, f.Token.Version); got != f.Token.Key {
		t.Errorf("shop key: got %s, want %s", got, f.Token.Key)
	}
}

func TestLift(t *testing.T) {
	for _, c := range []struct {
		shown, shownBought, held, heldBought int64
		want                                 string
	}{
		{0, 0, 0, 0, "too_early"},
		{1000, 40, 0, 0, "too_early"},
		{1000, 40, 250, 5, "too_early"}, // a large gap, but only five buyers behind it
		{8000, 480, 2000, 80, "more"},
		{8000, 320, 2000, 80, "no_difference_seen"},
		{8000, 320, 2000, 140, "fewer"},
	} {
		l := lift{Shown: c.shown, ShownBought: c.shownBought, Held: c.held, HeldBought: c.heldBought, SpentPaise: 1600_00}
		l.work()
		if l.Verdict != c.want {
			t.Errorf("%+v: got %s, want %s", c, l.Verdict, c.want)
		}
		if (l.PaisePerExtraSale != nil) != (c.want == "more") {
			t.Errorf("%+v: cost %v", c, l.PaisePerExtraSale)
		}
	}
	// 6% against 4%: 160 extra buyers for ₹1,600 is ₹10 each.
	l := lift{Shown: 8000, ShownBought: 480, Held: 2000, HeldBought: 80, SpentPaise: 1600_00}
	l.work()
	if math.Abs(l.ExtraPer100-2) > 1e-9 || math.Abs(l.ExtraBuyers-160) > 1e-9 || *l.PaisePerExtraSale != 10_00 ||
		math.Abs(l.Low-0.417) > 0.01 || math.Abs(l.High-3.583) > 0.01 {
		t.Errorf("%+v %d", l, *l.PaisePerExtraSale)
	}
}

// An ad that does nothing, looked at every day for two months, may be called good
// or bad at most 5 times out of 100. A plain 95% range does so far more often.
func TestLiftDailyLooks(t *testing.T) {
	const tests, days, shown, held, buys = 2000, 60, 200, 50, 0.04
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed seed, so that the test always gives the same answer
	bought := func(people int) (n int64) {
		for range people {
			if rng.Float64() < buys {
				n++
			}
		}
		return n
	}
	wrong, plain := 0, 0
	for range tests {
		var l lift
		called, calledPlain := false, false
		for range days {
			l.Shown, l.Held = l.Shown+shown, l.Held+held
			l.ShownBought, l.HeldBought = l.ShownBought+bought(shown), l.HeldBought+bought(held)
			l.work()
			if l.Verdict == "too_early" {
				continue
			}
			called = called || l.Verdict != "no_difference_seen"
			p, q := float64(l.ShownBought)/float64(l.Shown), float64(l.HeldBought)/float64(l.Held)
			calledPlain = calledPlain || math.Abs(p-q) > 1.96*math.Sqrt(p*(1-p)/float64(l.Shown)+q*(1-q)/float64(l.Held))
		}
		if called {
			wrong++
		}
		if calledPlain {
			plain++
		}
	}
	t.Logf("wrong calls: %.1f%%, with a plain range: %.1f%%", 100*float64(wrong)/tests, 100*float64(plain)/tests)
	if wrong > tests/20 || plain < tests/10 {
		t.Fail()
	}
}
