//! Ad server: picks an ad for a page, counts it when seen, and charges for clicks.

mod auction;
mod ctr;
mod history;
mod inventory;
mod lift;
mod limits;
mod metrics;
mod pick;
mod seen;
mod shop_token;
mod targeting;
mod token;

use axum::{
    Form, Json, Router,
    extract::{ConnectInfo, DefaultBodyLimit, Query, State},
    http::{HeaderMap, StatusCode, header},
    response::{IntoResponse, Redirect, Response},
    routing::{get, post},
};
use ctr::Guess;
use inventory::{Campaign, Inventory};
use limits::Limiter;
use metrics::Metrics;
use serde::{Deserialize, Serialize};
use std::{env, net::SocketAddr, sync::Arc, time::{Instant, SystemTime, UNIX_EPOCH}};
use token::{Signer, Ticket};
use uuid::Uuid;

const IST_OFFSET: i64 = 5 * 3600 + 1800;

struct App {
    inventory: Inventory,
    pool: deadpool_postgres::Pool,
    signer: Signer,
    /// Shares its secret with the API, which hashes the same shopper ids.
    shoppers: Signer,
    lift: tokio::sync::mpsc::Sender<lift::Person>,
    explore_pct: u128,
    /// The share of shoppers whose history is used. The rest are there to compare with.
    history_pct: u8,
    metrics: Metrics,
    ad_limit: Limiter,
    click_limit: Limiter,
    public_url: String,
    trust_proxy: bool,
}

type Shared = State<Arc<App>>;

fn now() -> i64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map_or(0, |d| d.as_secs() as i64)
}

fn ist_day(at: i64) -> i64 {
    (at + IST_OFFSET) / 86400
}

#[tokio::main]
async fn main() {
    tracing_subscriber::fmt().json().with_max_level(tracing::Level::INFO).init();
    if let Err(e) = run().await {
        tracing::error!("stopped: {e}");
        std::process::exit(1);
    }
}

/// The example values are public: anyone could sign their own click prices.
fn good_secret(name: &str, value: String) -> Result<String, String> {
    if value.starts_with("change-me") {
        return Err(format!("{name} is still the example value"));
    }
    if value.len() < 32 {
        return Err(format!("{name} must be at least 32 random characters"));
    }
    Ok(value)
}

