signedOut = () => {
  $("gate").hidden = false;
  $("app").hidden = true;
};

async function refresh() {
  const { sites, claims } = await api("GET", "/api/sites");
  $("app").hidden = false;
  $("sites").replaceChildren(...await Promise.all(sites.map(show)));
  $("claims").replaceChildren(...claims.map((c) => {
    const check = el("button", { textContent: "Check now" });
    check.onclick = () => act(check, async () => {
      await api("POST", `/api/site-claims/${c.id}/check`);
      await refresh();
      say(`${c.domain} is yours. Add the code to your page to start.`);
    });
    const drop = el("button", { className: "plain", textContent: "Remove" });
    drop.onclick = () => act(drop, async () => {
      await api("DELETE", `/api/site-claims/${c.id}`);
      await refresh();
    });
    return el("div", { className: "stack" }, el("h3", { textContent: `Prove that ${c.domain} is yours` }),
      el("p", { textContent: "Add this TXT record where you manage the domain, then check." }),
      el("pre", { textContent: `Name   ${c.record}\nValue  ${c.token}` }), el("div", {}, check, " ", drop));
  }));
}

const when = (t) => new Date(t).toLocaleString("en-IN", { dateStyle: "medium", timeStyle: "short", timeZone: "Asia/Kolkata" });

async function show(s) {
  const brands = await api("GET", `/api/sites/${s.id}/brands`);
  const save = (button, change, done) => act(button, async () => {
    const { status, brand_mode, min_order_paise, block_patterns } = { ...s, ...change };
    await api("PUT", `/api/sites/${s.id}`, { status, brand_mode, min_order_paise, block_patterns });
    await refresh();
    say(done);
  });

  const stop = el("button", { className: "plain", textContent: s.status === "active" ? "Stop all ads" : "Start ads again" });
  stop.onclick = () => (s.status === "active" ? save(stop, { status: "paused" }, "Ads on this website stop within a few seconds.")
    : save(stop, { status: "active" }, "Ads can show again."));

  const mode = el("select", {}, new Option("Every brand, except those I block", "open"), new Option("Only brands I allow", "chosen"));
  mode.value = s.brand_mode;
  const least = el("input", { type: "number", min: 0, max: 10000000, step: 1, value: s.min_order_paise / 100 });
  const block = el("textarea", { rows: 3, spellcheck: false, placeholder: "sneakers?|shoes?", value: s.block_patterns.join("\n") });
  const button = el("button", { textContent: "Save rules" });
  const rules = el("form", { className: "cols" },
    el("label", {}, "Show ads from ", mode),
    el("label", {}, "Only after orders of at least, ₹ ", least),
    el("label", {}, "Never show ads that match, one regex pattern on each line ", block), button);
  rules.onsubmit = (e) => {
    e.preventDefault();
    save(button, { brand_mode: mode.value, min_order_paise: paise(least.value), block_patterns: lines(block.value) }, "Rules saved. They apply within a few seconds.");
  };

  const table = (head, rows) => el("div", { className: "scroll" }, el("table", {}, el("thead", {}, el("tr", {}, ...head.map((h) => el("th", { textContent: h })))), el("tbody", {}, ...rows)));
  const brandRows = brands.map((b) => {
    const pick = el("select", { ariaLabel: `Rule for ${b.name}` }, new Option("No choice made", ""), new Option("Allow", "allow"), new Option("Block", "block"));
    pick.value = b.choice;
    pick.onchange = () => act(pick, async () => {
      await api("PUT", `/api/sites/${s.id}/brands/${b.id}`, { choice: pick.value });
      await refresh();
    });
    return el("tr", {}, el("td", { textContent: b.name }),
      el("td", {}, ...b.ads.map((a) => el("div", {}, a.title, el("small", { textContent: a.reward ? `${a.body} Reward: ${a.reward}` : a.body })))),
      el("td", {}, ...b.ads.map((a) => el("div", { className: `state ${a.shows ? "good" : "stop"}`, textContent: a.shows ? "Can show" : "Kept out" }))),
      el("td", {}, pick));
  });

  const order = el("input", { maxLength: 64, placeholder: "Leave empty for the latest" });
  const find = el("button", { textContent: "Find" });
  const found = el("div");
  const lookUp = el("form", { className: "cols" }, el("label", {}, "Order number ", order), find);
  const load = async () => {
    const list = await api("GET", `/api/sites/${s.id}/orders?order=${encodeURIComponent(order.value.trim())}`);
    found.replaceChildren(list.length ? table(["Order", "Ad shown", "Clicked", "You earned", "Time"], list.map((o) => el("tr", {},
      el("td", { textContent: o.order }), el("td", {}, o.title, el("small", { textContent: o.brand })), el("td", { textContent: o.clicked ? "Yes" : "No" }),
      el("td", { className: "n", textContent: rupees(o.earned_paise) }), el("td", { textContent: when(o.at) }))))
      : el("p", { textContent: "No ad was seen for this order. Order numbers appear once your page sends them." }));
  };
  lookUp.onsubmit = (e) => { e.preventDefault(); act(find, load); };
  const orders = el("details", {}, el("summary", { textContent: "Which ad did an order show?" }), el("div", { className: "stack" }, lookUp, found));
  orders.ontoggle = () => { if (orders.open && !found.firstChild) act(find, load); };

  const code = s.html.replace("></div>", `\n  data-ad-order="ORDER_NUMBER" data-ad-amount="ORDER_VALUE_IN_RUPEES"\n  data-ad-shopper="SHA256_OF_PHONE_NUMBER"\n  data-ad-personal="1 IF THE SHOPPER AGREED, OTHERWISE 0"></div>`);
  const figure = (name, value) => el("div", {}, el("dt", { textContent: name }), el("dd", { textContent: value }));
  return el("section", { className: "site" },
    el("div", { className: "row" }, el("div", {}, el("h2", { textContent: s.name }), el("p", { textContent: s.status === "active" ? s.domain : `${s.domain}: ads are stopped` })), stop),
    el("dl", { className: "figures" }, figure("Owed to you", rupees(s.owed_paise)), figure("Earned, 7 days", rupees(s.earned_paise)),
      figure("Ads seen, 7 days", s.views.toLocaleString("en-IN")), figure("Paid clicks", s.clicks.toLocaleString("en-IN")), figure("Your share", `${s.share_bps / 100}%`)),
    rules,
    el("details", { open: brands.length <= 12 }, el("summary", { textContent: `Brands with running ads (${brands.length})` }), el("div", {}, table(["Brand", "Ad", "On your site", "Your rule"], brandRows))),
    orders,
    el("details", {}, el("summary", { textContent: "Code for your page" }), el("div", { className: "stack" },
      el("p", { textContent: "Paste this into your payment success page. The three order details are optional. Send a hash of the phone number, never the number itself." }), el("pre", { textContent: code }))));
}

$("add").onsubmit = (e) => {
  e.preventDefault();
  const f = e.target.elements;
  act(e.submitter, async () => {
    await api("POST", "/api/sites", { name: f.name.value, domain: f.domain.value });
    e.target.reset();
    await refresh();
  });
};

act(null, refresh);
