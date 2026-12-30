"""Trains the click model that the Rust ad server reads.

    DATABASE_URL=... python train.py --out model.json

The newest fifth of the impressions is held back for checking. The model is
written only if it predicts those better than the plain average click rate.
"""

import argparse
import json
import os
import sys
import tempfile

import numpy as np
from sklearn.feature_extraction import DictVectorizer
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import log_loss

MIN_IMPRESSIONS = 2000
MIN_CLICKS = 50

# Bot and repeat clicks say nothing about how good an ad is.
QUERY = """
select i.campaign_id::text, i.slot_id::text, i.device, i.hour_ist,
       coalesce(k.reason not in ('bot', 'repeat_visitor'), false)
from impressions i left join clicks k on k.impression_id = i.id
where i.created_at > now() - make_interval(days => %s)
  and i.created_at < now() - interval '1 hour'
order by i.created_at
"""


def features(campaign, slot, device, hour):
    """Must match Model::predict in adserver/src/ctr.rs."""
    return {f"campaign={campaign}": 1, f"slot={slot}": 1, f"device={device}": 1, f"hour={hour}": 1}


def fit(X, y):
    vec = DictVectorizer()
    return vec, LogisticRegression(max_iter=1000).fit(vec.fit_transform(X), y)


def train(rows):
    """Takes (campaign, slot, device, hour, clicked) rows, oldest first.

    Returns (model or None, report).
    """
    X = [features(*r[:4]) for r in rows]
    y = np.array([bool(r[4]) for r in rows], dtype=int)
    report = {"impressions": len(y), "clicks": int(y.sum())}
    if len(y) < MIN_IMPRESSIONS or y.sum() < MIN_CLICKS:
        return None, report | {"result": f"needs {MIN_IMPRESSIONS} impressions and {MIN_CLICKS} clicks"}

    cut = len(y) * 4 // 5
    if y[:cut].sum() == 0 or y[cut:].sum() == 0:
        return None, report | {"result": "no clicks in one of the two periods"}
    vec, clf = fit(X[:cut], y[:cut])
    held = y[cut:]
    report["model_log_loss"] = float(log_loss(held, clf.predict_proba(vec.transform(X[cut:]))[:, 1], labels=[0, 1]))
    report["average_log_loss"] = float(log_loss(held, np.full(len(held), y[:cut].mean()), labels=[0, 1]))
    if report["model_log_loss"] >= report["average_log_loss"]:
        return None, report | {"result": "no better than the average click rate, so not saved"}

    vec, clf = fit(X, y)
    model = {
        "version": 1,
        "intercept": float(clf.intercept_[0]),
        "weights": {k: float(w) for k, w in zip(vec.get_feature_names_out(), clf.coef_[0])},
    }
    return model, report | {"result": "saved"}


def save(model, path):
    """Replaces the file in one step, so the ad server never reads half a model."""
    folder = os.path.dirname(os.path.abspath(path))
    fd, tmp = tempfile.mkstemp(dir=folder)
    try:
        with os.fdopen(fd, "w") as f:
            json.dump(model, f, allow_nan=False)
        os.chmod(tmp, 0o644)
        os.replace(tmp, path)
    except BaseException:
        os.unlink(tmp)
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--out", default="model.json")
    parser.add_argument("--days", type=int, default=30)
    args = parser.parse_args()

    import psycopg

    with psycopg.connect(os.environ["DATABASE_URL"]) as db:
        rows = db.execute(QUERY, (args.days,)).fetchall()
    model, report = train(rows)
    if model:
        save(model, args.out)
    json.dump(report, sys.stdout, indent=2)
    print()


if __name__ == "__main__":
    main()
