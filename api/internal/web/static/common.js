const $ = (id) => document.getElementById(id);
const rupees = (paise) => (paise / 100).toLocaleString("en-IN", { style: "currency", currency: "INR" });
const paise = (value) => Math.round(Number(value) * 100);
const lines = (text) => text.split("\n").map((s) => s.trim()).filter(Boolean);

async function api(method, path, body, headers = {}) {
  let res;
  try {
    res = await fetch(path, {
      method,
      headers: method === "GET" ? headers : { ...headers, "Content-Type": "application/json" },
      body: method === "GET" ? undefined : JSON.stringify(body ?? {}),
    });
  } catch {
    throw new Error("Could not reach the server. Check your connection and try again.");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw Object.assign(new Error(data.error || "The request failed. Try again."), { status: res.status });
  return data;
}

function say(text, isError = false) {
  $("message").textContent = text;
  $("message").classList.toggle("bad", isError);
  $("message").hidden = !text;
}

// A page sets this to what happens when the session has ended.
let signedOut;

// Runs an action with its button disabled and shows any error.
async function act(button, fn) {
  say("");
  if (button) button.disabled = true;
  try {
    await fn();
  } catch (e) {
    if (e.status === 401) await signedOut?.();
    say(e.message, true);
  } finally {
    if (button) button.disabled = false;
  }
}

function el(tag, props = {}, ...children) {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children);
  return node;
}