async fn run() -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
    let must = |k: &str| env::var(k).ok().filter(|v| !v.is_empty()).ok_or(format!("set {k}"));
    let or = |k: &str, d: &str| env::var(k).ok().filter(|v| !v.is_empty()).unwrap_or(d.into());

    let secret = good_secret("TOKEN_SECRET", must("TOKEN_SECRET")?)?;
    let shopper_secret = good_secret("SHOPPER_SECRET", must("SHOPPER_SECRET")?)?;
    // TLS is used when the address asks for it, as managed databases do.
    let roots = rustls::RootCertStore { roots: webpki_roots::TLS_SERVER_ROOTS.to_vec() };
    let tls = rustls::ClientConfig::builder_with_provider(Arc::new(rustls::crypto::aws_lc_rs::default_provider()))
        .with_safe_default_protocol_versions()?
        .with_root_certificates(roots)
        .with_no_client_auth();
    let manager = deadpool_postgres::Manager::new(
        must("DATABASE_URL")?.parse()?,
        tokio_postgres_rustls::MakeRustlsConnect::new(tls),
    );
    let pool = deadpool_postgres::Pool::builder(manager)
        .max_size(16)
        .runtime(deadpool_postgres::Runtime::Tokio1)
        .wait_timeout(Some(std::time::Duration::from_secs(3)))
        .create_timeout(Some(std::time::Duration::from_secs(3)))
        .build()?;

    let metrics = Metrics::new()?;
    let app = Arc::new(App {
        inventory: Inventory::new(pool.clone(), or("MODEL_PATH", "model.json").into(), Signer::new(&shopper_secret), or("HISTORY_SHOPPERS", "200000").parse()?),
        lift: lift::start(pool.clone(), metrics.failure_counter()),
        pool,
        signer: Signer::new(&secret),
        shoppers: Signer::new(&shopper_secret),
        explore_pct: or("EXPLORE_PERCENT", "5").parse()?,
        history_pct: or("HISTORY_PERCENT", "50").parse()?,
        metrics,
        // Many phones share one address in India, so these only stop floods.
        ad_limit: Limiter::new(50.0, 200.0),
        click_limit: Limiter::new(5.0, 30.0),
        public_url: or("PUBLIC_URL", "http://localhost:8081").trim_end_matches('/').into(),
        trust_proxy: or("TRUST_PROXY", "false") == "true",
    });
    let background = app.clone();
    tokio::spawn(async move { background.inventory.refresh_forever().await });
    let background = app.clone();
    tokio::spawn(async move { background.inventory.histories.follow_forever(&background.pool).await });

    let router = Router::new()
        .route("/v1/ad", post(serve).layer(DefaultBodyLimit::max(16 * 1024)))
        .route("/v1/impression", get(impression))
        .route("/v1/click", get(click))
        .route("/v1/tag.js", get(tag))
        .route("/healthz", get(health))
        .with_state(app.clone());

    // Metrics get their own port, which must not be open to the internet.
    let metrics = tokio::net::TcpListener::bind(or("METRICS_ADDR", "127.0.0.1:9101")).await?;
    let metrics_router = Router::new().route("/metrics", get(move || async move { app.metrics.text(app.inventory.age()) }));
    tokio::spawn(async move { axum::serve(metrics, metrics_router).await });

    let listener = tokio::net::TcpListener::bind(or("LISTEN_ADDR", "0.0.0.0:8081")).await?;
    tracing::info!("ad server listening on {}", listener.local_addr()?);
    axum::serve(listener, router.into_make_service_with_connect_info::<SocketAddr>())
        .with_graceful_shutdown(async {
            let mut term = tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate()).expect("signal");
            tokio::select! { _ = term.recv() => {}, _ = tokio::signal::ctrl_c() => {} }
        })
        .await?;
    Ok(())
}

fn text(headers: &HeaderMap, name: header::HeaderName) -> &str {
    headers.get(name).and_then(|v| v.to_str().ok()).unwrap_or("")
}

/// The page sends this as a form. Only what is inside the token says anything
/// about the shopper, because anyone can send the rest.
#[derive(Deserialize)]
struct AdRequest {
    slot: Uuid,
    url: String,
    order: Option<String>,
    /// The order's value in rupees.
    amount: Option<f64>,
    /// See `shop_token`.
    token: Option<String>,
}

fn order_ref(s: String) -> Option<String> {
    let ok = (1..=64).contains(&s.len()) && s.bytes().all(|b| b.is_ascii_alphanumeric() || b"_-./#".contains(&b));
    ok.then_some(s)
}

fn to_paise(rupees: f64) -> Option<i64> {
    (0.0..1e11).contains(&rupees).then(|| (rupees * 100.0).round() as i64)
}

#[derive(Serialize)]
struct Ad {
    title: String,
    body: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    image_url: Option<String>,
    /// What the shopper gets for clicking. The code itself is not in here.
    #[serde(skip_serializing_if = "Option::is_none")]
    reward: Option<String>,
    /// True when the shopper's past orders or clicks helped this ad, or are why it is here.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    personal: bool,
    click_url: String,
    impression_url: String,
}

const CORS: (header::HeaderName, &str) = (header::ACCESS_CONTROL_ALLOW_ORIGIN, "*");
const NO_STORE: (header::HeaderName, &str) = (header::CACHE_CONTROL, "no-store");

/// Fails when the database has not been read for a minute.
async fn health(State(app): Shared) -> Response {
    if app.inventory.age() > 60 {
        return (StatusCode::SERVICE_UNAVAILABLE, "inventory is old").into_response();
    }
    "ok".into_response()
}

