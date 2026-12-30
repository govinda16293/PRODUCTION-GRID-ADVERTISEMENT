//! Token bucket per visitor address, kept in memory.

use std::{collections::HashMap, sync::Mutex, time::Instant};

const MAX_KEYS: usize = 200_000;

pub struct Limiter {
    per_second: f64,
    burst: f64,
    buckets: Mutex<HashMap<String, (f64, Instant)>>,
}

impl Limiter {
    pub fn new(per_second: f64, burst: f64) -> Self {
        Self { per_second, burst, buckets: Mutex::default() }
    }

    pub fn allow(&self, key: &str) -> bool {
        self.allow_at(key, Instant::now())
    }

    fn allow_at(&self, key: &str, now: Instant) -> bool {
        let mut buckets = self.buckets.lock().unwrap();
        if buckets.len() >= MAX_KEYS {
            // A bucket that has filled up again is the same as no bucket.
            let full = self.burst / self.per_second;
            buckets.retain(|_, (_, seen)| now.duration_since(*seen).as_secs_f64() < full);
            if buckets.len() >= MAX_KEYS {
                buckets.clear();
            }
        }
        let (left, seen) = buckets.entry(key.to_owned()).or_insert((self.burst, now));
        *left = (*left + now.duration_since(*seen).as_secs_f64() * self.per_second).min(self.burst);
        *seen = now;
        if *left < 1.0 {
            return false;
        }
        *left -= 1.0;
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;

    #[test]
    fn burst_then_refill() {
        let (l, t) = (Limiter::new(2.0, 3.0), Instant::now());
        assert_eq!((0..5).filter(|_| l.allow_at("a", t)).count(), 3);
        assert!(l.allow_at("b", t));
        assert_eq!((0..5).filter(|_| l.allow_at("a", t + Duration::from_secs(1))).count(), 2);
    }
}
