import { esc } from "/ui.js";
export { esc };

const KEY = "nightjar_api_key";
export const savedKey = () => localStorage.getItem(KEY);
export const saveKey = (key) => (key ? localStorage.setItem(KEY, key) : localStorage.removeItem(KEY));

/** Replace the page with a form asking for the key. */
function askForKey() {
  if (document.getElementById("locked")) return;
  const main = document.querySelector("main");
  main.hidden = true;
  main.insertAdjacentHTML("afterend", `<main id="locked"><h1>${savedKey() ? "That key no longer works" : "Enter your API key"}</h1>
    <p class="lead">Only the owner can manage monitors. Create a key on the server with <code>just key laptop</code>, then paste it here. This browser remembers it.</p>
    <form class="card unlock"><label class="field"><span>API key</span><input type="password" autocomplete="off" required placeholder="nj_…"></label><button>Unlock</button></form></main>`);
  const input = document.querySelector("#locked input");
  input.focus();
  document.querySelector("#locked form").addEventListener("submit", (e) => {
    e.preventDefault();
    saveKey(input.value.trim());
    location.reload();
  });
}

async function request(path, opts = {}) {
  const headers = { ...opts.headers };
  if (savedKey()) headers["X-API-Key"] = savedKey();
  const res = await fetch(`/api${path}`, { ...opts, headers });
  if (res.status === 401) askForKey();
  if (!res.ok) {
    const text = await res.text();
    let detail = text;
    try { detail = JSON.parse(text).detail ?? text; } catch { /* not JSON: a proxy error page */ }
    const error = new Error(typeof detail === "string" && detail.length < 400 ? detail : `The server answered ${res.status}.`);
    error.status = res.status;
    throw error;
  }
  return res;
}

export async function api(path, opts = {}) {
  const json = opts.body && typeof opts.body !== "string";
  const res = await request(path, { ...opts, headers: { ...(json && { "Content-Type": "application/json" }), ...opts.headers }, body: json ? JSON.stringify(opts.body) : opts.body });
  return res.status === 204 ? null : res.json();
}

/** Links and images cannot send the key, so fetch the file and hand it over as a local URL. */
export const blobUrl = async (path) => URL.createObjectURL(await (await request(path)).blob());

export async function download(path, filename) {
  const link = Object.assign(document.createElement("a"), { href: await blobUrl(path), download: filename });
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 10000);
}
