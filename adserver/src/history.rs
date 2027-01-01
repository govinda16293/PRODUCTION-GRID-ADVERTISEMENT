//! What shoppers who agreed to recommendations did before: the shops they
//! ordered from, and the ads they saw and clicked.
//!
//! It comes from the database every two seconds, so an ad request never waits
//! for it. `train.py` rebuilds the same history for each past view.

use crate::seen::OVERLAP_SECONDS;
use std::{collections::HashMap, sync::RwLock, time::Duration};
use uuid::Uuid;

/// Both must match ml/train.py: how far back history goes, and how many of a
/// shopper's latest views it holds.
const HISTORY_SECONDS: i64 = 60 * 86400;
const MAX_VIEWS: usize = 50;

struct View {
    id: Uuid,
    at: i64,
    slot: Uuid,
    campaign: Uuid,
    /// The same for two views of one order.
    order: i64,
    clicked: bool,
}

/// One shopper's history at one moment.
#[derive(Default, Debug, PartialEq)]
pub struct Past {
    /// Ad spaces of the shops they ordered from, and how many times.
    pub bought: Vec<(Uuid, u32)>,
    /// Campaigns they clicked.
    pub clicked: Vec<Uuid>,
    /// Campaigns they saw and never clicked.
    pub passed: Vec<Uuid>,
}

pub struct Histories {
    all: RwLock<HashMap<String, Vec<View>>>,
    /// Above this many shoppers, those who were away longest are dropped.
    most: usize,
}

impl Histories {
    pub fn new(most: usize) -> Self {
        Self { all: RwLock::default(), most }
    }

    /// Adding a view again only updates whether it was clicked. A click can also
    /// turn out to be fake later.
    fn add(&self, shopper: &str, view: View) {
        let mut all = self.all.write().unwrap();
        if !all.contains_key(shopper) {
            all.insert(shopper.to_owned(), vec![]);
        }
        let views = all.get_mut(shopper).unwrap();
        if let Some(old) = views.iter_mut().find(|v| v.id == view.id) {
            old.clicked = view.clicked;
            return;
        }
        let place = views.partition_point(|v| v.at <= view.at);
        views.insert(place, view);
        if views.len() > MAX_VIEWS {
            views.remove(0);
        }
    }

    fn forget(&self, shopper: &str) {
        self.all.write().unwrap().remove(shopper);
    }

    fn drop_old(&self, now: i64) {
        self.all.write().unwrap().retain(|_, views| {
            views.retain(|v| now - v.at <= HISTORY_SECONDS);
            !views.is_empty()
        });
    }

    /// Drops a tenth more than needed, so that this does not run for every new shopper.
    fn drop_extra(&self) {
        let mut all = self.all.write().unwrap();
        if all.len() <= self.most {
            return;
        }
        let last = |views: &Vec<View>| views.last().map_or(0, |v| v.at);
        let mut times: Vec<i64> = all.values().map(last).collect();
        let extra = all.len() - self.most * 9 / 10;
        let (_, newest_dropped, _) = times.select_nth_unstable(extra - 1);
        let (limit, before) = (*newest_dropped, all.len());
        all.retain(|_, views| last(views) > limit);
        all.shrink_to_fit();
        tracing::info!("dropped the histories of {} shoppers to save memory", before - all.len());
    }

    /// Only views in ad spaces that `may_use` allows count.
    pub fn of(&self, shopper: &str, now: i64, may_use: impl Fn(Uuid) -> bool) -> Past {
        let all = self.all.read().unwrap();
        let recent = || all.get(shopper).into_iter().flatten().filter(|v| now - v.at <= HISTORY_SECONDS && may_use(v.slot));
        let mut past = Past::default();
        let mut orders = vec![];
        for v in recent() {
            if v.clicked && !past.clicked.contains(&v.campaign) {
                past.clicked.push(v.campaign);
            }
            if orders.contains(&(v.slot, v.order)) {
                continue;
            }
            orders.push((v.slot, v.order));
            match past.bought.iter_mut().find(|(s, _)| *s == v.slot) {
                Some((_, n)) => *n += 1,
                None => past.bought.push((v.slot, 1)),
            }
        }
        for v in recent() {
            if !past.clicked.contains(&v.campaign) && !past.passed.contains(&v.campaign) {
                past.passed.push(v.campaign);
            }
        }
        past
    }

    pub async fn follow_forever(&self, pool: &deadpool_postgres::Pool) {
        let (mut read_to, mut round) = (0, 0_u64);
        loop {
            if let Err(e) = self.read(pool, &mut read_to).await {
                tracing::warn!("shopper histories not read, recommendations may be late: {e}");
            }
            if round % 1800 == 1799 {
                self.drop_old(crate::now());
            }
            round += 1;
            tokio::time::sleep(Duration::from_secs(2)).await;
        }
    }

