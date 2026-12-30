//! Numbers for Prometheus.

use prometheus::{Encoder, HistogramOpts, HistogramVec, IntCounter, IntCounterVec, IntGauge, Opts, Registry, TextEncoder};
use std::time::Instant;

pub struct Metrics {
    registry: Registry,
    ads: HistogramVec,
    pub clicks: IntCounterVec,
    pub failures: IntCounter,
    age: IntGauge,
}

impl Metrics {
    pub fn new() -> prometheus::Result<Self> {
        let buckets = vec![0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05, 0.25];
        let m = Self {
            registry: Registry::new(),
            ads: HistogramVec::new(
                HistogramOpts::new("adserver_ad_seconds", "Time to choose an ad, by outcome.").buckets(buckets),
                &["outcome"],
            )?,
            clicks: IntCounterVec::new(Opts::new("adserver_clicks_total", "Clicks, by what was done with them."), &["verdict"])?,
            failures: IntCounter::new("adserver_failures_total", "Views and clicks that could not be recorded.")?,
            age: IntGauge::new("adserver_inventory_age_seconds", "Seconds since the database was last read.")?,
        };
        m.registry.register(Box::new(m.ads.clone()))?;
        m.registry.register(Box::new(m.clicks.clone()))?;
        m.registry.register(Box::new(m.failures.clone()))?;
        m.registry.register(Box::new(m.age.clone()))?;
        Ok(m)
    }

    /// Also counts lift test people who could not be written down.
    pub fn failure_counter(&self) -> IntCounter {
        self.failures.clone()
    }

    pub fn ad(&self, outcome: &str, started: Instant) {
        self.ads.with_label_values(&[outcome]).observe(started.elapsed().as_secs_f64());
    }

    pub fn text(&self, inventory_age: i64) -> String {
        self.age.set(inventory_age);
        let mut out = Vec::new();
        if let Err(e) = TextEncoder::new().encode(&self.registry.gather(), &mut out) {
            tracing::error!("metrics: {e}");
        }
        String::from_utf8(out).unwrap_or_default()
    }
}
