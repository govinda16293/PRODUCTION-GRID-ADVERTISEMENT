//! Click prediction and recommendations. Python trains the model; this only
//! reads its weights, so no Python runs while an ad is being served.
//!
//! Most weights belong to one thing, such as `campaign=C` or `hour=9`. Those with
//! a `>` say how one thing changes a campaign's chance:
//!
//! - `here=S>C`: the order was just paid at S. This needs no shopper id.
//! - `bought=S>C`: the shopper ordered at S before. Counts ln(1 + orders) times.
//! - `clicked=D>C`: the shopper clicked campaign D before.
//! - `passed=C`: the shopper saw this campaign before and did not click.

use crate::history::Past;
use serde::Deserialize;
use std::collections::HashMap;

pub const DEFAULT_CTR: f64 = 0.01;

type ByCampaign = HashMap<String, f64>;

#[derive(Deserialize)]
struct Saved {
    version: u32,
    intercept: f64,
    weights: HashMap<String, f64>,
}

#[derive(Debug)]
pub struct Model {
    intercept: f64,
    weights: HashMap<String, f64>,
    /// The weights with a `>`, by the part before it.
    pairs: HashMap<String, ByCampaign>,
}

/// The model for one request. What is the same for every ad is added up once.
pub struct Ranker<'a> {
    model: &'a Model,
    base: f64,
    here: Option<&'a ByCampaign>,
    past: Vec<(&'a ByCampaign, f64)>,
    passed: Vec<String>,
}

pub struct Guess {
    pub ctr: f64,
    /// The same without the shopper's history.
    pub plain: f64,
}

impl Model {
    pub fn parse(json: &str) -> Result<Self, String> {
        let m: Saved = serde_json::from_str(json).map_err(|e| e.to_string())?;
        // Version 1 had no weights with a `>`.
        if !(1..=2).contains(&m.version) {
            return Err(format!("unsupported model version {}", m.version));
        }
        if !m.intercept.is_finite() || m.weights.values().any(|w| !w.is_finite()) {
            return Err("model has a weight that is not a number".into());
        }
        let (mut weights, mut pairs) = (HashMap::new(), HashMap::<String, ByCampaign>::new());
        for (key, w) in m.weights {
            match key.split_once('>') {
                Some((what, campaign)) => {
                    pairs.entry(what.to_owned()).or_default().insert(campaign.to_owned(), w);
                }
                None => {
                    weights.insert(key, w);
                }
            }
        }
        Ok(Self { intercept: m.intercept, weights, pairs })
    }

    pub fn size(&self) -> usize {
        self.weights.len() + self.pairs.values().map(HashMap::len).sum::<usize>()
    }

    /// False for a model that training kept without shoppers' histories.
    pub fn knows_histories(&self) -> bool {
        self.pairs.keys().any(|k| k.starts_with("bought=") || k.starts_with("clicked=")) || self.weights.keys().any(|k| k.starts_with("passed="))
    }

    fn weight(&self, key: &str) -> f64 {
        self.weights.get(key).copied().unwrap_or(0.0)
    }

    /// `past` is empty unless the shopper agreed to recommendations.
    pub fn ranker(&self, slot: &str, device: &str, hour: u8, past: &Past) -> Ranker<'_> {
        let bought = past.bought.iter().map(|(s, n)| (format!("bought={s}"), f64::from(*n).ln_1p()));
        let clicked = past.clicked.iter().map(|c| (format!("clicked={c}"), 1.0));
        Ranker {
            model: self,
            base: self.intercept
                + self.weight(&format!("slot={slot}"))
                + self.weight(&format!("device={device}"))
                + self.weight(&format!("hour={hour}")),
            here: self.pairs.get(&format!("here={slot}")),
            past: bought.chain(clicked).filter_map(|(k, x)| Some((self.pairs.get(&k)?, x))).collect(),
            passed: past.passed.iter().map(|c| c.to_string()).collect(),
        }
    }
}

impl Ranker<'_> {
    /// Something the model never saw adds nothing, so it gets an average rate.
    pub fn guess(&self, campaign: &str) -> Guess {
        let of = |w: &ByCampaign| w.get(campaign).copied().unwrap_or(0.0);
        let mut history: f64 = self.past.iter().map(|(w, x)| of(w) * x).sum();
        if self.passed.iter().any(|c| c == campaign) {
            history += self.model.weight(&format!("passed={campaign}"));
        }
        let z = self.base + self.model.weight(&format!("campaign={campaign}")) + self.here.map_or(0.0, of);
        let chance = |z: f64| (1.0 / (1.0 + (-z).exp())).clamp(0.0005, 0.5);
        Guess { ctr: chance(z + history), plain: chance(z) }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use uuid::Uuid;

    #[derive(Deserialize)]
    struct Contract {
        model: serde_json::Value,
        cases: Vec<Case>,
    }
    #[derive(Deserialize)]
    struct Case {
        campaign: String,
        slot: String,
        device: String,
        hour: u8,
        #[serde(default)]
        bought: HashMap<Uuid, u32>,
        #[serde(default)]
        clicked: Vec<Uuid>,
        #[serde(default)]
        passed: Vec<Uuid>,
        ctr: f64,
    }

    /// Python checks the same file, so training and serving agree on features.
    #[test]
    fn ctr_contract() {
        let c: Contract = serde_json::from_str(include_str!("../../contracts/ctr.json")).unwrap();
        let model = Model::parse(&c.model.to_string()).unwrap();
        assert_eq!(model.size(), c.model["weights"].as_object().unwrap().len());
        for k in c.cases {
            let past = Past { bought: k.bought.into_iter().collect(), clicked: k.clicked, passed: k.passed };
            let got = model.ranker(&k.slot, &k.device, k.hour, &past).guess(&k.campaign);
            assert!((got.ctr - k.ctr).abs() < 1e-9, "{} vs {}", got.ctr, k.ctr);
            assert_eq!(got.ctr != got.plain, past != Past::default());
        }
    }

    #[test]
    fn refuses_bad_models() {
        assert!(Model::parse("{}").is_err());
        assert!(Model::parse(r#"{"version":3,"intercept":0,"weights":{}}"#).is_err());
        assert!(Model::parse(r#"{"version":1,"intercept":0,"weights":{}}"#).is_ok());
    }
}
