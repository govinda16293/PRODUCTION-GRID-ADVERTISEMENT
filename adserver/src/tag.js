// Publishers add this script and one <div data-ad-slot="..."> per ad.
// Optional: data-ad-shopper (SHA-256 of the phone number, such as +919876543210,
// in hex), data-ad-order (the order number), data-ad-amount (in rupees) and
// data-ad-personal="1", only if the shopper agreed to ads picked from their orders.
(() => {
  const server = new URL(document.currentScript.src).origin;

  function render(box, ad) {
    const link = document.createElement("a");
    link.href = ad.click_url;
    link.target = "_blank";
    link.rel = "noopener sponsored";
    link.style.cssText =
      "display:flex;gap:12px;align-items:center;padding:12px;border:1px solid #c9d2e0;background:#fff;" +
      "color:#16204d;text-decoration:none;font:15px/1.4 system-ui,sans-serif;max-width:480px";
    if (ad.image_url) {
      const img = document.createElement("img");
      img.src = ad.image_url;
      img.alt = "";
      img.style.cssText = "width:72px;height:72px;object-fit:cover;flex:none";
      link.append(img);
    }
    const text = document.createElement("span");
    const title = document.createElement("strong");
    title.textContent = ad.title;
    title.style.display = "block";
    const label = document.createElement("small");
    label.textContent = ad.personal ? "Ad, picked using your past orders" : "Ad";
    label.style.cssText = "display:block;color:#5a6484";
    text.append(title, document.createTextNode(ad.body));
    if (ad.reward) {
      const reward = document.createElement("b");
      reward.textContent = `Get ${ad.reward}`;
      reward.style.cssText = "display:block;margin-top:4px";
      text.append(reward);
    }
    text.append(label);
    link.append(text);
    box.replaceChildren(link);

    // Counts as seen once half of it is on screen.
    const seen = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        seen.disconnect();
        new Image().src = ad.impression_url;
      }
    }, { threshold: 0.5 });
    seen.observe(link);
  }

  function fill() {
    for (const box of document.querySelectorAll("[data-ad-slot]:not([data-ad-done])")) {
      box.dataset.adDone = "";
      const query = new URLSearchParams({ slot: box.dataset.adSlot, url: location.href });
      for (const key of ["shopper", "order", "amount", "personal"]) {
        const value = box.dataset[`ad${key[0].toUpperCase()}${key.slice(1)}`];
        if (value) query.set(key, value);
      }
      fetch(`${server}/v1/ad?${query}`)
        .then((res) => (res.status === 200 ? res.json() : null))
        .then((ad) => ad && render(box, ad))
        .catch(() => {});
    }
  }

  if (document.readyState === "loading") addEventListener("DOMContentLoaded", fill);
  else fill();
})();
