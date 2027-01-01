let me, campaigns = [], editing = null, signingUp = true;

const STATES = {
  "35": "Andaman and Nicobar Islands", "37": "Andhra Pradesh", "12": "Arunachal Pradesh", "18": "Assam", "10": "Bihar",
  "04": "Chandigarh", "22": "Chhattisgarh", "26": "Dadra and Nagar Haveli and Daman and Diu", "07": "Delhi", "30": "Goa",
  "24": "Gujarat", "06": "Haryana", "02": "Himachal Pradesh", "01": "Jammu and Kashmir", "20": "Jharkhand", "29": "Karnataka",
  "32": "Kerala", "38": "Ladakh", "31": "Lakshadweep", "23": "Madhya Pradesh", "27": "Maharashtra", "14": "Manipur",
  "17": "Meghalaya", "15": "Mizoram", "13": "Nagaland", "21": "Odisha", "34": "Puducherry", "03": "Punjab", "08": "Rajasthan",
  "11": "Sikkim", "33": "Tamil Nadu", "36": "Telangana", "16": "Tripura", "09": "Uttar Pradesh", "05": "Uttarakhand", "19": "West Bengal",
};
$("billing").elements.state_code.append(new Option("Choose", ""),
  ...Object.entries(STATES).sort((a, b) => a[1].localeCompare(b[1])).map(([code, name]) => new Option(name, code)));

async function start() {
  me = await api("GET", "/api/me").catch((e) => {
    if (e.status !== 401) say(e.message, true);
    return null;
  });
  $("gate").hidden = !!me;
  $("app").hidden = !me;
  $("logout").hidden = !me;
  $("nav").hidden = !me;
  $("company").textContent = me?.company ?? "";
  if (me) {
    for (const [k, v] of Object.entries(me.billing ?? { name: me.company })) $("billing").elements[k].value = v;
    $("billing-box").open = !!me.tax_state && !me.billing && me.email_verified;
    await refresh();
  }
}
signedOut = async () => { if (me) await start(); };

async function refresh() {
  const [account, list, report, ledger, documents] = await Promise.all([
    api("GET", "/api/me"), api("GET", "/api/campaigns"), api("GET", "/api/reports?days=7"), api("GET", "/api/wallet/ledger"),
    api("GET", "/api/documents"),
  ]);
  me = account;
  campaigns = list;
  $("balance").textContent = rupees(me.balance_paise);
  $("balance").classList.toggle("low", me.balance_paise <= 0);
  $("wallet-note").textContent = me.test_mode ? "Test mode: no real money moves." : "";

  $("unverified").hidden = me.email_verified;
  $("unverified-email").textContent = me.email;
  $("new").disabled = !me.email_verified;
  $("topup").querySelector("button").disabled = !me.email_verified;
  $("billing-box").hidden = !me.tax_state;
  taxNote();

  const kinds = { receipt_voucher: "Receipt voucher", refund_voucher: "Refund voucher", tax_invoice: "Tax invoice", credit_note: "Credit note" };
  $("documents-box").hidden = documents.length === 0;
  $("documents").replaceChildren(...documents.map((d) => el("tr", {},
    el("td", { textContent: new Date(d.issued_at).toLocaleDateString("en-IN", { dateStyle: "medium", timeZone: "Asia/Kolkata" }) }),
    el("td", {}, el("a", { href: `/documents/${d.id}`, target: "_blank", textContent: `${kinds[d.kind]} ${d.number}` })),
    el("td", { className: "n", textContent: rupees(d.taxable_paise + d.cgst_paise + d.sgst_paise + d.igst_paise) }))));

  const names = { topup: "Money added", refund: "Refund to your bank", click: "Click", click_refund: "Money back for a fake click" };
  $("history").hidden = ledger.length === 0;
  $("ledger").replaceChildren(...ledger.map((e) => el("tr", {},
    el("td", { textContent: new Date(e.created_at).toLocaleString("en-IN", { dateStyle: "medium", timeStyle: "short", timeZone: "Asia/Kolkata" }) }),
    el("td", { textContent: names[e.kind] }),
    el("td", { textContent: rupees(e.amount_paise), className: "n" }))));

  const stats = Object.fromEntries(report.map((r) => [r.campaign_id, r]));
  $("empty").hidden = campaigns.length > 0;
  $("campaigns").hidden = campaigns.length === 0;
  $("campaigns").tBodies[0].replaceChildren(...campaigns.map((c) => row(c, stats[c.id])));
}

