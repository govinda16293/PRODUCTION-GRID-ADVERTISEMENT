//! An in-memory copy of what can be served, refreshed every couple of seconds.

use crate::{ctr::Model, history::Histories, seen::{OVERLAP_SECONDS, Seen}, targeting::{Book, Places, Targeting}, token::Signer};
use std::{
    collections::{HashMap, HashSet},
    path::PathBuf,
    sync::{
        Arc, OnceLock, RwLock,
        atomic::{AtomicI64, Ordering},
    },
    time::{Duration, SystemTime},
};
use uuid::Uuid;

pub struct Slot {
    pub shop: Uuid,
    /// Checks the shop's shopper tokens.
    pub key: Signer,
    /// An admin checked this shop, so its history mixes with that of other such shops.
    pub checked: bool,
    pub domain: String,
    pub floor_paise: i64,
    /// Ads whose words or landing page match are kept off this website.
    pub blocked: Arc<Targeting>,
    /// Ads show only for orders of at least this much.
    pub min_order_paise: i64,
    /// True when the owner picks brands one by one.
    pub chosen_only: bool,
    pub allowed: HashSet<String>,
    pub refused: HashSet<String>,
    /// Which campaigns get past `blocked`, worked out once for each snapshot.
    pub welcome: OnceLock<Vec<bool>>,
}

impl Slot {
    pub fn welcome(&self, campaigns: &[Campaign]) -> &[bool] {
        self.welcome.get_or_init(|| campaigns.iter().map(|c| self.blocked.matches(&c.copy)).collect())
    }

    pub fn takes_brand(&self, advertiser: &str) -> bool {
        !self.refused.contains(advertiser) && (!self.chosen_only || self.allowed.contains(advertiser))
    }

    /// Whether what happened in the ad space `of` may be used for ads in this one.
    pub fn may_use(&self, of: Option<&Slot>) -> bool {
        of.is_some_and(|o| o.shop == self.shop || (o.checked && self.checked))
    }

    /// An order of unknown value does not count as large enough.
    pub fn takes_order(&self, amount_paise: Option<i64>) -> bool {
        self.min_order_paise == 0 || amount_paise.is_some_and(|a| a >= self.min_order_paise)
    }
}

pub struct Campaign {
    pub id: Uuid,
    pub id_text: String,
    pub advertiser: String,
    pub title: String,
    pub body: String,
    pub image_url: Option<String>,
    /// What a website's block patterns are matched against.
    pub copy: String,
    pub bid_paise: i64,
    pub device: String,
    pub targeting: Places,
    pub reward: String,
    pub frequency_cap: u16,
    pub holdout_pct: u8,
    /// Few people have seen it yet, so its click rate is a guess.
    pub learning: bool,
}

#[cfg(test)]
impl Campaign {
    pub fn example() -> Self {
        Self {
            id: Uuid::new_v4(), id_text: String::new(), advertiser: String::new(), title: String::new(), body: String::new(),
            image_url: None, copy: String::new(), bid_paise: 100, device: "any".into(),
            targeting: Places::default(), reward: String::new(), frequency_cap: 0, holdout_pct: 0, learning: false,
        }
    }
}

#[derive(Default)]
pub struct Snapshot {
    pub slots: HashMap<Uuid, Slot>,
    pub campaigns: Vec<Campaign>,
    pub book: Arc<Book>,
}

/// A campaign counts as new until it has been seen this often.
const LEARNING_VIEWS: i64 = 500;

type Patterns = (Vec<String>, Vec<String>);

/// What is known about patterns from the last reading, so that only new ones
/// are compiled. None and false mean that they are bad.
#[derive(Default)]
struct Compiled {
    sites: HashMap<Vec<String>, Option<Arc<Targeting>>>,
    /// Campaigns use the shared book. Keeping each one's own compiled patterns
    /// as well would take most of the memory.
    campaigns: HashMap<Patterns, bool>,
}

pub struct Inventory {
    pool: deadpool_postgres::Pool,
    model_path: PathBuf,
    shoppers: Signer,
    snapshot: RwLock<Arc<Snapshot>>,
    model: RwLock<Arc<Option<Model>>>,
    refreshed: AtomicI64,
    pub seen: Seen,
    pub histories: Histories,
}

impl Inventory {
    pub fn new(pool: deadpool_postgres::Pool, model_path: PathBuf, shoppers: Signer, most_histories: usize) -> Self {
        Self {
            pool,
            model_path,
            shoppers,
            snapshot: RwLock::default(),
            model: RwLock::new(Arc::new(None)),
            refreshed: AtomicI64::new(0),
            seen: Seen::default(),
            histories: Histories::new(most_histories),
        }
    }

