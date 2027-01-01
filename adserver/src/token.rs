//! Sealed tickets that tie an impression and a click to the auction they came from.

use aws_lc_rs::aead::{AES_256_GCM, Aad, LessSafeKey, Nonce, UnboundKey};
use base64::{Engine, engine::general_purpose::URL_SAFE_NO_PAD as B64};
use hmac::{Hmac, KeyInit, Mac};
use serde::{Deserialize, Serialize};
use sha2::Sha256;
use uuid::Uuid;

const LIFE_SECONDS: i64 = 3600;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Ticket {
    #[serde(rename = "i")]
    pub impression: Uuid,
    #[serde(rename = "c")]
    pub campaign: Uuid,
    #[serde(rename = "s")]
    pub slot: Uuid,
    #[serde(rename = "p")]
    pub price_paise: i64,
    #[serde(rename = "d")]
    pub device: String,
    #[serde(rename = "h")]
    pub hour: u8,
    #[serde(rename = "t")]
    pub issued: i64,
    /// The website's id for the shopper, already hashed, and its order number.
    #[serde(rename = "u", default, skip_serializing_if = "Option::is_none")]
    pub shopper: Option<String>,
    /// The shopper agreed to recommendations.
    #[serde(rename = "g", default, skip_serializing_if = "std::ops::Not::not")]
    pub personal: bool,
    /// Whether their history counted. Empty when they have none. See `App::history_pct`.
    #[serde(rename = "hu", default, skip_serializing_if = "Option::is_none")]
    pub history_used: Option<bool>,
    #[serde(rename = "o", default, skip_serializing_if = "Option::is_none")]
    pub order: Option<String>,
}

#[derive(Clone)]
pub struct Signer(Hmac<Sha256>);

impl Signer {
    pub fn new(secret: &str) -> Self {
        Self(Hmac::new_from_slice(secret.as_bytes()).expect("HMAC takes any key length"))
    }

    fn mac(&self, message: &[u8]) -> Hmac<Sha256> {
        let mut m = self.0.clone();
        m.update(message);
        m
    }

    /// Each ticket has a key of its own, made from a random id that goes with it.
    /// So the nonce can stay the same, and no key ever seals two tickets.
    fn ticket_key(&self, salt: &[u8]) -> (LessSafeKey, Nonce) {
        let key = self.mac(&[b"ticket\n", salt].concat()).finalize().into_bytes();
        let key = UnboundKey::new(&AES_256_GCM, &key).expect("SHA-256 has the length of the key");
        (LessSafeKey::new(key), Nonce::assume_unique_for_key([0; 12]))
    }

    /// Nobody else can read or change a sealed ticket. It holds what the brand
    /// pays and our id for the shopper.
    pub fn seal(&self, ticket: &Ticket) -> String {
        let salt = Uuid::new_v4().into_bytes();
        let (key, nonce) = self.ticket_key(&salt);
        let mut body = serde_json::to_vec(ticket).expect("ticket is plain data");
        key.seal_in_place_append_tag(nonce, Aad::empty(), &mut body).expect("a ticket is short");
        B64.encode([&salt[..], &body].concat())
    }

    pub fn open(&self, sealed: &str, now: i64) -> Option<Ticket> {
        let mut raw = B64.decode(sealed).ok()?;
        let (salt, body) = raw.split_at_mut_checked(16)?;
        let (key, nonce) = self.ticket_key(salt);
        let t: Ticket = serde_json::from_slice(key.open_in_place(nonce, Aad::empty(), body).ok()?).ok()?;
        (now - t.issued <= LIFE_SECONDS).then_some(t)
    }

    pub fn verify(&self, message: &[u8], sig: &[u8]) -> bool {
        self.mac(message).verify_slice(sig).is_ok()
    }

    /// The key a shop signs its shopper tokens with. The API shows it to the owner.
    pub fn shop_key(&self, shop: &str, version: i32) -> String {
        B64.encode(self.mac(format!("shop key\n{shop}\n{version}").as_bytes()).finalize().into_bytes())
    }

    /// Turns a website's shopper id into ours. The API makes the same hash from
    /// the ids that advertisers send with their sales.
    pub fn shopper(&self, id: &str) -> String {
        let m = self.mac(format!("shopper\n{id}").as_bytes());
        format!("s{}", B64.encode(&m.finalize().into_bytes()[..16]))
    }

    /// A fixed place from 0 to 99 for this shopper in a test, such as a campaign's lift test.
    pub fn bucket(&self, test: &str, shopper: &str) -> u8 {
        let m = self.mac(format!("lift\n{test}\n{shopper}").as_bytes()).finalize().into_bytes();
        (u32::from_be_bytes([m[0], m[1], m[2], m[3]]) % 100) as u8
    }

    /// Stands in for a visitor for one day without storing their IP address.
    pub fn visitor(&self, day: i64, ip: &str, user_agent: &str) -> String {
        let m = self.mac(format!("visitor\n{day}\n{ip}\n{user_agent}").as_bytes());
        B64.encode(&m.finalize().into_bytes()[..16])
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn round_trip_tamper_and_expiry() {
        let s = Signer::new("k");
        let t = Ticket {
            impression: Uuid::new_v4(),
            campaign: Uuid::new_v4(),
            slot: Uuid::new_v4(),
            price_paise: 250,
            device: "mobile".into(),
            hour: 9,
            issued: 1000,
            shopper: Some("sabc".into()),
            personal: true,
            history_used: Some(true),
            order: None,
        };
        let sealed = s.seal(&t);
        assert_eq!(s.open(&sealed, 1000), Some(t.clone()));
        assert_eq!(s.open(&sealed, 1001 + LIFE_SECONDS), None);
        assert_eq!(Signer::new("other").open(&sealed, 1000), None);
        assert_ne!(s.seal(&t), sealed, "two tickets share a key");
        let raw = B64.decode(&sealed).unwrap();
        assert!(!raw.windows(4).any(|w| w == b"sabc"), "the shopper can be read");
        for i in 0..raw.len() {
            let mut changed = raw.clone();
            changed[i] ^= 1;
            assert_eq!(s.open(&B64.encode(changed), 1000), None);
        }
        for junk in ["", "garbage", &sealed[..20]] {
            assert_eq!(s.open(junk, 1000), None);
        }
    }

    /// The Go API runs the same file, so sales match the people who saw an ad.
    #[test]
    fn shopper_contract() {
        let f: serde_json::Value = serde_json::from_str(include_str!("../../contracts/shopper.json")).unwrap();
        let s = Signer::new(f["secret"].as_str().unwrap());
        for c in f["cases"].as_array().unwrap() {
            assert_eq!(s.shopper(c["shopper"].as_str().unwrap()), c["hash"].as_str().unwrap());
        }
    }

    #[test]
    fn lift_buckets_are_fixed_and_even() {
        let s = Signer::new("k");
        assert_eq!(s.bucket("c", "x"), s.bucket("c", "x"));
        let held = (0..20_000).filter(|i| s.bucket("c", &i.to_string()) < 20).count();
        assert!((3_800..4_200).contains(&held), "{held}");
    }
}