async fn serve(
    State(app): Shared,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    headers: HeaderMap,
    Form(q): Form<AdRequest>,
) -> Response {
    let started = Instant::now();
    if !app.ad_limit.allow(&app.ip(&headers, peer)) {
        app.metrics.ad("limited", started);
        return (StatusCode::TOO_MANY_REQUESTS, [CORS, NO_STORE]).into_response();
    }
    match choose(&app, &headers, peer, q) {
        Some(ad) => {
            app.metrics.ad("filled", started);
            ([CORS, NO_STORE], Json(ad)).into_response()
        }
        None => {
            app.metrics.ad("empty", started);
            (StatusCode::NO_CONTENT, [CORS, NO_STORE]).into_response()
        }
    }
}

fn choose(app: &App, headers: &HeaderMap, peer: SocketAddr, q: AdRequest) -> Option<Ad> {
    let snapshot = app.inventory.snapshot();
    let slot = snapshot.slots.get(&q.slot)?;
    let (page, host) = targeting::page_key(&q.url)?;
    let issued = now();
    let signed = q.token.as_deref().and_then(|t| shop_token::open(t, &slot.key, issued));
    let amount = signed.as_ref().and_then(|s| s.amount).or(q.amount).and_then(to_paise);
    if !targeting::host_allowed(&host, &slot.domain) || !slot.takes_order(amount) {
        return None;
    }
    // Browsers set Origin themselves, so a copied slot id fails on another site.
    let origin = text(headers, header::ORIGIN);
    if !origin.is_empty()
        && !targeting::page_key(origin).is_some_and(|(_, h)| targeting::host_allowed(&h, &slot.domain))
    {
        return None;
    }
    let agent = text(headers, header::USER_AGENT);
    if targeting::is_bot(agent) {
        return None;
    }
    let device = targeting::device(agent);
    let hour = ((issued + IST_OFFSET) / 3600 % 24) as u8;

    let model = app.inventory.model();
    let slot_text = q.slot.to_string();
    let shopper = signed.as_ref().map(|s| app.shoppers.shopper(&s.sub));
    let seen = match &shopper {
        Some(s) => app.inventory.seen.by(s, ist_day(issued)),
        None => app.inventory.seen.by(&app.visitor(headers, peer), ist_day(issued)),
    };
    let agreed = signed.as_ref().is_some_and(|s| s.personal);
    let knows_histories = model.as_ref().as_ref().is_some_and(ctr::Model::knows_histories);
    let mut past = match &shopper {
        Some(s) if agreed => app.inventory.histories.of(s, issued, |of| slot.may_use(snapshot.slots.get(&of))),
        _ => Default::default(),
    };
    // Shoppers without a history get the same ads either way, so they are not in the test.
    let history_used = shopper.as_ref().filter(|_| past != Default::default() && knows_histories).map(|s| app.shoppers.bucket("history", s) < app.history_pct);
    if history_used == Some(false) {
        past = Default::default();
    }
    let ranker = model.as_ref().as_ref().map(|m| m.ranker(&slot_text, device, hour, &past));
    let hits = snapshot.book.matches(&page);
    let fits: Vec<_> = snapshot
        .campaigns
        .iter()
        .zip(slot.welcome(&snapshot.campaigns))
        .filter(|(c, welcome)| {
            **welcome
                && (c.device == "any" || c.device == device)
                && c.bid_paise >= slot.floor_paise
                && slot.takes_brand(&c.advertiser)
                && !seen::capped(&seen, c.id, c.frequency_cap)
                && c.targeting.fit(&hits)
        })
        .map(|(c, _)| (c, ranker.as_ref().map_or(Guess { ctr: ctr::DEFAULT_CTR, plain: ctr::DEFAULT_CTR }, |r| r.guess(&c.id_text))))
        .collect();
    let scored = |of: fn(&Guess) -> f64| fits.iter().map(|(c, g)| (*c, of(g))).collect::<Vec<_>>();
    let impression = Uuid::new_v4();
    let roll = Uuid::new_v4().as_u128() >> 64;
    let explore = (roll % 100 < app.explore_pct).then_some((roll / 100) as usize);
    let held_back = |c: &Campaign| {
        let shopper = shopper.as_ref().filter(|_| c.holdout_pct > 0)?;
        Some(app.shoppers.bucket(&c.id_text, shopper) < c.holdout_pct)
    };
    let (won, tested) = pick::run(&scored(|g| g.ctr), slot.floor_paise, explore, held_back);
    for (campaign, held_back) in tested {
        let person = lift::Person { campaign, shopper: shopper.clone()?, held_back };
        if app.lift.try_send(person).is_err() {
            app.metrics.failures.inc();
        }
    }
    let (winner, price_paise) = won?;
    let (c, guess) = &fits[winner];
    let personal = history_used == Some(true)
        && (guess.ctr > guess.plain && !(explore.is_some() && c.learning)
            || pick::run(&scored(|g| g.plain), slot.floor_paise, explore, held_back).0.is_none_or(|(i, _)| i != winner));

    let ticket = app.signer.seal(&Ticket {
        impression,
        campaign: c.id,
        slot: q.slot,
        price_paise,
        device: device.into(),
        hour,
        issued,
        personal: agreed,
        history_used,
        shopper,
        order: signed.and_then(|s| s.order).or(q.order).and_then(order_ref),
    });
    Some(Ad {
        title: c.title.clone(),
        body: c.body.clone(),
        image_url: c.image_url.clone(),
        reward: Some(c.reward.clone()).filter(|r| !r.is_empty()),
        personal,
        click_url: format!("{}/v1/click?t={ticket}", app.public_url),
        impression_url: format!("{}/v1/impression?t={ticket}", app.public_url),
    })
}

