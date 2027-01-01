let token, paying;
const admin = (method, path, body) => api(method, `/api/admin${path}`, body, { Authorization: `Bearer ${token}` });

const ACTIONS = {
  review: "Reviewed the ad", add_rule: "Added the rule", delete_rule: "Removed the rule", save_publisher: "Saved", payout: "Recorded a payout to",
  check_site: "Changed the check of", hold_site: "Changed the hold on", reverse_clicks: "Gave brands their money back for", forget_shopper: "Deleted a shopper's data",
  claim_site: "Proved that they run", add_admin: "Made a token for", remove_admin: "Removed",
};

signedOut = () => {
  $("gate").hidden = false;
  $("app").hidden = true;
};

$("token").onsubmit = (e) => {
  e.preventDefault();
  token = e.target.elements.token.value.trim();
  act(e.submitter, async () => {
    await refresh();
    e.target.reset();
    $("gate").hidden = true;
    $("app").hidden = false;
  });
};

async function refresh() {
  const [reviews, rules, sites, people, history] = await Promise.all([admin("GET", "/reviews"), admin("GET", "/rules"), admin("GET", "/publishers"), admin("GET", "/people"), admin("GET", "/history-test")]);

  $("no-reviews").hidden = reviews.length > 0;
  $("reviews").replaceChildren(...reviews.map(review));

  const results = { pending: "Holds for review", rejected: "Refuses" };
  $("rules").replaceChildren(...rules.map((r) => {
    const remove = el("button", { className: "plain", textContent: "Remove" });
    remove.onclick = () => act(remove, async () => {
      await admin("DELETE", `/rules/${r.id}`);
      await refresh();
      say("Rule removed. Ads it stopped stay stopped until they are edited or approved.");
    });
    return el("tr", {}, el("td", {}, el("code", { textContent: r.pattern }), el("small", { textContent: r.note })),
      el("td", { textContent: `${results[r.result]}, ${r.field === "copy" ? "headline and text" : "landing page"}` }),
      el("td", { className: "n" }, remove));
  }));

  $("sites").replaceChildren(...sites.map((s) => {
    const pay = el("button", { className: "plain", textContent: "Record payout", disabled: s.payable_paise === 0 });
    pay.onclick = () => {
      paying = s;
      $("payout-site").textContent = s.domain;
      $("payout").elements.amount.value = s.payable_paise / 100;
      $("payout").hidden = false;
      $("payout").elements.reference.focus();
    };
    const check = el("button", { className: "plain", textContent: s.checked ? "Undo check" : "Mark as checked" });
    check.onclick = () => act(check, async () => {
      await admin("POST", `/publishers/${s.id}/checked`, { checked: !s.checked });
      await refresh();
      say(s.checked ? `${s.domain} is no longer marked as checked, and uses only its own shoppers' history.` : `${s.domain} is checked, and shares shoppers' history with the other checked shops.`);
    });
    const hold = el("button", { className: "plain", textContent: s.held ? "Release" : "Hold" });
    hold.onclick = () => act(hold, async () => {
      await admin("POST", `/publishers/${s.id}/hold`, { held: !s.held, reason: s.held ? "" : "Held by an admin" });
      await refresh();
      say(s.held ? `${s.domain} can show ads again.` : `${s.domain} shows no ads and gets no payouts until you release it.`);
    });
    const reverse = el("button", { className: "plain", textContent: "Give brands their money back", hidden: !s.held });
    reverse.onclick = () => {
      if (reverse.dataset.sure !== "1") {
        reverse.dataset.sure = "1";
        reverse.textContent = "Press again: undo every paid click of the last 7 days";
        return;
      }
      act(reverse, async () => {
        const { clicks, paise } = await admin("POST", `/publishers/${s.id}/reverse`);
        await refresh();
        say(`${rupees(paise)} for ${clicks} clicks went back to the brands.`);
      });
    };
    return el("tr", {}, el("td", {}, s.domain, el("small", { textContent: s.name }), ...(s.held ? [el("small", { className: "state stop", textContent: `On hold. ${s.held_reason}` })] : [])),
      el("td", { className: "n", textContent: `${s.share_bps / 100}%` }), el("td", { className: "n", textContent: rupees(s.owed_paise) }), el("td", { className: "n", textContent: rupees(s.payable_paise) }),
      el("td", { className: "n", textContent: rupees(s.paid_paise) }), el("td", { className: "n" }, pay, " ", check, " ", hold, " ", reverse));
  }));

  const groups = [history.on, history.off].map((g) => `${g.shoppers.toLocaleString("en-IN")} shoppers with ${g.views.toLocaleString("en-IN")} views`);
  $("history-size").textContent = history.on.views + history.off.views ? `Used for ${groups[0]}, and not used for ${groups[1]}.` : "No views yet where a history could be used.";
  $("history").hidden = !(history.on.views && history.off.views);
  const names = { clicks: "Clicks", worth: "Worth to brands, at today's bids", paid: "Paid by brands", earned: "Earned by shops" };
  $("history").tBodies[0].replaceChildren(...history.numbers.map((n) => {
    const show = (x) => (n.what === "clicks" ? x.toLocaleString("en-IN", { maximumFractionDigits: 1 }) : rupees(x));
    const verdicts = { too_early: "Too early to say", more: "More", fewer: "Less", no_difference_seen: "No clear difference" };
    return el("tr", {}, el("td", { textContent: names[n.what] }), el("td", { className: "n", textContent: show(n.on) }), el("td", { className: "n", textContent: show(n.off) }),
      el("td", { textContent: verdicts[n.verdict] + (n.verdict === "too_early" ? "" : `: between ${show(n.low)} and ${show(n.high)}`) }));
  }));

  const owner = people.me === "owner";
  $("owner").hidden = !owner;
  $("people").replaceChildren(...people.admins.map((p) => {
    const remove = el("button", { className: "plain", textContent: "Remove", hidden: !owner });
    remove.onclick = () => act(remove, async () => {
      await admin("DELETE", `/people/${p.name}`);
      await refresh();
      say(`${p.name} can no longer open this page.`);
    });
    return el("tr", {}, el("td", { textContent: p.name }), el("td", { textContent: `since ${new Date(p.since).toLocaleDateString("en-IN")}` }), el("td", { className: "n" }, remove));
  }));
  $("changes").replaceChildren(...people.changes.map((c) => el("tr", {},
    el("td", { textContent: new Date(c.at).toLocaleString("en-IN", { dateStyle: "medium", timeStyle: "short" }) }),
    el("td", { textContent: c.who || (c.action === "claim_site" ? "the website's owner" : "not known") }),
    el("td", { textContent: `${ACTIONS[c.action] ?? c.action} ${c.target}` }))));
}

