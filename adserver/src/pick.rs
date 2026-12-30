//! Chooses among the campaigns that fit a page.

use crate::{auction, inventory::Campaign};
use uuid::Uuid;

/// Someone in a lift test: which campaign, and whether its ad was held back.
pub type Tested = (Uuid, bool);

/// `explore` is set for a small share of requests. It holds a random number, and
/// gives the place to a campaign that few people have seen, at the floor price.
/// Without it a new ad could lose every auction and never show what it can do.
///
/// `held_back` says whether this shopper is in a campaign's lift test, and in
/// which group. A held back winner steps aside for the next best ad.
pub fn run(
    fits: &[(&Campaign, f64)],
    floor_paise: i64,
    explore: Option<usize>,
    held_back: impl Fn(&Campaign) -> Option<bool>,
) -> (Option<(usize, i64)>, Vec<Tested>) {
    let mut left: Vec<usize> = (0..fits.len()).filter(|&i| fits[i].0.bid_paise >= floor_paise).collect();
    let mut tested = vec![];
    loop {
        let new: Vec<usize> = match explore {
            Some(_) => left.iter().copied().filter(|&i| fits[i].0.learning).collect(),
            None => vec![],
        };
        let won = if let Some(roll) = explore.filter(|_| !new.is_empty()) {
            Some((new[roll % new.len()], floor_paise))
        } else {
            let bids: Vec<_> = left
                .iter()
                .map(|&i| auction::Bid { advertiser: &fits[i].0.advertiser, bid_paise: fits[i].0.bid_paise, ctr: fits[i].1 })
                .collect();
            auction::run(&bids, floor_paise).map(|(i, price)| (left[i], price))
        };
        let Some((winner, price)) = won else { return (None, tested) };
        let campaign = fits[winner].0;
        match held_back(campaign) {
            Some(true) => {
                tested.push((campaign.id, true));
                left.retain(|&i| i != winner);
            }
            Some(false) => {
                tested.push((campaign.id, false));
                return (Some((winner, price)), tested);
            }
            None => return (Some((winner, price)), tested),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn campaign(advertiser: &str, bid_paise: i64, learning: bool) -> Campaign {
        Campaign { advertiser: advertiser.into(), bid_paise, learning, ..Campaign::example() }
    }

    #[test]
    fn exploring_gives_new_ads_a_place_at_the_floor() {
        let (big, new) = (campaign("a", 1000, false), campaign("b", 200, true));
        let fits = [(&big, 0.01), (&new, 0.01)];
        assert_eq!(run(&fits, 100, None, |_| None).0, Some((0, 200)));
        assert_eq!(run(&fits, 100, Some(7), |_| None).0, Some((1, 100)));
        // Nothing new to try, or it bids under the floor: the normal auction.
        assert_eq!(run(&fits[..1], 100, Some(7), |_| None).0, Some((0, 100)));
        assert_eq!(run(&fits, 300, Some(7), |_| None).0, Some((0, 300)));
    }

    #[test]
    fn a_held_back_winner_steps_aside_and_both_groups_are_noted() {
        let (a, b) = (campaign("a", 1000, false), campaign("b", 500, false));
        let fits = [(&a, 0.01), (&b, 0.01)];
        let (won, tested) = run(&fits, 100, None, |c| (c.id == a.id).then_some(true));
        assert_eq!((won, tested), (Some((1, 100)), vec![(a.id, true)]));
        let (won, tested) = run(&fits, 100, None, |c| (c.id == a.id).then_some(false));
        assert_eq!((won, tested), (Some((0, 500)), vec![(a.id, false)]));
        // The loser of the auction is not part of its own test.
        assert_eq!(run(&fits, 100, None, |c| (c.id == b.id).then_some(true)).1, vec![]);
        assert_eq!(run(&fits[..1], 100, None, |_| Some(true)), (None, vec![(a.id, true)]));
    }
}
