//! Tokens in which a shop's own server says who the shopper is and what they agreed to.
//!
//! They are JWTs signed with HS256, because every language has a library for them.
//! Nothing about a shopper is taken from the page itself: anyone can write there.

use crate::token::Signer;
use base64::{Engine, engine::general_purpose::URL_SAFE_NO_PAD as B64};
use serde::Deserialize;

/// A token is for one visit to one page, so nobody gets to keep it.
const MAX_LIFE_SECONDS: i64 = 900;

#[derive(Debug, PartialEq, Deserialize)]
pub struct Shopper {
    /// SHA-256 of the phone number, as 64 small hex characters.
    pub sub: String,
    pub exp: i64,
    /// The shopper agreed to ads picked from their past orders.
    #[serde(default)]
    pub personal: bool,
    pub order: Option<String>,
    /// The order's value in rupees.
    pub amount: Option<f64>,
}

#[derive(Deserialize)]
struct Header {
    alg: String,
}

pub fn open(token: &str, key: &Signer, now: i64) -> Option<Shopper> {
    let (signed, sig) = token.rsplit_once('.')?;
    let (head, body) = signed.split_once('.')?;
    let header: Header = serde_json::from_slice(&B64.decode(head).ok()?).ok()?;
    if header.alg != "HS256" || !key.verify(signed.as_bytes(), &B64.decode(sig).ok()?) {
        return None;
    }
    let s: Shopper = serde_json::from_slice(&B64.decode(body).ok()?).ok()?;
    let hash = s.sub.len() == 64 && s.sub.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'));
    (hash && s.exp > now && s.exp <= now + MAX_LIFE_SECONDS).then_some(s)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The Go API makes the same key, and the same token with it.
    #[test]
    fn token_contract() {
        let f: serde_json::Value = serde_json::from_str(include_str!("../../contracts/shopper.json")).unwrap();
        let c = &f["shop_token"];
        let text = c["key"].as_str().unwrap();
        let server = Signer::new(f["secret"].as_str().unwrap());
        assert_eq!(server.shop_key(c["shop"].as_str().unwrap(), c["version"].as_i64().unwrap() as i32), text);

        let (key, token, exp) = (Signer::new(text), c["token"].as_str().unwrap(), c["exp"].as_i64().unwrap());
        let s = open(token, &key, exp - 600).unwrap();
        assert_eq!((s.personal, s.order.as_deref(), s.amount), (true, Some("A-1"), Some(649.0)));
        assert_eq!(open(token, &key, exp), None, "expired");
        assert_eq!(open(token, &key, exp - MAX_LIFE_SECONDS - 1), None, "lives too long");
        assert_eq!(open(token, &Signer::new("another shop"), exp - 600), None);
        let parts: Vec<&str> = token.split('.').collect();
        let other = B64.encode(br#"{"alg":"none"}"#);
        assert_eq!(open(&format!("{other}.{}.{}", parts[1], parts[2]), &key, exp - 600), None);
        assert_eq!(open(&format!("{}.{}.", parts[0], parts[1]), &key, exp - 600), None);
        assert_eq!(open("x", &key, exp - 600), None);
    }
}
