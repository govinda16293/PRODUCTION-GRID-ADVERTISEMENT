"""Run with: python -m unittest. The click data here is made up."""

import json
import math
import pathlib
import unittest

import numpy as np

import train

CONTRACT = json.loads((pathlib.Path(__file__).parent.parent / "contracts" / "ctr.json").read_text())


def predict(model, *key):
    z = model["intercept"] + sum(model["weights"].get(k, 0.0) for k in train.features(*key))
    return 1 / (1 + math.exp(-z))


def rows(n, rate, seed=1):
    rng = np.random.default_rng(seed)
    out = []
    for _ in range(n):
        c, d = rng.choice(["good", "poor"]), rng.choice(["mobile", "desktop"])
        out.append((str(c), "s1", str(d), int(rng.integers(24)), bool(rng.random() < rate(c, d))))
    return out


class TrainTest(unittest.TestCase):
    def test_contract_with_ad_server(self):
        for c in CONTRACT["cases"]:
            got = predict(CONTRACT["model"], c["campaign"], c["slot"], c["device"], c["hour"])
            self.assertAlmostEqual(got, c["ctr"], places=9)

    def test_learns_which_ad_is_better(self):
        model, report = train.train(rows(20000, lambda c, d: 0.08 if c == "good" else 0.01))
        self.assertEqual(report["result"], "saved")
        self.assertAlmostEqual(predict(model, "good", "s1", "mobile", 12), 0.08, delta=0.025)
        self.assertLess(predict(model, "poor", "s1", "mobile", 12), 0.02)

    def test_refuses_too_little_data(self):
        self.assertIsNone(train.train(rows(500, lambda c, d: 0.5))[0])
        self.assertIsNone(train.train(rows(5000, lambda c, d: 0.0))[0])

    def test_refuses_model_that_learned_noise(self):
        # The better ad swaps after training data ends, so the model is wrong.
        old = rows(8000, lambda c, d: 0.2 if c == "good" else 0.01)
        new = rows(2000, lambda c, d: 0.01 if c == "good" else 0.2, seed=2)
        self.assertIsNone(train.train(old + new)[0])


if __name__ == "__main__":
    unittest.main()
