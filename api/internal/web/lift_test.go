package web

import (
	"encoding/json"
	"math"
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
		math.Abs(l.Low-0.995) > 0.01 || math.Abs(l.High-3.005) > 0.01 {
		t.Errorf("%+v %d", l, *l.PaisePerExtraSale)
	}
}
