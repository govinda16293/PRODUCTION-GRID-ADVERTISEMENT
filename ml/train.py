"""Trains the model that the Rust ad server reads: how likely each ad is to be
clicked, and which ads suit a shopper, given what they bought and clicked before.

    DATABASE_URL=... python train.py --out model.json

The newest fifth of the impressions is held back for checking. Two models are
trained, with and without shoppers' histories. The one with histories is used
only if it predicts the held-back views better, and nothing is written unless
the choice also beats the plain average click rate. The report also says whether
it beats counting: the click rate so far of each ad in each shop on each device.
"""

import argparse
import json
import math
import os
import sys
import tempfile
from collections import Counter, defaultdict
from typing import NamedTuple

import numpy as np
from sklearn.feature_extraction import DictVectorizer
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import log_loss

MIN_IMPRESSIONS = 2000
MIN_CLICKS = 50
# A history pattern is learned only from at least this many different shoppers,
# so that no weight describes one person.
MIN_SHOPPERS = 20
# Both must match adserver/src/history.rs. Impressions are deleted
# after 100 days, so this plus --days should stay below that.
HISTORY_DAYS = 60
MAX_VIEWS = 50
# How many views of its own a group needs to count as much as the group around it.
LEAN = 20


class View(NamedTuple):
    at: float  # seconds
    campaign: str
    slot: str
    device: str
    hour: int
    clicked_at: float | None = None
    shopper: str | None = None  # only for shoppers who agreed
    order: str | None = None  # the same for two views of one order
    shop: str | None = None
    checked: bool = True  # the shop mixes its history with other such shops


class Past(NamedTuple):
    """What a shopper did before one view. See Past in adserver/src/history.rs."""

    bought: frozenset = frozenset()  # (slot, number of orders)
    clicked: frozenset = frozenset()
    passed: frozenset = frozenset()


# Bot and repeat clicks say nothing about how good an ad is.
QUERY = """
select extract(epoch from i.created_at)::float8, i.campaign_id::text, i.slot_id::text, i.device, i.hour_ist,
       extract(epoch from k.created_at)::float8, case when i.personal then i.shopper_hash end,
       coalesce(i.order_ref, i.id::text), p.id::text, p.checked
from impressions i
join slots s on s.id = i.slot_id
join publishers p on p.id = s.publisher_id
left join clicks k on k.impression_id = i.id and k.reason not in ('bot', 'repeat_visitor', 'bad_price')
where i.created_at < now() - interval '1 hour'
  -- Nothing is learned from fake clicks, or from a shop that may be making them.
  and k.reason is distinct from 'fraud' and p.held_at is null
  and (i.created_at > now() - make_interval(days => %(days)s)
       or i.personal and i.created_at > now() - make_interval(days => %(days)s + %(history)s))
order by i.created_at
"""


def pasts(views):
    """The history before each view, using nothing that happened later, and only
    what the shop may use. See Slot::may_use in adserver/src/inventory.rs."""
    earlier = defaultdict(list)
    out = []
    for v in views:
        if v.shopper is None:
            out.append(Past())
            continue
        since = v.at - HISTORY_DAYS * 86400
        kept = [e for e in earlier[v.shopper] if e.at >= since][-MAX_VIEWS:]
        mine = [e for e in kept if e.shop == v.shop or (e.checked and v.checked)]
        clicked = frozenset(e.campaign for e in mine if e.clicked_at is not None and e.clicked_at < v.at)
        orders = Counter(slot for slot, _ in {(e.slot, e.order) for e in mine})
        out.append(Past(frozenset(orders.items()), clicked, frozenset(e.campaign for e in mine) - clicked))
        earlier[v.shopper] = [*kept, v]
    return out


def features(campaign, slot, device, hour):
    """Must match Model::ranker in adserver/src/ctr.rs, as must `history`."""
    return {f"campaign={campaign}": 1, f"slot={slot}": 1, f"device={device}": 1, f"hour={hour}": 1, f"here={slot}>{campaign}": 1}


def history(campaign, past):
    out = {f"bought={s}>{campaign}": math.log1p(n) for s, n in past.bought} | {f"clicked={c}>{campaign}": 1 for c in past.clicked}
    return out | ({f"passed={campaign}": 1} if campaign in past.passed else {})


