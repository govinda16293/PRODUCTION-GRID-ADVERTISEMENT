//! Click prediction. Python trains the model; this only reads its weights, so
//! no Python runs while an ad is being served.

use serde::Deserialize;
use std::collections::HashMap;

pub const DEFAULT_CTR: f64 = 0.01;

#[derive(Debug, Deserialize)]
pub struct Model {
    pub version: u32,
    pub intercept: f64,
    pub weights: HashMap<String, f64>,
}

pub struct Features<'a> {
    pub campaign: &'a str,
    pub slot: &'a str,
    pub device: &'a str,
    pub hour: u8,
}

impl Model {
    pub fn parse(json: &str) -> Result<Self, String> {
        let m: Self = serde_json::from_str(json).map_err(|e| e.to_string())?;
        if m.version != 1 {
            return Err(format!("unsupported model version {}", m.version));
        }
        if !m.intercept.is_finite() || m.weights.values().any(|w| !w.is_finite()) {
            return Err("model has a weight that is not a number".into());
        }
        Ok(m)
    }

    /// Something the model never saw adds nothing, so it gets an average rate.
    pub fn predict(&self, f: &Features) -> f64 {
        let w = |key: String| self.weights.get(&key).copied().unwrap_or(0.0);
        let z = self.intercept
            + w(format!("campaign={}", f.campaign))
            + w(format!("slot={}", f.slot))
            + w(format!("device={}", f.device))
            + w(format!("hour={}", f.hour));
        (1.0 / (1.0 + (-z).exp())).clamp(0.0005, 0.5)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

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
        ctr: f64,
    }

    /// Python checks the same file, so training and serving agree on features.
    #[test]
    fn ctr_contract() {
        let c: Contract = serde_json::from_str(include_str!("../../contracts/ctr.json")).unwrap();
        let model = Model::parse(&c.model.to_string()).unwrap();
        for k in c.cases {
            let got = model.predict(&Features {
                campaign: &k.campaign,
                slot: &k.slot,
                device: &k.device,
                hour: k.hour,
            });
            assert!((got - k.ctr).abs() < 1e-9, "{got} vs {}", k.ctr);
        }
    }

    #[test]
    fn refuses_bad_models() {
        assert!(Model::parse("{}").is_err());
        assert!(Model::parse(r#"{"version":2,"intercept":0,"weights":{}}"#).is_err());
    }
}