    /// Seconds since the database was last read.
    pub fn age(&self) -> i64 {
        crate::now() - self.refreshed.load(Ordering::Relaxed)
    }

    pub fn snapshot(&self) -> Arc<Snapshot> {
        self.snapshot.read().unwrap().clone()
    }

    pub fn model(&self) -> Arc<Option<Model>> {
        self.model.read().unwrap().clone()
    }

    /// Keeps the last good copy when the database cannot be reached. Charges are
    /// still checked in the database, so an old copy cannot overspend a wallet.
    pub async fn refresh_forever(&self) {
        let mut compiled = Compiled::default();
        let mut model_seen: Option<SystemTime> = None;
        let mut learning = HashSet::new();
        let (mut views_read_to, mut round) = (0, 0_u64);
        loop {
            if round % 15 == 0 {
                match self.new_campaigns().await {
                    Ok(ids) => learning = ids,
                    Err(e) => tracing::warn!("new campaigns not read: {e}"),
                }
            }
            if let Err(e) = self.load_views(&mut views_read_to).await {
                tracing::warn!("views not read, caps may be late: {e}");
            }
            match self.load(&mut compiled, &learning).await {
                Ok(()) => self.refreshed.store(crate::now(), Ordering::Relaxed),
                Err(e) => tracing::warn!("inventory refresh failed: {e}"),
            }
            self.load_model(&mut model_seen).await;
            round += 1;
            tokio::time::sleep(Duration::from_secs(2)).await;
        }
    }

    async fn new_campaigns(&self) -> Result<HashSet<Uuid>, Box<dyn std::error::Error + Send + Sync>> {
        let rows = self
            .pool
            .get()
            .await?
            .query(
                "select c.id from campaigns c where c.status = 'active' and c.review_status = 'approved'
                 and (select count(*) from (select 1 from impressions i where i.campaign_id = c.id limit $1) v) < $1",
                &[&LEARNING_VIEWS],
            )
            .await?;
        Ok(rows.iter().map(|r| r.get(0)).collect())
    }