function state(c) {
  if (c.review_status === "rejected") return ["Refused", "stop"];
  if (c.review_status === "pending") return ["Waiting for review", ""];
  if (c.status === "paused") return ["Paused", ""];
  if (me.balance_paise < c.bid_paise) return ["Stopped: add money", "stop"];
  if (c.spent_today_paise + c.bid_paise > c.daily_budget_paise) return ["Budget used for today", ""];
  return ["Running", "good"];
}

function row(c, s) {
  const [label, tone] = state(c);
  const next = c.status === "active" ? "paused" : "active";
  const edit = el("button", { className: "plain", textContent: "Edit", onclick: () => openEditor(c) });
  const results = el("button", { className: "plain", textContent: "Results" });
  results.onclick = () => act(results, () => showResults(c));
  const toggle = el("button", { className: "plain", textContent: next === "paused" ? "Pause" : "Resume" });
  toggle.onclick = () => act(toggle, async () => {
    await api("POST", `/api/campaigns/${c.id}/status`, { status: next });
    await refresh();
  });
  return el("tr", {},
    el("td", {}, c.name, el("small", { textContent: c.title })),
    el("td", {}, el("span", { className: `state ${tone}`, textContent: label }), el("small", { textContent: c.review_notes.join(". ") })),
    el("td", { className: "n", textContent: s.impressions.toLocaleString("en-IN") }),
    el("td", { className: "n", textContent: s.clicks.toLocaleString("en-IN") }),
    el("td", { className: "n", textContent: rupees(s.spent_paise) }),
    el("td", { className: "n", textContent: `${rupees(c.spent_today_paise)} / ${rupees(c.daily_budget_paise)}` }),
    el("td", { className: "n" }, ...(c.holdout_pct ? [results] : []), edit, toggle));
}

async function showResults(c) {
  const l = await api("GET", `/api/campaigns/${c.id}/lift`);
  const one = (n) => n.toLocaleString("en-IN", { maximumFractionDigits: 1 });
  const range = `The real figure is likely between ${one(l.low)} and ${one(l.high)}.`;
  $("results-title").textContent = `Did ${c.name} bring sales?`;
  $("results-verdict").textContent = {
    too_early: "Too early to say. Each group needs at least 10 buyers.",
    more: `Yes. For every 100 shoppers, the ad brought ${one(l.extra_per_100)} extra buyers. ${range} Each extra buyer cost ${rupees(l.paise_per_extra_buyer ?? 0)}.`,
    fewer: `No. Shoppers who could see the ad bought less often. ${range}`,
    no_difference_seen: `Not that we can tell. The difference in buyers for every 100 shoppers is ${one(l.extra_per_100)}, which can be chance. ${range}`,
  }[l.verdict];
  const line = (name, people, bought) => el("tr", {}, el("td", { textContent: name }),
    ...[people.toLocaleString("en-IN"), bought.toLocaleString("en-IN"), people ? `${one((100 * bought) / people)}%` : ""].map((t) => el("td", { className: "n", textContent: t })));
  $("results-table").tBodies[0].replaceChildren(line("Got the ad", l.shown, l.shown_bought), line("Held back", l.held, l.held_bought));
  $("results").hidden = false;
  $("results").scrollIntoView();
}
$("results-close").onclick = () => { $("results").hidden = true; };
$("sales-example").textContent = `curl ${location.origin}/api/conversions \\
  -H "Authorization: Bearer YOUR_SALES_KEY" -H "Content-Type: application/json" \\
  -d "{\\"order_id\\": \\"1001\\", \\"amount_paise\\": 49900, \\"shopper\\": \\"$(printf %s "+919876543210" | sha256sum | cut -d' ' -f1)\\"}"`;
$("sales-key").onclick = (e) => {
  if (!confirm("Any earlier key stops working. Make a new one?")) return;
  act(e.target, async () => {
    const { key } = await api("POST", "/api/conversion-key");
    $("sales-new").hidden = false;
    $("sales-new").querySelector("code").textContent = key;
  });
};

