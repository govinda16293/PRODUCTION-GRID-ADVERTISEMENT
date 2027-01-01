// Browser copies of the platform's rules, so the demo needs no server. The real
// ones are api/internal/policy (Go), adserver/src/auction.rs and ctr.rs (Rust).
// check.js compares this file with them.

const COPY_RULES = [
  [/\b(?:guaranteed|assured|risk[\s-]*free)\s+(?:\w+\s+)?(?:returns?|profits?|income)\b/i, "rejected", "Promises guaranteed returns"],
  [/\b(?:double\s+your\s+money|pais[ae]\s+double)\b/i, "rejected", "Promises to double money"],
  [/\b(?:satta|matka|casino|betting)\b/i, "rejected", "Advertises gambling"],
  [/\b(?:miracle|100\s*%)\s+cure\b/i, "rejected", "Makes a medical cure claim"],
  [/पैस[ाे]\s*(?:डबल|दोगुन[ाे])/, "rejected", "Promises to double money"],
  [/(?:गारंटीड|गारंटी|पक्का)\s*(?:रिटर्न|मुनाफ़?ा|कमाई)/, "rejected", "Promises guaranteed returns"],
  [/सट्टा|मटका|जुआ/, "rejected", "Advertises gambling"],
  [/\bk[\s.]*y[\s.]*c\b[^.!?\n]{0,40}\b(?:expir\w*|suspend\w*|block\w*|deactivat\w*|khatam|band)\b/i, "rejected", "Warns about KYC like a fake bank message"],
  [/\b(?:account|khata|card|sim|number|upi)\s+(?:\w+\s+){0,3}(?:block\w*|suspend\w*|deactivat\w*|band\s+ho)\b/i, "rejected", "Threatens to block an account like a fake bank message"],
  [/\b(?:share|send|tell|enter|batao|bhej\w*|daal\w*)\s+(?:\w+\s+){0,3}(?:otp|cvv|pin|password)\b/i, "rejected", "Asks for an OTP, PIN or password"],
  [/\b(?:loan|credit)s?\b[^.!?\n]{0,40}\b(?:(?:no|without|bina)\s+(?:cibil|documents?|papers?|credit\s+check|kagaz)|bad\s+credit)\b|\b(?:no|without|bina)\s+(?:cibil|documents?|credit\s+check)\b[^.!?\n]{0,30}\bloans?\b/i, "rejected", "Offers a loan without checks"],
  [/\b(?:you(?:\s+have|\'ve)?\s+won|lottery|lucky\s+draw|claim\s+your\s+prize|aap\s+jeet)\b/i, "rejected", "Says that people won something"],
  [/\b(?:rummy|poker|teen\s*patti|fantasy\s+(?:cricket|league|team)s?|real\s+money\s+games?)\b/i, "rejected", "Advertises games for real money"],
  [/\b(?:whisk(?:e)?y|vodka|beer|liquor|daaru|gutkha|pan\s*masala|cigarettes?|tobacco|hookah|vapes?|e-?cigarettes?)\b/i, "rejected", "Advertises alcohol or tobacco"],
  [/\b(?:cures?|ilaaj|treats?)\s+(?:\w+\s+){0,2}(?:cancer|diabetes|sugar|asthma|baldness|impotence|arthritis|covid)\b/i, "rejected", "Makes a medical cure claim"],
  [/केवाईसी|(?:खाता|कार्ड|सिम)\s*(?:\S+\s+){0,2}(?:बंद|ब्लॉक)/i, "rejected", "Warns about KYC or a blocked account like a fake bank message"],
  [/लॉटरी|इनाम\s*जीत|रम्मी|तीन\s*पत्ती/i, "rejected", "Advertises gambling"],
  [/शराब|गुटखा|सिगरेट|तंबाकू|तम्बाकू/i, "rejected", "Advertises alcohol or tobacco"],
  [/\b(?:e?-?k[\s.]*y[\s.]*c|aadhaa?r|pan\s+card)\b/i, "pending", "Mentions KYC or an identity document"],
  [/\bloans?\b|\bcredit\s+cards?\b|\budhaar?\b|लोन|कर्ज़?/i, "pending", "Offers credit, so a person checks the lender"],
  [/\b(?:crypto\w*|bitcoin|forex|binary\s+options?|stock\s+tips?|multibagger|trading\s+(?:app|course|tips?|signals?)|sip|mutual\s+funds?|invest\w*)\b|निवेश/i, "pending", "Offers an investment"],
  [/\b(?:earn|kamao|kamaye\w*)\s+(?:\w+\s+){0,2}(?:₹|rs\.?|inr)?\s*\d|\bwork\s+from\s+home\b|घर\s*बैठे\s*कमा/i, "pending", "Promises income"],
  [/\b(?:weight\s+loss|lose\s+\d+\s*kgs?|sex\w*|viagra|abortion|fairness)\b/i, "pending", "Makes a health or body claim"],
  [/\b(?:rbi|reserve\s+bank|uidai|income\s+tax\s+department|police|govt|government)\b|सरकारी/i, "pending", "Speaks for the government"],
  [/(?:^|\D)(?:\+?91[\s-]?|0)?[6-9]\d{4}[\s-]?\d{5}(?:\D|$)/, "pending", "Contains a phone number"],
  [/[!?]{2,}/, "pending", "Repeats punctuation"],
  [/\b[A-Z]{4,}(?:\s+[A-Z]{3,}){2,}\b/, "pending", "Mostly written in capitals"],
];
const LANDING_RULES = [
  [/^https:\/\/(?:www\.)?(?:bit\.ly|tinyurl\.com|t\.co|goo\.gl|cutt\.ly|is\.gd)(?:\/|$)/i, "pending", "Landing page is a shortened link"],
  [/^https:\/\/(?:\d{1,3}\.){3}\d{1,3}(?:[:/]|$)/, "pending", "Landing page is a bare IP address"],
];

const plain = (s) => s.normalize("NFKC").replace(/\p{Cf}/gu, "").normalize("NFC");
const LETTERS = { "@": "a", $: "s", 0: "o", 1: "i", 3: "e", 4: "a" };
const unmask = (s) => s.replace(/[A-Za-z@$][A-Za-z0-9@$]*[@$0134][A-Za-z0-9@$]*[A-Za-z]/g, (w) => w.replace(/[@$0134]/g, (c) => LETTERS[c]));

function review(title, body, landing) {
  const text = plain(`${title}\n${body}`);
  const copies = [text, unmask(text)];
  const hits = [];
  let status = "approved";
  const apply = ([re, result, note], texts) => {
    if (!texts.some((t) => re.test(t))) return;
    hits.push({ note, result, pattern: re.source });
    if (result === "rejected" || status === "approved") status = result;
  };
  COPY_RULES.forEach((r) => apply(r, copies));
  LANDING_RULES.forEach((r) => apply(r, [landing]));
  return { status, hits };
}

// `past` is what a shopper who agreed did before. See adserver/src/ctr.rs.
function predict(model, campaign, slot, device, hour, { bought = {}, clicked = [], passed = [] } = {}) {
  const w = (k) => model.weights[k] ?? 0;
  const pairs = [[`here=${slot}`, 1], ...Object.entries(bought).map(([s, n]) => [`bought=${s}`, Math.log1p(n)]), ...clicked.map((c) => [`clicked=${c}`, 1])];
  const z = model.intercept + w(`campaign=${campaign}`) + w(`slot=${slot}`) + w(`device=${device}`) + w(`hour=${hour}`)
    + pairs.reduce((sum, [k, x]) => sum + x * w(`${k}>${campaign}`), 0) + (passed.includes(campaign) ? w(`passed=${campaign}`) : 0);
  return Math.min(0.5, Math.max(0.0005, 1 / (1 + Math.exp(-z))));
}

// The winner pays the least that still beats the best ad of another shop.
function auction(bids, floor) {
  const able = bids.filter((b) => b.bid >= floor);
  if (!able.length) return null;
  const score = (b) => b.bid * b.ctr;
  const winner = able.reduce((a, b) => (score(b) >= score(a) ? b : a));
  const second = Math.max(0, ...able.filter((b) => b.shop !== winner.shop).map(score));
  return { winner, price: Math.min(winner.bid, Math.max(floor, Math.ceil(second / winner.ctr))) };
}

const find = (patterns, text) => patterns.find((p) => new RegExp(p, "i").test(text));

// Sorts every ad into bidders and those left out, with the reason.
// `site.refused` holds shops that the owner blocked, `seen` the views today by shop.
function choose(adverts, site, page, device, hour, model, { seen = {}, past, floor = 100 } = {}) {
  const bids = [], out = [];
  for (const ad of adverts) {
    const excluded = find(ad.exclude, page);
    const blocked = find(site.block, `${ad.title}\n${ad.body}\n${ad.reward}`);
    if (site.refused?.includes(ad.shop)) out.push({ ...ad, why: `${site.name} blocks this brand`, refused: true });
    else if (ad.cap && (seen[ad.shop] ?? 0) >= ad.cap) out.push({ ...ad, why: `this shopper has seen it ${ad.cap} times today` });
    else if (blocked) out.push({ ...ad, why: `${site.name} blocks ads with`, pattern: blocked });
    else if (excluded) out.push({ ...ad, why: "this advertiser avoids pages with", pattern: excluded });
    else if (ad.include.length && !find(ad.include, page)) out.push({ ...ad, why: "this advertiser wants only pages with", pattern: ad.include.join("  or  ") });
    else bids.push({ ...ad, ctr: predict(model, ad.id, site.slot, device, hour, past) });
  }
  bids.sort((a, b) => b.bid * b.ctr - a.bid * a.ctr);
  return { bids, out, result: auction(bids, floor) };
}

// Extra buyers for every 100 shoppers, and the range that likely holds the true
// value. The same sum as lift.work in api/internal/web/lift.go.
function lift({ shown, shownBought, held, heldBought, spent }) {
  const p = shownBought / shown, q = heldBought / held;
  // Holds for daily looks too. See margin in recommend.go.
  const v = (p * (1 - p)) / shown + (q * (1 - q)) / held, scale = 0.01 ** 2;
  const margin = Math.sqrt(((v * (v + scale)) / scale) * (2 * Math.log(1 / 0.05) + Math.log((v + scale) / v)));
  const [extra, low, high] = [p - q, p - q - margin, p - q + margin].map((x) => 100 * x);
  const early = Math.min(shownBought, heldBought, shown - shownBought, held - heldBought) < 10;
  const verdict = early ? "too_early" : low > 0 ? "more" : high < 0 ? "fewer" : "no_difference_seen";
  return { p, q, extra, low, high, verdict, cost: spent / ((p - q) * shown) };
}

if (typeof module !== "undefined") module.exports = { review, predict, auction, choose, lift };
