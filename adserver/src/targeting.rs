//! Regex work: which pages a campaign wants, what device is asking, and bots.

use regex::{Regex, RegexBuilder, RegexSet, RegexSetBuilder};
use std::{collections::HashMap, sync::{Arc, LazyLock}};
use url::Url;

/// Caps the memory one advertiser's patterns can take once compiled.
const SIZE_LIMIT: usize = 1 << 20;

#[derive(Debug)]
pub struct Targeting {
    include: RegexSet,
    exclude: RegexSet,
}

impl Targeting {
    pub fn new(include: &[String], exclude: &[String]) -> Result<Self, regex::Error> {
        let set = |patterns: &[String]| {
            RegexSetBuilder::new(patterns)
                .case_insensitive(true)
                .size_limit(SIZE_LIMIT)
                .build()
        };
        Ok(Self { include: set(include)?, exclude: set(exclude)? })
    }

    /// Any exclude wins. No includes means every page.
    pub fn matches(&self, page: &str) -> bool {
        !self.exclude.is_match(page) && (self.include.is_empty() || self.include.is_match(page))
    }
}

/// Every campaign's patterns together. One pass over the page address tells
/// which of them match, instead of one pass for each pattern.
#[derive(Default)]
pub struct Book {
    chunks: Vec<Arc<Chunk>>,
    places: HashMap<String, usize>,
}

struct Chunk {
    patterns: Vec<String>,
    /// None when the patterns are too large together. They then run one by one.
    set: Option<RegexSet>,
    single: Vec<Regex>,
}

/// Small enough that a new campaign needs only a short rebuild.
const CHUNK: usize = 256;

impl Chunk {
    fn new(patterns: &[String]) -> Self {
        let set = RegexSetBuilder::new(patterns)
            .case_insensitive(true)
            .size_limit(64 << 20)
            .dfa_size_limit(16 << 20)
            .build()
            .inspect_err(|e| tracing::warn!("patterns run one by one: {e}"))
            .ok();
        let single = if set.is_some() {
            vec![]
        } else {
            patterns.iter().map(|p| RegexBuilder::new(p).case_insensitive(true).build().expect("checked before")).collect()
        };
        Self { patterns: patterns.to_vec(), set, single }
    }
}

impl Book {
    /// `patterns` must have no repeats, and each must already have compiled.
    /// Parts that did not change are taken from `old`.
    pub fn new(patterns: &[String], old: &Book) -> Self {
        let chunks = patterns
            .chunks(CHUNK)
            .map(|c| old.chunks.iter().find(|o| o.patterns == c).cloned().unwrap_or_else(|| Arc::new(Chunk::new(c))))
            .collect();
        Self { chunks, places: patterns.iter().cloned().enumerate().map(|(i, p)| (p, i)).collect() }
    }

    pub fn holds(&self, patterns: &[String]) -> bool {
        self.places.len() == patterns.len() && self.chunks.iter().flat_map(|c| &c.patterns).eq(patterns)
    }

    pub fn places(&self, patterns: &[String]) -> Vec<usize> {
        patterns.iter().map(|p| self.places[p]).collect()
    }

    pub fn matches(&self, page: &str) -> Vec<bool> {
        let mut out = vec![false; self.places.len()];
        for (n, chunk) in self.chunks.iter().enumerate() {
            match &chunk.set {
                Some(set) => set.matches(page).iter().for_each(|i| out[n * CHUNK + i] = true),
                None => chunk.single.iter().enumerate().for_each(|(i, r)| out[n * CHUNK + i] = r.is_match(page)),
            }
        }
        out
    }
}

/// Where a campaign's patterns are in the book.
#[derive(Default)]
pub struct Places {
    pub include: Vec<usize>,
    pub exclude: Vec<usize>,
}

impl Places {
    /// The same rule as `Targeting::matches`.
    pub fn fit(&self, hits: &[bool]) -> bool {
        !self.exclude.iter().any(|&i| hits[i]) && (self.include.is_empty() || self.include.iter().any(|&i| hits[i]))
    }
}

/// The page address that patterns see, plus its host.
pub fn page_key(raw: &str) -> Option<(String, String)> {
    let mut url = Url::parse(raw.trim()).ok()?;
    if !matches!(url.scheme(), "http" | "https") {
        return None;
    }
    url.set_fragment(None);
    url.set_username("").ok()?;
    url.set_password(None).ok()?;
    let host = url.host_str()?.to_owned();
    Some((url.into(), host))
}

/// True for the publisher's own domain and its subdomains.
pub fn host_allowed(host: &str, domain: &str) -> bool {
    host.strip_suffix(domain)
        .is_some_and(|rest| rest.is_empty() || rest.ends_with('.'))
}