function review(c) {
  const note = el("input", { maxLength: 200 });
  const decide = (button, decision) => act(button, async () => {
    const { title, body, image_url, landing_url, reward_text } = c;
    await admin("POST", `/campaigns/${c.id}/review`, { decision, note: note.value.trim(), title, body, image_url, landing_url, reward_text });
    await refresh();
    say(decision === "approved" ? "Ad approved. It can show within seconds." : "Ad refused.");
  });
  const approve = el("button", { textContent: "Approve" });
  const refuse = el("button", { className: "plain", textContent: "Refuse" });
  approve.onclick = () => decide(approve, "approved");
  refuse.onclick = () => decide(refuse, "rejected");
  const ad = el("div", {}, el("p", { textContent: c.title }), el("p", { textContent: c.body }), ...(c.reward_text ? [el("p", { textContent: `Reward: ${c.reward_text}` })] : []));
  const board = el("div", { className: "board" });
  if (c.image_url) board.append(el("img", { src: c.image_url, alt: "Ad image" }));
  board.append(ad);
  return el("article", { className: "stack" }, board,
    el("p", { textContent: `Held because: ${c.review_notes.join(". ")}.` }),
    el("p", {}, "Goes to ", el("a", { href: c.landing_url, target: "_blank", rel: "noopener noreferrer", textContent: c.landing_url })),
    el("label", {}, "Note to the advertiser, optional ", note),
    el("div", {}, approve, " ", refuse));
}

$("rule").onsubmit = (e) => {
  e.preventDefault();
  const dry_run = e.submitter.name === "dry_run";
  const f = e.target.elements;
  act(e.submitter, async () => {
    const { ads } = await admin("POST", "/rules", {
      field: f.field.value, pattern: f.pattern.value, result: f.result.value, note: f.note.value, dry_run,
    });
    $("matches").replaceChildren(el("p", { textContent: ads.length ? `Running ads that match: ${ads.map((a) => a.title).join("; ")}` : "No running ad matches." }));
    if (dry_run) return;
    e.target.reset();
    await refresh();
    say(`Rule added. ${ads.length} running ${ads.length === 1 ? "ad was" : "ads were"} stopped.`);
  });
};

$("payout").onsubmit = (e) => {
  e.preventDefault();
  const f = e.target.elements;
  act(e.submitter, async () => {
    await admin("POST", `/publishers/${paying.id}/payouts`, { amount_paise: paise(f.amount.value), reference: f.reference.value.trim() });
    e.target.reset();
    e.target.hidden = true;
    await refresh();
    say(`Payout to ${paying.domain} recorded.`);
  });
};

$("site").onsubmit = (e) => {
  e.preventDefault();
  const f = e.target.elements;
  act(e.submitter, async () => {
    const { html } = await admin("POST", "/publishers", {
      name: f.name.value, domain: f.domain.value, slot: f.slot.value, floor_paise: paise(f.floor.value),
      share_bps: Math.round(Number(f.share.value) * 100), block_patterns: lines(f.block.value),
    });
    $("snippet").hidden = false;
    $("snippet").querySelector("pre").textContent = html;
    await refresh();
    say("Website saved.");
  });
};

$("person").onsubmit = (e) => {
  e.preventDefault();
  const name = e.target.elements.name.value;
  act(e.submitter, async () => {
    const { token: made } = await admin("POST", "/people", { name });
    $("new-token").hidden = false;
    $("new-token").querySelector("strong").textContent = name;
    $("new-token").querySelector("pre").textContent = made;
    e.target.reset();
    await refresh();
  });
};