// Sign in and sign up
const show = (id) => { for (const f of ["auth", "forgot", "confirm", "reset"]) $(f).hidden = f !== id; };
function setMode(up) {
  signingUp = up;
  $("company-field").hidden = !up;
  $("auth-forgot").hidden = up;
  $("auth").elements.password.autocomplete = up ? "new-password" : "current-password";
  $("auth-submit").textContent = up ? "Create account" : "Sign in";
  $("auth-switch").textContent = up ? "I already have an account" : "Create a new account";
}
setMode(true);
$("auth-switch").onclick = () => setMode(!signingUp);
$("auth-forgot").onclick = () => show("forgot");
$("forgot").querySelector(".back").onclick = () => show("auth");
$("forgot").onsubmit = (e) => {
  e.preventDefault();
  act(e.submitter, async () => {
    await api("POST", "/api/forgot-password", { email: e.target.elements.email.value });
    setMode(false);
    show("auth");
    say("If that email has an account, a link is on its way. It works for one hour.");
  });
};
$("resend").onclick = (e) => act(e.target, async () => {
  await api("POST", "/api/resend-verification");
  say("Sent. Check your inbox and spam folder.");
});

// Links from our emails end in #verify=... or #reset=...
let resetToken, verifyToken;
async function followLink() {
  const [, purpose, token] = location.hash.match(/^#(verify|reset)=([\w-]+)$/) ?? [];
  if (!purpose) return;
  history.replaceState(null, "", "/");
  if (purpose === "reset") {
    resetToken = token;
    show("reset");
    return;
  }
  try {
    await api("POST", "/api/verify-email", { token });
    say("Email confirmed.");
    setMode(false);
  } catch (e) {
    if (e.status !== 403) return say(e.message, true);
    // Opened on another device, where nobody is signed in to this account.
    verifyToken = token;
    show("confirm");
  }
}
$("confirm").onsubmit = (e) => {
  e.preventDefault();
  act(e.submitter, async () => {
    await api("POST", "/api/verify-email", { token: verifyToken, password: e.target.elements.password.value });
    e.target.reset();
    setMode(false);
    show("auth");
    say("Email confirmed. Sign in to start.");
  });
};
$("confirm").querySelector(".back").onclick = () => {
  setMode(true);
  show("auth");
  say("Then someone else typed your email. Nothing happens unless you confirm. To use Hoarding yourself, create an account here, and it replaces theirs.");
};
$("reset").onsubmit = (e) => {
  e.preventDefault();
  act(e.submitter, async () => {
    await api("POST", "/api/reset-password", { token: resetToken, password: e.target.elements.password.value });
    e.target.reset();
    setMode(false);
    show("auth");
    resetToken = null;
    say("Password saved. Sign in with it.");
  });
};
$("auth").onsubmit = (e) => {
  e.preventDefault();
  const f = e.target.elements;
  act($("auth-submit"), async () => {
    const body = { email: f.email.value, password: f.password.value };
    if (signingUp) body.company = f.company.value;
    await api("POST", signingUp ? "/api/signup" : "/api/login", body);
    e.target.reset();
    await start();
  });
};
$("logout").onclick = (e) => act(e.target, async () => {
  await api("POST", "/api/logout");
  await start();
});

// Wallet
function taxNote() {
  const amount = Number($("topup").elements.amount.value);
  $("tax-note").textContent = me.tax_state && amount ? `You pay ${rupees(paise(amount * 1.18))} including 18% GST.` : "";
}
$("topup").oninput = taxNote;
$("billing").onsubmit = (e) => {
  e.preventDefault();
  act(e.submitter, async () => {
    me.billing = await api("PUT", "/api/billing", Object.fromEntries(new FormData(e.target)));
    $("billing-box").open = false;
    say("Billing details saved.");
  });
};

let checkout;
const loadCheckout = () => checkout ??= new Promise((resolve, reject) => {
  document.head.append(el("script", {
    src: me.checkout_js, onload: resolve,
    onerror: () => { checkout = null; reject(new Error("Razorpay did not load. Check your connection or ad blocker and try again.")); },
  }));
});

$("topup").onsubmit = (e) => {
  e.preventDefault();
  act(e.submitter, async () => {
    if (me.tax_state && !me.billing) {
      $("billing-box").open = true;
      throw new Error("Fill in your billing details first. They go on your GST documents.");
    }
    await loadCheckout();
    const order = await api("POST", "/api/wallet/orders", { amount_paise: paise(e.target.elements.amount.value) });
    new Razorpay({
      key: order.key_id, order_id: order.order_id, amount: order.amount_paise, currency: order.currency,
      name: "Hoarding", description: "Wallet top-up", prefill: { email: me.email }, theme: { color: "#1b2a6b" },
      handler: (paid) => act(null, async () => {
        const result = await api("POST", "/api/wallet/verify", {
          order_id: order.order_id, payment_id: paid.razorpay_payment_id, signature: paid.razorpay_signature,
        });
        await refresh();
        say(result.status === "credited"
          ? `${rupees(order.wallet_paise)} added to your wallet.`
          : "Razorpay is still confirming your payment. Your wallet updates by itself, so do not pay again.");
      }),
    }).open();
  });
};

// Campaign editor
const TEXTS = ["name", "title", "body", "landing_url", "image_url", "device", "pacing", "reward_text", "reward_shared_code"];
const NUMBERS = ["frequency_cap", "holdout_pct"];
const form = $("campaign");
const fields = form.elements;

function preview() {
  $("p-title").textContent = fields.title.value || "Your headline here";
  $("p-body").textContent = fields.body.value || "Say what you sell and why to click.";
  const src = fields.image_url.value;
  $("p-image").hidden = $("no-image").hidden = !src;
  if (!$("p-image").hidden && $("p-image").src !== src) $("p-image").src = src;
}
$("p-image").onerror = () => { $("p-image").hidden = true; };
form.oninput = preview;

// The file goes up as soon as it is chosen. The ad keeps only its address.
$("image").onchange = (e) => {
  const file = e.target.files[0];
  if (!file) return;
  act(e.target, async () => {
    e.target.value = "";
    const res = await fetch("/api/images", { method: "POST", headers: { "Content-Type": file.type }, body: file });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw Object.assign(new Error(data.error || "The image did not arrive. Try again."), { status: res.status });
    fields.image_url.value = data.image_url;
    preview();
  });
};
$("no-image").onclick = () => { fields.image_url.value = ""; preview(); };

function openEditor(c) {
  editing = c?.id ?? null;
  form.reset();
  fields.image_url.value = ""; // reset() leaves hidden fields alone
  $("try-result").textContent = "";
  $("codes-note").textContent = c && c.codes_left + c.codes_claimed > 0
    ? `${c.codes_left.toLocaleString("en-IN")} codes left, ${c.codes_claimed.toLocaleString("en-IN")} given out. Codes you add here join them.`
    : "The code appears after a click. When the codes run out, the ad runs without the reward.";
  $("editor-title").textContent = c ? `Edit ${c.name}` : "New campaign";
  if (c) {
    for (const k of [...TEXTS, ...NUMBERS]) fields[k].value = c[k];
    fields.bid.value = c.bid_paise / 100;
    fields.budget.value = c.daily_budget_paise / 100;
    fields.include.value = c.include_url_patterns.join("\n");
    fields.exclude.value = c.exclude_url_patterns.join("\n");
  }
  preview();
  $("editor").hidden = false;
  $("editor").scrollIntoView();
  fields.name.focus({ preventScroll: true });
}
$("new").onclick = () => openEditor();
$("cancel").onclick = () => { $("editor").hidden = true; };

const patterns = () => ({
  include_url_patterns: lines(fields.include.value), exclude_url_patterns: lines(fields.exclude.value),
});

$("try").onclick = (e) => act(e.target, async () => {
  $("try-result").textContent = "";
  const { match } = await api("POST", "/api/targeting/test", { url: $("try-url").value, ...patterns() });
  $("try-result").textContent = match ? "Your ad can show on this page." : "Your ad will not show on this page.";
});

form.onsubmit = (e) => {
  e.preventDefault();
  act(e.submitter, async () => {
    const body = {
      ...Object.fromEntries(TEXTS.map((k) => [k, fields[k].value])), ...Object.fromEntries(NUMBERS.map((k) => [k, Number(fields[k].value)])),
      bid_paise: paise(fields.bid.value), daily_budget_paise: paise(fields.budget.value), ...patterns(),
    };
    const saved = await api(editing ? "PUT" : "POST", editing ? `/api/campaigns/${editing}` : "/api/campaigns", body);
    const codes = lines(fields.codes.value);
    if (codes.length) {
      editing = saved.id; // so that trying again after an error does not make a second campaign
      await api("POST", `/api/campaigns/${saved.id}/reward-codes`, { codes });
    }
    $("editor").hidden = true;
    await refresh();
    const why = saved.review_notes.join(". ");
    say({
      approved: "Campaign saved.",
      pending: `Campaign saved. A person will review it before it runs: ${why}.`,
      rejected: `Campaign saved but refused: ${why}. Edit the ad to try again.`,
    }[saved.review_status], saved.review_status === "rejected");
    scrollTo(0, 0);
  });
};

followLink().then(() => (resetToken ? ($("gate").hidden = false) : start()));
addEventListener("hashchange", () => location.reload());