def rows(views, past, personal):
    X = [features(v.campaign, v.slot, v.device, v.hour) for v in views]
    if personal:
        found = [history(v.campaign, p) for v, p in zip(views, past)]
        shoppers = defaultdict(set)
        for v, h in zip(views, found):
            for k in h:
                shoppers[k].add(v.shopper)
        X = [x | {k: n for k, n in h.items() if len(shoppers[k]) >= MIN_SHOPPERS} for x, h in zip(X, found)]
    return X


def fit(X, y):
    vec = DictVectorizer()
    # Strong enough that a pair seen a few times stays close to "no effect".
    return vec, LogisticRegression(alpha=10, max_iter=3000).fit(vec.fit_transform(X), y)


def counted(seen, clicked, views):
    """The click rate of each ad, in its shop, on its device, from past views.

    A group with few views stays close to the group around it: the ad in this
    shop leans on the ad everywhere, and that on the average of all ads.
    """
    groups = [lambda v: (), lambda v: (v.campaign,), lambda v: (v.campaign, v.slot), lambda v: (v.campaign, v.slot, v.device)]
    counts = [defaultdict(lambda: [0, 0]) for _ in groups]
    for v, c in zip(seen, clicked):
        for count, key in zip(counts, groups):
            count[key(v)][0] += c
            count[key(v)][1] += 1
    out = []
    for v in views:
        rate = 0.5
        for count, key, lean in zip(counts, groups, (1, LEAN, LEAN, LEAN)):
            clicks, n = count.get(key(v), (0, 0))
            rate = (clicks + lean * rate) / (n + lean)
        out.append(rate)
    return np.array(out)


def loss(y, p):
    return float(log_loss(y, p, labels=[0, 1]))


def train(views, since=0.0):
    """Takes views, oldest first. Those before `since` count only as history.

    Returns (model or None, report).
    """
    past = pasts(views)
    keep = [i for i, v in enumerate(views) if v.at >= since]
    views, past = [views[i] for i in keep], [past[i] for i in keep]
    y = np.array([v.clicked_at is not None for v in views], dtype=int)
    report = {"impressions": len(y), "clicks": int(y.sum()), "with_history": sum(p != Past() for p in past)}
    if len(y) < MIN_IMPRESSIONS or y.sum() < MIN_CLICKS:
        return None, report | {"result": f"needs {MIN_IMPRESSIONS} impressions and {MIN_CLICKS} clicks"}

    cut = len(y) * 4 // 5
    if y[:cut].sum() == 0 or y[cut:].sum() == 0:
        return None, report | {"result": "no clicks in one of the two periods"}
    average = loss(y[cut:], np.full(len(y) - cut, y[:cut].mean()))
    counting = loss(y[cut:], counted(views[:cut], y[:cut], views[cut:]))
    losses = {}
    for personal in (False, True):
        vec, clf = fit(rows(views[:cut], past[:cut], personal), y[:cut])
        # Patterns that training dropped are unknown to `vec`, which skips them.
        held = [features(v.campaign, v.slot, v.device, v.hour) | (history(v.campaign, p) if personal else {})
                for v, p in zip(views[cut:], past[cut:])]
        losses[personal] = loss(y[cut:], clf.predict_proba(vec.transform(held))[:, 1])
    personal = losses[True] < losses[False]
    report |= {"average_log_loss": average, "counting_log_loss": counting, "log_loss_without_history": losses[False], "log_loss_with_history": losses[True],
               "recommendations": personal}
    # A model that only ties with counting is still saved: without one, the ad
    # server treats all ads alike, which is worse than either.
    report["beats_counting"] = losses[personal] < counting
    if losses[personal] >= average:
        return None, report | {"result": "no better than the average click rate, so not saved"}

    vec, clf = fit(rows(views, past, personal), y)
    model = {
        "version": 2,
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
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0].replace("\n", " "))
    parser.add_argument("--out", default="model.json")
    parser.add_argument("--days", type=int, default=30)
    args = parser.parse_args()

    import psycopg

    with psycopg.connect(os.environ["DATABASE_URL"]) as db:
        found = db.execute(QUERY, {"days": args.days, "history": HISTORY_DAYS}).fetchall()
        now = db.execute("select extract(epoch from now())::float8").fetchone()[0]
    model, report = train([View(*r) for r in found], since=now - args.days * 86400)
    if model:
        save(model, args.out)
    json.dump(report, sys.stdout, indent=2)
    print()


if __name__ == "__main__":
    main()