#[derive(Deserialize)]
struct TicketQuery {
    t: String,
}

impl App {
    fn ip(&self, headers: &HeaderMap, peer: SocketAddr) -> String {
        // The last entry is the one our own proxy added; earlier ones can be made up.
        let forwarded = headers
            .get_all("x-forwarded-for")
            .iter()
            .next_back()
            .and_then(|v| v.to_str().ok())
            .and_then(|v| v.rsplit(',').next())
            .map(|v| v.trim().to_owned());
        match forwarded {
            Some(ip) if self.trust_proxy => ip,
            _ => peer.ip().to_string(),
        }
    }

    fn visitor(&self, headers: &HeaderMap, peer: SocketAddr) -> String {
        let ip = self.ip(headers, peer);
        self.signer.visitor(ist_day(now()), &ip, text(headers, header::USER_AGENT))
    }
}

type AnyError = Box<dyn std::error::Error + Send + Sync>;

async fn impression(
    State(app): Shared,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    headers: HeaderMap,
    Query(q): Query<TicketQuery>,
) -> Response {
    let refused = targeting::is_bot(text(&headers, header::USER_AGENT)) || !app.ad_limit.allow(&app.ip(&headers, peer));
    if let Some(t) = app.signer.open(&q.t, now()).filter(|_| !refused) {
        let visitor = app.visitor(&headers, peer);
        let saved: Result<(), AnyError> = async {
            app.pool
                .get()
                .await?
                .execute(
                    "insert into impressions (id, campaign_id, slot_id, price_paise, visitor_hash, device, hour_ist, order_ref, shopper_hash, personal, history_used)
                     select $1, $2, $3, $4, $5, $6, $7, $8, s, $10 and s is not null, case when s is not null then $12::bool end
                     from (select case when not exists (select 1 from forgotten_shoppers
                             where shopper_hash = $9 and forgotten_at >= to_timestamp($11::bigint)) then $9::text end s) who
                     on conflict (id) do nothing",
                    &[&t.impression, &t.campaign, &t.slot, &t.price_paise, &visitor, &t.device, &i16::from(t.hour), &t.order, &t.shopper, &t.personal, &t.issued, &t.history_used],
                )
                .await?;
            let person = t.shopper.as_deref().unwrap_or(&visitor);
            app.inventory.seen.record(t.impression, person, t.campaign, ist_day(now()), now());
            Ok(())
        }
        .await;
        if let Err(e) = saved {
            app.metrics.failures.inc();
            tracing::error!("impression not saved: {e}");
            return StatusCode::SERVICE_UNAVAILABLE.into_response();
        }
    }
    const GIF: &[u8] = b"GIF89a\x01\0\x01\0\x80\0\0\0\0\0\0\0\0!\xf9\x04\x01\0\0\0\0,\0\0\0\0\x01\0\x01\0\0\x02\x02D\x01\0;";
    ([(header::CONTENT_TYPE, "image/gif"), NO_STORE], GIF).into_response()
}

