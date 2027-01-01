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

#[derive(Default)]
pub struct Histories(RwLock<HashMap<String, Vec<View>>>);

impl Histories {
    /// Adding a view again only updates whether it was clicked.
    fn add(&self, shopper: &str, view: View) {
        let mut all = self.0.write().unwrap();
        if !all.contains_key(shopper) {
            all.insert(shopper.to_owned(), vec![]);
        }
        let views = all.get_mut(shopper).unwrap();
        if let Some(old) = views.iter_mut().find(|v| v.id == view.id) {
            old.clicked |= view.clicked;
            return;
        }
        let place = views.partition_point(|v| v.at <= view.at);
        views.insert(place, view);
        if views.len() > MAX_VIEWS {
            views.remove(0);
        }
    }

    fn forget(&self, shopper: &str) {
        self.0.write().unwrap().remove(shopper);
    }

    fn drop_old(&self, now: i64) {
        self.0.write().unwrap().retain(|_, views| {
            views.retain(|v| now - v.at <= HISTORY_SECONDS);
            !views.is_empty()
        });
    }

    /// Only views in ad spaces that `may_use` allows count.
    pub fn of(&self, shopper: &str, now: i64, may_use: impl Fn(Uuid) -> bool) -> Past {
        let all = self.0.read().unwrap();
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

    async fn read(&self, pool: &deadpool_postgres::Pool, read_to: &mut i64) -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
        let now = crate::now();
        let from = (*read_to - OVERLAP_SECONDS).max(now - HISTORY_SECONDS);
        let db = pool.get().await?;
        let rows = db
            .query(
                "with fresh as (
                   select id from impressions where personal and created_at >= to_timestamp($1::bigint)
                   union
                   select impression_id from clicks where created_at >= to_timestamp($1::bigint))
                 select i.shopper_hash, i.id, extract(epoch from i.created_at)::bigint, i.slot_id, i.campaign_id,
                        hashtextextended(coalesce(i.order_ref, i.id::text), 0), k.impression_id is not null
                 from fresh f join impressions i on i.id = f.id and i.personal
                 left join clicks k on k.impression_id = i.id and k.reason not in ('bot', 'repeat_visitor', 'bad_price', 'fraud')",
                &[&from],
            )
            .await?;
        for r in &rows {
            self.add(r.get(0), View { id: r.get(1), at: r.get(2), slot: r.get(3), campaign: r.get(4), order: r.get(5), clicked: r.get(6) });
        }
        // After the views, so that rows read just before the shopper was forgotten go too.
        for r in db.query("select shopper_hash from forgotten_shoppers where forgotten_at >= to_timestamp($1::bigint)", &[&from]).await? {
            self.forget(r.get(0));
        }
        *read_to = now;
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn remembers_for_sixty_days_and_forgets_on_request() {
        let (h, day) = (Histories::default(), 86400);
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
}