    /// Reads views saved since last time, by any copy of the ad server.
    async fn load_views(&self, read_to: &mut i64) -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
        let now = crate::now();
        let day = crate::ist_day(now);
        let midnight = day * 86400 - crate::IST_OFFSET;
        let from = (*read_to - OVERLAP_SECONDS).max(midnight);
        let rows = self
            .pool
            .get()
            .await?
            .query(
                "select i.id, i.campaign_id, coalesce(i.shopper_hash, i.visitor_hash)
                 from impressions i join campaigns c on c.id = i.campaign_id
                 where i.created_at >= to_timestamp($1::bigint) and c.frequency_cap > 0",
                &[&from],
            )
            .await?;
        for r in &rows {
            self.seen.record(r.get(0), r.get(2), r.get(1), day, now);
        }
        *read_to = now;
        Ok(())
    }

    async fn load(
        &self,
        compiled: &mut Compiled,
        learning: &HashSet<Uuid>,
    ) -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
        let db = self.pool.get().await?;
        let mut still_used = Compiled::default();
        let compile = |what: &str, id: Uuid, include: &[String], exclude: &[String]| {
            Targeting::new(include, exclude).inspect_err(|e| tracing::error!("{what} {id} is left out, bad pattern: {e}")).ok()
        };

        let mut brands: HashMap<Uuid, (HashSet<String>, HashSet<String>)> = HashMap::new();
        for r in db.query("select publisher_id, advertiser_id::text, choice = 'allow' from publisher_brands", &[]).await? {
            let (allowed, refused) = brands.entry(r.get(0)).or_default();
            if r.get(2) { allowed } else { refused }.insert(r.get(1));
        }
        let mut slots = HashMap::new();
        for r in db
            .query("select s.id, p.domain, s.floor_paise, p.block_patterns, p.min_order_paise, p.brand_mode = 'chosen', p.id,
                        p.shopper_key_version, p.checked
                 from slots s join publishers p on p.id = s.publisher_id where p.status = 'active' and p.held_at is null", &[])
            .await?
        {
            let id: Uuid = r.get(0);
            let patterns: Vec<String> = r.get(3);
            let blocked = compiled.sites.get(&patterns).cloned().unwrap_or_else(|| compile("ad space", id, &[], &patterns).map(Arc::new));
            still_used.sites.insert(patterns, blocked.clone());
            if let Some(blocked) = blocked {
                let shop: Uuid = r.get(6);
                let (allowed, refused) = brands.get(&shop).cloned().unwrap_or_default();
                slots.insert(id, Slot {
                    shop, key: Signer::new(&self.shoppers.shop_key(&shop.to_string(), r.get(7))), checked: r.get(8),
                    domain: r.get(1), floor_paise: r.get(2), blocked, min_order_paise: r.get(4), chosen_only: r.get(5), allowed, refused, welcome: OnceLock::new(),
                });
            }
        }
        let rows = db
            .query(
                "select c.id, c.advertiser_id::text, c.title, c.body, c.image_url, c.bid_paise, c.device,
                        c.include_url_patterns, c.exclude_url_patterns, c.landing_url,
                        case when c.reward_shared_code <> ''
                               or exists (select 1 from reward_codes w where w.campaign_id = c.id and w.person is null)
                             then c.reward_text else '' end,
                        c.frequency_cap, c.holdout_pct
                 from campaigns c
                 join advertisers a on a.id = c.advertiser_id
                 left join daily_spend d on d.campaign_id = c.id
                      and d.day = (now() at time zone 'Asia/Kolkata')::date
                 where c.status = 'active' and c.review_status = 'approved'
                   and a.balance_paise >= c.bid_paise
                   and coalesce(d.spent_paise, 0) + c.bid_paise <= c.daily_budget_paise
                   -- Even pacing stays within the part of the day that has passed, plus a tenth.
                   and (c.pacing = 'asap' or coalesce(d.spent_paise, 0) = 0
                        or coalesce(d.spent_paise, 0) + c.bid_paise <= c.daily_budget_paise * least(1, 0.1 +
                           extract(epoch from (now() at time zone 'Asia/Kolkata')::time) / 86400))
                 order by c.created_at, c.id",
                &[],
            )
            .await?;

        // Each campaign's patterns are checked alone first, so a bad one cannot
        // take the others down with it.
        let mut good = Vec::with_capacity(rows.len());
        let (mut all, mut known) = (vec![], HashSet::new());
        for r in rows {
            let patterns: Patterns = (r.get(7), r.get(8));
            let good_patterns = compiled.campaigns.get(&patterns).copied()
                .unwrap_or_else(|| compile("campaign", r.get(0), &patterns.0, &patterns.1).is_some());
            still_used.campaigns.insert(patterns.clone(), good_patterns);
            if !good_patterns {
                continue;
            }
            for p in patterns.0.iter().chain(&patterns.1) {
                if known.insert(p.clone()) {
                    all.push(p.clone());
                }
            }
            good.push((r, patterns));
        }
        let mut book = self.snapshot().book.clone();
        if !book.holds(&all) {
            // Takes up to a second with thousands of patterns, so not on a request thread.
            book = tokio::task::spawn_blocking(move || Arc::new(Book::new(&all, &book))).await?;
        }

        let mut campaigns = Vec::with_capacity(good.len());
        for (r, patterns) in good {
            let id: Uuid = r.get(0);
            let (title, body, landing): (String, String, String) = (r.get(2), r.get(3), r.get(9));
            let reward: String = r.get(10);
            campaigns.push(Campaign {
                id,
                id_text: id.to_string(),
                advertiser: r.get(1),
                copy: format!("{title}\n{body}\n{landing}\n{reward}"),
                title,
                body,
                image_url: r.get(4),
                bid_paise: r.get(5),
                device: r.get(6),
                targeting: Places { include: book.places(&patterns.0), exclude: book.places(&patterns.1) },
                reward,
                frequency_cap: r.get::<_, i16>(11) as u16,
                holdout_pct: r.get::<_, i16>(12) as u8,
                learning: learning.contains(&id),
            });
        }
        *compiled = still_used;
        *self.snapshot.write().unwrap() = Arc::new(Snapshot { slots, campaigns, book });
        Ok(())
    }

    async fn load_model(&self, seen: &mut Option<SystemTime>) {
        let Ok(changed) = tokio::fs::metadata(&self.model_path).await.and_then(|m| m.modified()) else {
            return;
        };
        if *seen == Some(changed) {
            return;
        }
        *seen = Some(changed);
        match tokio::fs::read_to_string(&self.model_path).await.map_err(|e| e.to_string()).and_then(|s| Model::parse(&s)) {
            Ok(m) => {
                tracing::info!("loaded click model with {} weights", m.size());
                *self.model.write().unwrap() = Arc::new(Some(m));
            }
            Err(e) => tracing::error!("kept the previous click model: {e}"),
        }
    }
}
