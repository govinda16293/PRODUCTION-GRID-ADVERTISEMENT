//! Second-price auction for one ad slot, paid per click.

pub struct Bid<'a> {
    pub advertiser: &'a str,
    pub bid_paise: i64,
    pub ctr: f64,
}

impl Bid<'_> {
    /// What showing this ad is expected to earn.
    fn score(&self) -> f64 {
        self.bid_paise as f64 * self.ctr
    }
}

/// Returns the winner's index and its price per click. The winner pays the
/// least that still beats the best ad of another advertiser, never less than the
/// floor and never more than its own bid. Someone's own second campaign does
/// not push up their price.
pub fn run(bids: &[Bid], floor_paise: i64) -> Option<(usize, i64)> {
    let (winner, best) = bids
        .iter()
        .enumerate()
        .filter(|(_, b)| b.bid_paise >= floor_paise)
        .max_by(|a, b| a.1.score().total_cmp(&b.1.score()))?;
    let runner_up = bids
        .iter()
        .filter(|b| b.bid_paise >= floor_paise && b.advertiser != best.advertiser)
        .map(Bid::score)
        .fold(0.0, f64::max);
    let price = (runner_up / best.ctr).ceil() as i64;
    Some((winner, price.max(floor_paise).min(best.bid_paise)))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn bid(advertiser: &str, bid_paise: i64, ctr: f64) -> Bid<'_> {
        Bid { advertiser, bid_paise, ctr }
    }

    #[test]
    fn better_ad_beats_higher_bid() {
        // 500 * 0.04 = 20 beats 1000 * 0.01 = 10; it pays 10 / 0.04 = 250.
        assert_eq!(run(&[bid("a", 1000, 0.01), bid("b", 500, 0.04)], 100), Some((1, 250)));
    }

    #[test]
    fn alone_pays_floor() {
        assert_eq!(run(&[bid("a", 1000, 0.01)], 100), Some((0, 100)));
        assert_eq!(run(&[bid("a", 1000, 0.01), bid("a", 900, 0.01)], 100), Some((0, 100)));
    }

    #[test]
    fn below_floor_is_out() {
        assert_eq!(run(&[bid("a", 99, 0.5)], 100), None);
        assert_eq!(run(&[], 100), None);
        assert_eq!(run(&[bid("a", 99, 0.5), bid("b", 200, 0.01)], 100), Some((1, 100)));
    }

    #[test]
    fn price_never_exceeds_bid() {
        for (x, y) in [(101, 101), (333, 332), (999, 998)] {
            let (i, price) = run(&[bid("a", x, 0.013), bid("b", y, 0.013)], 100).unwrap();
            assert!(price <= [x, y][i]);
        }
    }
}
