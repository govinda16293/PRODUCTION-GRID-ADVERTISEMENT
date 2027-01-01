"""Run with: python -m unittest. The click data here is made up."""

import json
import math
import pathlib
import unittest

import numpy as np

import train
from train import Past, View

CONTRACT = json.loads((pathlib.Path(__file__).parent.parent / "contracts" / "ctr.json").read_text())


def predict(model, campaign, slot, device, hour, past=Past()):
    x = train.features(campaign, slot, device, hour) | train.history(campaign, past)
    z = model["intercept"] + sum(model["weights"].get(k, 0.0) * n for k, n in x.items())
    return 1 / (1 + math.exp(-z))


def views(n, rate, seed=1, start=0):
    rng = np.random.default_rng(seed)
    out = []
    for i in range(n):
        c, d, at = rng.choice(["good", "poor"]), rng.choice(["mobile", "desktop"]), start + i * 60.0
        out.append(View(at, str(c), "s1", str(d), int(rng.integers(24)), at + 5 if rng.random() < rate(c, d) else None))
    return out


ADS = ["bat", "candle", "book"]
SHOPS = ["phones", "plants", "steel"]


def chance(taste, ad):
    return 0.12 if ad == taste else 0.02


def shoppers(n, people=1500, seed=3, agree=True):
    """Each person likes one kind of ad, and mostly orders from the shop that goes with it."""
    rng = np.random.default_rng(seed)
    taste = rng.integers(3, size=people)
    out = []
    for i in range(n):
        who = int(rng.integers(people))
        shop = SHOPS[taste[who]] if rng.random() < 0.7 else SHOPS[rng.integers(3)]
        ad, at = ADS[rng.integers(3)], i * 60.0
        clicked = rng.random() < chance(ADS[taste[who]], ad)
        out.append(View(at, ad, shop, "mobile", 12, at + 5 if clicked else None, f"p{who}" if agree else None, str(i)))
    return out, taste


class TrainTest(unittest.TestCase):
    def test_contract_with_ad_server(self):
        for c in CONTRACT["cases"]:
            past = Past(frozenset(c.get("bought", {}).items()), *(frozenset(c.get(k, [])) for k in ("clicked", "passed")))
            got = predict(CONTRACT["model"], c["campaign"], c["slot"], c["device"], c["hour"], past)
            self.assertAlmostEqual(got, c["ctr"], places=9)

    def test_learns_which_ad_is_better(self):
        model, report = train.train(views(20000, lambda c, d: 0.08 if c == "good" else 0.01))
        self.assertEqual(report["result"], "saved")
        self.assertAlmostEqual(predict(model, "good", "s1", "mobile", 12), 0.08, delta=0.025)
        self.assertLess(predict(model, "poor", "s1", "mobile", 12), 0.02)

    def test_counting_leans_on_the_group_around_it(self):
        seen = [View(0, "a", "s1", "mobile", 1)] * 1000 + [View(0, "b", "s1", "mobile", 1)] * 1000
        got = train.counted(seen, [1] * 100 + [0] * 1900, [View(0, c, s, "mobile", 1) for c, s in (("a", "s1"), ("a", "new"), ("new", "s1"), ("b", "s1"))])
        self.assertTrue(np.allclose(got, [0.1, 0.1, 0.05, 0.0], atol=0.002), got)

    def test_refuses_too_little_data(self):
        self.assertIsNone(train.train(views(500, lambda c, d: 0.5))[0])
        self.assertIsNone(train.train(views(5000, lambda c, d: 0.0))[0])

    def test_refuses_model_that_learned_noise(self):
        # The better ad swaps after training data ends, so the model is wrong.
        old = views(8000, lambda c, d: 0.2 if c == "good" else 0.01)
        new = views(2000, lambda c, d: 0.01 if c == "good" else 0.2, seed=2, start=8000 * 60)
        self.assertIsNone(train.train(old + new)[0])

    def test_history_holds_only_what_came_before(self):
        day = 86400.0
        v = [
            View(0, "a", "s1", "mobile", 1, 10, "p", "A-1"),
            View(5, "b", "s1", "mobile", 1, None, "p", "A-1"),  # the same order again, before the click at 10
            View(20, "b", "s2", "mobile", 1, None, "q", "A-2"),
            View(25, "b", "s1", "mobile", 1, None, "p", "A-3"),
            View(30, "c", "s3", "mobile", 1),
            View(40, "c", "s3", "mobile", 1, None, "p", "A-4"),
            View(60 * day + 22, "c", "s3", "mobile", 1, None, "p", "A-5"),
        ]
        s = frozenset
        self.assertEqual(train.pasts(v), [
            Past(), Past(s({("s1", 1)}), s(), s({"a"})), Past(), Past(s({("s1", 1)}), s({"a"}), s({"b"})), Past(),
            Past(s({("s1", 2)}), s({"a"}), s({"b"})), Past(s({("s1", 1), ("s3", 1)}), s(), s({"b", "c"})),
        ])

    def test_history_stays_in_a_shop_that_was_not_checked(self):
        def view(at, shop, shares):
            return View(at, f"ad{at}", f"slot-{shop}", "mobile", 1, None, "p", str(at), shop, shares)
        v = [view(1, "a", True), view(2, "b", False), view(3, "c", True), view(4, "b", False)]
        self.assertEqual([set(p.passed) for p in train.pasts(v)], [set(), set(), {"ad1"}, {"ad2"}])

    def test_recommends_better_ads_than_the_same_model_without_history(self):
        data, taste = shoppers(40000)
        model, report = train.train(data)
        self.assertTrue(report["recommendations"], report)
        last = {v.shopper: p for v, p in zip(data, train.pasts(data))}
        got = {True: 0.0, False: 0.0}
        for who, past in last.items():
            for used in got:
                best = max(ADS, key=lambda ad: predict(model, ad, "elsewhere", "mobile", 12, past if used else Past()))
                got[used] += chance(ADS[taste[int(who[1:])]], best) / len(last)
        self.assertGreater(got[True], 1.5 * got[False], got)

    def test_learns_nothing_personal_without_consent_or_from_a_few_people(self):
        for data in (shoppers(20000, agree=False)[0], shoppers(20000, people=train.MIN_SHOPPERS - 1)[0]):
            model, _ = train.train(data)
            self.assertFalse([k for k in model["weights"] if k.startswith(("bought=", "clicked=", "passed="))])


if __name__ == "__main__":
    unittest.main()