    /// A new server catches up one day at a time, so that 60 days of views are
    /// never in memory together.
    async fn read(&self, pool: &deadpool_postgres::Pool, read_to: &mut i64) -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
        loop {
            let now = crate::now();
            let from = (*read_to - OVERLAP_SECONDS).max(now - HISTORY_SECONDS);
            let to = (from + 86400).min(now);
            self.read_part(pool, from, (to < now).then_some(to)).await?;
            self.drop_extra();
            *read_to = to;
            if to == now {
                return Ok(());
            }
        }
    }

    async fn read_part(&self, pool: &deadpool_postgres::Pool, from: i64, to: Option<i64>) -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
        let db = pool.get().await?;
        let rows = db
            .query(
                "with fresh as (
                   select id from impressions where personal and created_at >= to_timestamp($1::bigint)
                     and created_at < coalesce(to_timestamp($2::bigint), 'infinity')
                   union
                   select impression_id from clicks where created_at >= to_timestamp($1::bigint)
                     and created_at < coalesce(to_timestamp($2::bigint), 'infinity')
                   union
                   select impression_id from clicks where reversed_at >= to_timestamp($1::bigint)
                     and reversed_at < coalesce(to_timestamp($2::bigint), 'infinity'))
                 select i.shopper_hash, i.id, extract(epoch from i.created_at)::bigint, i.slot_id, i.campaign_id,
                        hashtextextended(coalesce(i.order_ref, i.id::text), 0), k.impression_id is not null
                 from fresh f join impressions i on i.id = f.id and i.personal
                 left join clicks k on k.impression_id = i.id and k.reason not in ('bot', 'repeat_visitor', 'bad_price', 'fraud')",
                &[&from, &to],
            )
            .await?;
        for r in &rows {
            self.add(r.get(0), View { id: r.get(1), at: r.get(2), slot: r.get(3), campaign: r.get(4), order: r.get(5), clicked: r.get(6) });
        }
        // After the views, so that rows read just before the shopper was forgotten go too.
        for r in db.query("select shopper_hash from forgotten_shoppers where forgotten_at >= to_timestamp($1::bigint)", &[&from]).await? {
            self.forget(r.get(0));
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn remembers_for_sixty_days_and_forgets_on_request() {
        let (h, day) = (Histories::new(100), 86400);
        let [shop, other, ad, missed, first] = std::array::from_fn(|_| Uuid::new_v4());
        let view = |id, at, slot, campaign, order, clicked| View { id, at, slot, campaign, order, clicked };
        h.add("a", view(first, 0, shop, ad, 1, false));
        h.add("a", view(first, 0, shop, ad, 1, true)); // read again after the click
        h.add("a", view(Uuid::new_v4(), 1, shop, missed, 1, false)); // the same order, opened again
        h.add("a", view(Uuid::new_v4(), 30 * day, other, missed, 2, false));
        h.add("a", view(Uuid::new_v4(), 29 * day, other, missed, 3, false));
        assert_eq!(h.of("a", 31 * day, |_| true), Past { bought: vec![(shop, 1), (other, 2)], clicked: vec![ad], passed: vec![missed] });
        assert_eq!(h.of("a", 61 * day, |_| true), Past { bought: vec![(other, 2)], clicked: vec![], passed: vec![missed] });
        assert_eq!(h.of("a", 31 * day, |s| s == other), Past { bought: vec![(other, 2)], clicked: vec![], passed: vec![missed] });
        assert_eq!(h.of("b", 0, |_| true), Past::default());
        h.drop_old(61 * day);
        assert_eq!(h.of("a", 31 * day, |_| true).bought, vec![(other, 2)]);
        for n in 0..60 {
            h.add("a", view(Uuid::new_v4(), 40 * day + n, shop, ad, n, false));
        }
        assert_eq!(h.of("a", 41 * day, |_| true).bought, vec![(shop, MAX_VIEWS as u32)]);
        h.forget("a");
        assert_eq!(h.of("a", 41 * day, |_| true), Past::default());
    }

    #[test]
    fn unlearns_a_fake_click() {
        let (h, [id, shop, ad]) = (Histories::new(100), std::array::from_fn(|_| Uuid::new_v4()));
        for clicked in [true, false] {
            h.add("a", View { id, at: 0, slot: shop, campaign: ad, order: 1, clicked });
        }
        assert_eq!(h.of("a", 1, |_| true), Past { bought: vec![(shop, 1)], clicked: vec![], passed: vec![ad] });
    }

    #[test]
    fn keeps_only_the_shoppers_seen_last() {
        let h = Histories::new(100);
        for n in 0..101 {
            h.add(&n.to_string(), View { id: Uuid::new_v4(), at: n, slot: Uuid::nil(), campaign: Uuid::nil(), order: n, clicked: false });
        }
        h.drop_extra();
        assert_eq!(h.all.read().unwrap().len(), 90);
        assert!(h.of("10", 101, |_| true).bought.is_empty() && !h.of("11", 101, |_| true).bought.is_empty());
    }
}
