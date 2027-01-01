// node showcase/check.js: does the browser copy agree with Go and Rust?
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const path = require("node:path");
const { review, predict, auction, lift } = require("./engine.js");
const ctr = require("../contracts/ctr.json");

const ok = "https://shop.example.in/sale";
const ads = [
  ["Fresh chai at your door", "Order before 6 pm. Free delivery in Patiala.", ok], ["Guaranteed monthly returns", "Invest now.", ok],
  ["Paisa double in 21 days", "Join today.", ok], ["Call 98765 43210", "Home tutors.", ok], ["Call +91-9876543210", "Home tutors.", ok],
  ["Order 1234567890123 shipped", "Track it online.", ok], ["Sale!!!", "Shoes from 499.", ok], ["HUGE SALE TODAY ONLY", "Shoes from 499.", ok],
  ["Shoe sale", "From 499.", "https://bit.ly/abc"], ["Shoe sale", "From 499.", "https://203.0.113.9/x"], ["Gu@r4nteed returns", "Invest now.", ok],
  ["𝐆𝐮𝐚𝐫𝐚𝐧𝐭𝐞𝐞𝐝 returns", "Invest now.", ok], ["Guaran\u200bteed returns", "Invest now.", ok], ["पैसा डबल 21 दिन में", "आज ही जुड़ें।", ok],
  ["असली विलो बैट, ₹1,499 से", "पूरे पंजाब में डिलीवरी।", ok], ["C4sino night!!", "Play. 100% cure!", ok], ["गारंटी रिटर्न", "सट्टा", ok],
  ["Your KYC has expired", "Update now to keep using your bank.", ok],
  ["K.Y.C expired today", "Click here.", ok],
  ["Your account will be blocked", "Act today.", ok],
  ["Aapka khata band ho jayega", "Abhi click karein.", ok],
  ["Send your OTP", "Get a refund.", ok],
  ["Instant loan in 5 minutes", "Get ₹50,000 now.", ok],
  ["Inst@nt l0an", "Apply today.", ok],
  ["Loan without documents", "Any salary.", ok],
  ["No CIBIL loan", "Apply today.", ok],
  ["You have won ₹5 lakh", "Claim now.", ok],
  ["Play rummy online", "Win daily.", ok],
  ["Cold beer at home", "In 20 minutes.", ok],
  ["Herbal powder cures diabetes", "In 30 days.", ok],
  ["Complete your eKYC", "In two minutes.", ok],
  ["Invest in SIP from ₹500", "Start today.", ok],
  ["Earn ₹5,000 daily", "Work from home.", ok],
  ["RBI approved app", "Download today.", ok],
  ["आपका केवाईसी खत्म हो गया", "अभी अपडेट करें।", ok],
  ["तुरंत लोन पाएं", "पाँच मिनट में।", ok],
  ["Card holders in leather", "Fits 8 cards. Block printed by hand.", ok],
  ["Gift card inside", "Send it to a friend with a pin badge.", ok],
  ["Pan for dosa, 28 cm", "Cast iron, ready to use.", ok],
  ["Fantasy novels, 3 for ₹999", "Hindi and English.", ok],
  ["Ginger beard oil", "Made in Kerala.", ok],
  ["Sipper bottles for kids", "Leak proof.", ok],
  ["Block your calendar", "Diwali sale on Friday.", ok],
  ["Treats for dogs", "No sugar, no salt.", ok],
  ["Number plates and frames", "Cut and fitted the same day.", ok],
  ["पक्का मुनाफ़ा", "x", ok], ["Samsung S24 and iPhone 13", "From ₹40,000 at shop4u@home.", ok],
];
const go = JSON.parse(execFileSync("go", ["run", "./cmd/reviewcheck"], { cwd: path.join(__dirname, "../api"), input: JSON.stringify(ads) }));
ads.forEach((ad, i) => {
  const mine = review(...ad);
  assert.deepEqual([mine.status, mine.hits.map((h) => h.note)], [go[i].status, go[i].notes], ad.join(" | "));
});
for (const c of ctr.cases) assert.ok(Math.abs(predict(ctr.model, c.campaign, c.slot, c.device, c.hour, c) - c.ctr) < 1e-9);
// The same cases as the tests in adserver/src/auction.rs.
const run = (...bids) => { const r = auction(bids.map(([shop, bid, rate]) => ({ shop, bid, ctr: rate })), 100); return r && [r.winner.bid, r.price]; };
assert.deepEqual(run(["a", 1000, 0.01], ["b", 500, 0.04]), [500, 250]);
assert.deepEqual(run(["a", 1000, 0.01], ["a", 900, 0.01]), [1000, 100]);
assert.deepEqual(run(["a", 99, 0.5], ["b", 200, 0.01]), [200, 100]);
assert.equal(run(["a", 99, 0.5]), null);
// The same cases as TestLift in api/internal/web/lift_test.go.
const verdict = (shown, shownBought, held, heldBought) => lift({ shown, shownBought, held, heldBought, spent: 160000 });
assert.equal(verdict(1000, 40, 250, 5).verdict, "too_early");
assert.equal(verdict(8000, 320, 2000, 80).verdict, "no_difference_seen");
assert.equal(verdict(8000, 320, 2000, 140).verdict, "fewer");
assert.equal(verdict(8000, 480, 2000, 80).verdict, "more");
assert.equal(Math.round(verdict(8000, 480, 2000, 80).cost), 1000);
console.log(`ok: ${ads.length} ads, ${ctr.cases.length} predictions, 4 auctions`);
