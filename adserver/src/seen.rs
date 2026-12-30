//! How often each person has seen each campaign today, for frequency caps.
//!
//! Views go into the database, and every copy of the ad server reads new ones
//! back every two seconds. So a cap holds across copies, give or take a view or
//! two within those seconds, and a request never waits for the database.

use std::{
    collections::{HashMap, HashSet},
    sync::RwLock,
};
use uuid::Uuid;

/// Views are read again for this long, because they can be saved out of order.
pub const OVERLAP_SECONDS: i64 = 15;

#[derive(Default)]
struct Day {
    day: i64,
    counts: HashMap<String, Vec<(Uuid, u16)>>,
    /// Views counted lately, by when they were counted.
    recent: HashSet<Uuid>,
    older: HashSet<Uuid>,
    swapped: i64,
}

#[derive(Default)]
pub struct Seen(RwLock<Day>);

impl Seen {
    pub fn record(&self, view: Uuid, person: &str, campaign: Uuid, day: i64, now: i64) {
        let mut s = self.0.write().unwrap();
        if s.day != day {
            *s = Day { day, swapped: now, ..Day::default() };
        }
        if now - s.swapped > 4 * OVERLAP_SECONDS {
            s.older = std::mem::take(&mut s.recent);
            s.swapped = now;
        }
        if s.older.contains(&view) || !s.recent.insert(view) {
            return;
        }
        if !s.counts.contains_key(person) {
            s.counts.insert(person.to_owned(), vec![]);
        }
        let seen = s.counts.get_mut(person).unwrap();
        match seen.iter_mut().find(|(c, _)| *c == campaign) {
            Some((_, n)) => *n = n.saturating_add(1),
            None => seen.push((campaign, 1)),
        }
    }

    pub fn by(&self, person: &str, day: i64) -> Vec<(Uuid, u16)> {
        let s = self.0.read().unwrap();
        if s.day != day {
            return vec![];
        }
        s.counts.get(person).cloned().unwrap_or_default()
    }
}

/// A cap of 0 means no cap.
pub fn capped(seen: &[(Uuid, u16)], campaign: Uuid, cap: u16) -> bool {
    cap > 0 && seen.iter().any(|(c, n)| *c == campaign && *n >= cap)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn counts_each_view_once_and_forgets_yesterday() {
        let (s, c) = (Seen::default(), Uuid::new_v4());
        let views: Vec<_> = (0..3).map(|_| Uuid::new_v4()).collect();
        for _ in 0..2 {
            for v in &views {
                s.record(*v, "a", c, 1, 100);
            }
        }
        // Read again after the sets have been swapped once.
        s.record(views[0], "a", c, 1, 100 + 4 * OVERLAP_SECONDS + 1);
        assert_eq!(s.by("a", 1), vec![(c, 3)]);
        assert!(capped(&s.by("a", 1), c, 3) && !capped(&s.by("a", 1), c, 4) && !capped(&s.by("a", 1), c, 0));
        assert!(s.by("b", 1).is_empty() && s.by("a", 2).is_empty());
        s.record(Uuid::new_v4(), "a", c, 2, 200);
        assert_eq!(s.by("a", 2), vec![(c, 1)]);
    }
}