/// The landing page comes from the database, never from the request, so this
/// cannot be used to redirect people to an arbitrary site.
async fn click(
    State(app): Shared,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    headers: HeaderMap,
    Query(q): Query<TicketQuery>,
) -> Response {
    let Some(t) = app.signer.open(&q.t, now()) else {
        return (StatusCode::GONE, "This ad link has expired.").into_response();
    };
    if !app.click_limit.allow(&app.ip(&headers, peer)) {
        app.metrics.clicks.with_label_values(&["limited"]).inc();
        return (StatusCode::TOO_MANY_REQUESTS, "Too many clicks. Try again in a minute.").into_response();
    }
    let bot = targeting::is_bot(text(&headers, header::USER_AGENT));
    let visitor = app.visitor(&headers, peer);
    let result: Result<(String, Option<(String, String)>), AnyError> = async {
        let db = app.pool.get().await?;
        let row = db.query_one("select landing_url, reward_text from campaigns where id = $1", &[&t.campaign]).await?;
        let (landing, reward): (String, String) = (row.get(0), row.get(1));
        let mut code = None;
        // A failed charge must not stop the visitor from reaching the page.
        match db.query_one("select charge_click($1, $2, $3)", &[&t.impression, &visitor, &bot]).await {
            Ok(r) => {
                app.metrics.clicks.with_label_values(&[r.get::<_, &str>(0)]).inc();
                if !reward.is_empty() {
                    code = db.query_one("select claim_reward($1, $2)", &[&t.impression, &visitor]).await?.get::<_, Option<String>>(0);
                }
            }
            Err(e) => {
                app.metrics.failures.inc();
                tracing::error!("click {} not recorded: {e}", t.impression);
            }
        }
        Ok((landing, code.map(|c| (reward, c))))
    }
    .await;
    match result {
        Ok((url, None)) => ([NO_STORE], Redirect::to(&url)).into_response(),
        Ok((url, Some((reward, code)))) => reward_page(&url, &reward, &code),
        Err(e) => {
            app.metrics.failures.inc();
            tracing::error!("click failed: {e}");
            (StatusCode::SERVICE_UNAVAILABLE, "This ad is not available right now.").into_response()
        }
    }
}

fn escape(s: &str) -> String {
    s.replace('&', "&amp;").replace('<', "&lt;").replace('>', "&gt;").replace('"', "&quot;")
}

/// Shows the code before the shop opens, because the shop cannot show it.
fn reward_page(url: &str, reward: &str, code: &str) -> Response {
    let page = include_str!("reward.html")
        .replace("{url}", &escape(url))
        .replace("{reward}", &escape(reward))
        .replace("{code}", &escape(code));
    let policy = (header::CONTENT_SECURITY_POLICY, "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'");
    ([(header::CONTENT_TYPE, "text/html; charset=utf-8"), NO_STORE, policy], page).into_response()
}

async fn tag() -> Response {
    (
        [(header::CONTENT_TYPE, "text/javascript; charset=utf-8"), (header::CACHE_CONTROL, "public, max-age=300")],
        include_str!("tag.js"),
    )
        .into_response()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn example_and_short_secrets_are_refused() {
        assert!(good_secret("S", "change-me-to-at-least-32-random-characters".into()).is_err());
        assert!(good_secret("S", "short".into()).is_err());
        assert!(good_secret("S", "0123456789abcdef0123456789abcdef".into()).is_ok());
    }
}
