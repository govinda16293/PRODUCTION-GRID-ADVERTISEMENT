package web

import (
	"math"
	"testing"
)

// Two shoppers with 2 and 4 views and 1 click each: 1/3 of a click for each view.
func TestPerView(t *testing.T) {
	rate, variance := perView(sums{2, 2, 6}, 6, 20)
	want := 2.0 / 9 / 36 // (1 - 2/3)² + (1 - 4/3)², over the views squared
	if math.Abs(rate-1.0/3) > 1e-12 || math.Abs(variance-want) > 1e-12 {
		t.Errorf("%v %v, want variance %v", rate, variance, want)
	}
}

func TestCompare(t *testing.T) {
	// 10,000 shoppers with one view each, so a click rate behaves like a share.
	of := func(clicks float64) sums { return sums{clicks, clicks, clicks} }
	n := [2]float64{10_000, 10_000}
	for _, c := range []struct {
		on, off float64
		enough  bool
		want    string
	}{{600, 400, true, "more"}, {400, 600, true, "fewer"}, {510, 500, true, "no_difference_seen"}, {600, 400, false, "too_early"}} {
		got := compare("clicks", of(c.on), of(c.off), n, n, 0.005, c.enough)
		if got.Verdict != c.want || got.On != c.on/10 || got.Off != c.off/10 {
			t.Errorf("%+v: %+v", c, got)
		}
	}
	if got := compare("clicks", sums{}, sums{}, [2]float64{}, [2]float64{}, 1, true); got.Verdict != "too_early" {
		t.Errorf("%+v", got)
	}
}
