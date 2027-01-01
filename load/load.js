// Speed test for the ad server. load/run.sh prepares a database and runs it.
//
// Each part runs alone for the same time, with every virtual user waiting for an
// answer before it asks again. So "requests a second" is what the server and k6
// reach together on this machine, not what a given number of shoppers would send.
import http from "k6/http";
import { check } from "k6";
import { hmac, sha256 } from "k6/crypto";
import encoding from "k6/encoding";
import exec from "k6/execution";
import { SharedArray } from "k6/data";

const { ADS = "http://127.0.0.1:8081", SHOPPER_SECRET, SHOP, SLOT, SECONDS = "15", USERS = "32" } = __ENV;
const SHOPPERS = 3000;
const PAGE = "https://phone-wala.example/order/success?cat=mobile&amount=";

const b64 = (s) => encoding.b64encode(s, "rawurl");
const tokens = new SharedArray("tokens", () => {
  const key = hmac("sha256", SHOPPER_SECRET, `shop key\n${SHOP}\n1`, "base64rawurl");
  const exp = Math.floor(Date.now() / 1000) + 840;
  return Array.from({ length: SHOPPERS }, (_, n) => {
    const body = `${b64('{"alg":"HS256"}')}.${b64(JSON.stringify({ sub: sha256(`shopper ${n}`, "hex"), exp, personal: true }))}`;
    return `${body}.${hmac("sha256", key, body, "base64rawurl")}`;
  });
});

const parts = {
  view: "An ad, then counting it as seen (this also gives every shopper a history)",
  choose: "Choosing an ad, shopper not known",
  history: "Choosing an ad from the shopper's history",
  click: "An ad, its view, and a charged click",
};
const length = Number(SECONDS);
export const options = {
  summaryTrendStats: ["med", "p(99)"],
  scenarios: Object.fromEntries(Object.keys(parts).map((name, i) => [name, {
    executor: "constant-vus", exec: name, vus: Number(USERS), duration: `${length}s`, startTime: `${i * (length + 3)}s`, gracefulStop: "2s",
  }])),
  thresholds: {
    checks: ["rate>0.999"],
    ...Object.fromEntries(Object.keys(parts).flatMap((p) => ["ad", "view", "click"].map((step) => [`http_req_duration{scenario:${p},step:${step}}`, ["p(99)<200"]]))),
    ...Object.fromEntries(Object.keys(parts).map((p) => [`iterations{scenario:${p}}`, ["count>0"]])),
  },
};

const any = (n) => Math.floor(Math.random() * n);
// The ad server limits each address, so every visit comes from another one.
const visitor = () => ({
  "X-Forwarded-For": `10.${any(256)}.${any(256)}.${any(256)}`,
  "User-Agent": "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/131 Mobile Safari/537.36",
});

function ad(headers, token) {
  const form = { slot: SLOT, url: PAGE + (1001 + any(100000)), ...(token ? { token } : {}) };
  const res = http.post(`${ADS}/v1/ad`, form, { headers, tags: { step: "ad", name: "ad" } });
  check(res, { "an ad": (r) => r.status === 200 });
  return res.json();
}

function seen(headers, shown) {
  check(http.get(shown.impression_url, { headers, tags: { step: "view", name: "view" } }), { "a view": (r) => r.status === 200 });
}

export const choose = () => { ad(visitor()); };
export const history = () => { ad(visitor(), tokens[any(SHOPPERS)]); };
export function view() {
  const who = visitor();
  seen(who, ad(who, tokens[exec.scenario.iterationInTest % SHOPPERS]));
}
export function click() {
  const who = visitor();
  const shown = ad(who);
  seen(who, shown);
  const res = http.get(shown.click_url, { headers: who, redirects: 0, tags: { step: "click", name: "click" } });
  check(res, { "a click": (r) => r.status === 303 || r.status === 200 });
}

export function handleSummary({ metrics }) {
  const lines = ["| What | A second | Step | Half within | 99% within |", "| --- | --- | --- | --- | --- |"];
  for (const [p, about] of Object.entries(parts)) {
    const rate = Math.round(metrics[`iterations{scenario:${p}}`].values.count / length).toString().replace(/\B(?=(\d{3})+$)/, ",");
    let first = true;
    for (const step of ["ad", "view", "click"]) {
      const m = metrics[`http_req_duration{scenario:${p},step:${step}}`];
      if (!m?.values["p(99)"]) continue;
      lines.push(`| ${first ? about : ""} | ${first ? rate : ""} | ${step} | ${m.values.med.toFixed(1)} ms | ${m.values["p(99)"].toFixed(1)} ms |`);
      first = false;
    }
  }
  const failed = metrics.checks.values.fails;
  return { stdout: `${lines.join("\n")}\n\n${metrics.checks.values.passes} answers were right, ${failed} were not.\n` };
}