fn pattern(p: &str) -> Regex {
    RegexBuilder::new(p).case_insensitive(true).build().expect("built-in pattern")
}

// "Cubot" is a phone brand, so "bot" right after a "u" does not count.
static BOT: LazyLock<Regex> = LazyLock::new(|| {
    pattern(
        r"(?:^|[^u])bot\b|crawl|spider|slurp|headless|phantomjs|selenium|puppeteer|playwright|lighthouse|facebookexternalhit|^(?:curl|wget|python|java|go-http-client|okhttp|axios|node)\b",
    )
});

static MOBILE: LazyLock<Regex> =
    LazyLock::new(|| pattern(r"\bmobile\b|\bandroid\b|iphone|ipod|opera mini"));

pub fn is_bot(user_agent: &str) -> bool {
    user_agent.trim().is_empty() || BOT.is_match(user_agent)
}

pub fn device(user_agent: &str) -> &'static str {
    if MOBILE.is_match(user_agent) { "mobile" } else { "desktop" }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[derive(serde::Deserialize)]
    struct Case {
        page: String,
        include: Vec<String>,
        exclude: Vec<String>,
        #[serde(rename = "match")]
        want: bool,
    }

    /// The Go API runs the same file, so both services agree on targeting.
    #[test]
    fn targeting_contract() {
        let cases: Vec<Case> =
            serde_json::from_str(include_str!("../../contracts/targeting.json")).unwrap();
        let filler: Vec<String> = (0..CHUNK + 40).map(|i| format!("/filler-{i}/")).collect();
        let fillers = Book::new(&filler, &Book::default());
        for c in cases {
            let t = Targeting::new(&c.include, &c.exclude).unwrap();
            let (page, _) = page_key(&c.page).unwrap();
            assert_eq!(t.matches(&page), c.want, "{} {:?} {:?}", c.page, c.include, c.exclude);

            // The book gives the same answers, wherever the patterns are in it.
            let mut all = filler.clone();
            for p in c.include.iter().chain(&c.exclude) {
                if !all.contains(p) {
                    all.push(p.clone());
                }
            }
            let book = Book::new(&all, &fillers);
            let places = Places { include: book.places(&c.include), exclude: book.places(&c.exclude) };
            assert_eq!(places.fit(&book.matches(&page)), c.want, "book: {} {:?} {:?}", c.page, c.include, c.exclude);
        }
    }

    #[test]
    fn a_new_pattern_rebuilds_only_its_part() {
        let mut all: Vec<String> = (0..CHUNK + 1).map(|i| format!("/{i}/")).collect();
        let old = Book::new(&all, &Book::default());
        assert!(old.holds(&all));
        all.push("/new/".into());
        assert!(!old.holds(&all));
        let new = Book::new(&all, &old);
        assert!(Arc::ptr_eq(&old.chunks[0], &new.chunks[0]) && !Arc::ptr_eq(&old.chunks[1], &new.chunks[1]));
        assert!(new.matches("https://a.in/new/")[CHUNK + 1]);
    }

    #[test]
    fn patterns_too_large_together_still_work() {
        let big: Vec<String> = (0..9).map(|i| format!(r"x{i}\w{{40}}")).collect();
        let chunk = Chunk { set: None, single: big.iter().map(|p| Regex::new(p).unwrap()).collect(), patterns: big.clone() };
        let book = Book { places: big.into_iter().enumerate().map(|(i, p)| (p, i)).collect(), chunks: vec![Arc::new(chunk)] };
        let hits = book.matches(&format!("x7{}", "a".repeat(40)));
        assert_eq!(hits.iter().filter(|h| **h).count(), 1);
    }

    #[test]
    fn hosts() {
        assert!(host_allowed("example.in", "example.in"));
        assert!(host_allowed("news.example.in", "example.in"));
        assert!(!host_allowed("badexample.in", "example.in"));
        assert!(!host_allowed("example.in.evil.com", "example.in"));
        assert!(page_key("javascript:alert(1)").is_none());
    }

    #[test]
    fn user_agents() {
        for bot in ["", "Googlebot/2.1", "curl/8.5.0", "python-requests/2.32", "Mozilla/5.0 HeadlessChrome/131"] {
            assert!(is_bot(bot), "{bot}");
        }
        let phone = "Mozilla/5.0 (Linux; Android 14; CUBOT X70) AppleWebKit/537.36 Chrome/131 Mobile Safari/537.36";
        assert!(!is_bot(phone));
        assert_eq!(device(phone), "mobile");
        let pc = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131 Safari/537.36";
        assert!(!is_bot(pc));
        assert_eq!(device(pc), "desktop");
    }

    #[test]
    fn oversized_pattern_is_refused() {
        assert!(Targeting::new(&[r"(\w{500}){50}".into()], &[]).is_err());
    }
}
