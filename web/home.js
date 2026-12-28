import { axis, duration, esc, linePath } from "/ui.js";

const $ = (id) => document.getElementById(id);
const COLORS = ["#5b9dff", "#b18cff", "#f2b84b", "#4fd1d9", "#ff8fb8", "#9bd65b"];
const color = (i) => COLORS[i % COLORS.length];
let data, received;

const ago = (iso) => {
  const s = (Date.now() - new Date(iso)) / 1000;
  return s < 5 ? "just now" : `${duration(s)} ago`;
};
const day = (iso) => new Date(iso).toLocaleDateString([], { day: "numeric", month: "short", timeZone: "UTC" });
const clock = (ms) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
const when = (iso) => new Date(iso).toLocaleString([], { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
const downSince = (site) => data.open_incidents.find((i) => i.monitor_id === site.id)?.started_at;
const plural = (n, one, many) => (n === 1 ? one : many);

function headline(sites) {
  const down = sites.filter((s) => s.status === "down"), unknown = sites.filter((s) => s.status === "unknown");
  if (!sites.length) return ["Nothing to watch yet", "Live status and traffic for the websites I run."];
  if (down.length) {
    const rest = sites.length - down.length - unknown.length;
    const since = down.length === 1 && downSince(down[0]);
    return [
      down.length === 1 ? `${down[0].name} is down` : down.length === sites.length ? "Every site is down" : `${down.length} of ${sites.length} sites are down`,
      [since ? `It stopped responding ${duration((Date.now() - new Date(since)) / 1000)} ago.` : "",
        rest ? `${rest} other ${plural(rest, "site is", "sites are")} working normally.` : ""].join(" ").trim(),
    ];
  }
  if (unknown.length) return ["Waiting for fresh checks", `There is no recent check for ${unknown.map((s) => s.name).join(", ")}, so I can't vouch for ${plural(unknown.length, "it", "them")}.`];
  return [sites.length === 1 ? `${sites[0].name} is up` : "All systems are up", "Live status and traffic for the websites I run."];
}

function drawChart(sites) {
  const box = $("chart"), W = box.clientWidth;
  if (!W) return;
  const H = W < 600 ? 210 : 270, left = 58, right = 22, top = 20, bottom = 36, w = W - left - right, h = H - top - bottom;
  const n = sites[0].response_24h.length, start = new Date(data.response_start).getTime(), step = data.response_step_s * 1000;
  const ticks = axis(Math.max(1, ...sites.flatMap((s) => s.response_24h.map((b) => b.ms ?? 0)))), max = ticks.at(-1);
  const x = (i) => left + (i / (n - 1)) * w, y = (v) => top + h - (v / max) * h;
  let svg = ticks.map((t) => `<path d="M${left},${y(t)}H${left + w}" stroke="#1a2230"/><text x="${left - 12}" y="${y(t) + 4}" text-anchor="end">${t}</text>`).join("");
  const labels = W < 600 ? 2 : 6;
  for (let k = 0; k <= labels; k++) {
    const i = Math.round((k / labels) * (n - 1));
    svg += `<text x="${x(i)}" y="${H - 11}" text-anchor="${k === 0 ? "start" : k === labels ? "end" : "middle"}">${k === labels ? "now" : clock(start + i * step)}</text>`;
  }
  // Red bands: ten-minute steps in which some check failed.
  for (let i = 0; i < n; i++) {
    if (sites.some((s) => s.response_24h[i].failed)) svg += `<rect x="${x(i) - w / (n - 1) / 2}" y="${top}" width="${w / (n - 1) + .3}" height="${h}" fill="#ff6b70" fill-opacity=".2"/>`;
  }
  sites.forEach((s, k) => { svg += `<path d="${linePath(s.response_24h.map((b) => b.ms), x, y)}" fill="none" stroke="${color(k)}" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round"/>`; });
  const label = `Response time over 24 hours. ${sites.map((s) => `${s.name}: ${s.latency_ms == null ? "no data" : `average ${s.latency_ms} ms`}`).join(". ")}`;
  box.innerHTML = `<svg viewBox="0 0 ${W} ${H}" role="img" aria-label="${esc(label)}">${svg}<path id="cursor" stroke="#34425a" hidden/></svg><div class="tip" hidden></div>`;
  const tip = box.querySelector(".tip"), cursor = box.querySelector("#cursor");
  box.onpointermove = (e) => {
    const i = Math.round(((e.clientX - box.getBoundingClientRect().left - left) / w) * (n - 1));
    if (i < 0 || i >= n) return box.onpointerleave();
    cursor.setAttribute("d", `M${x(i)},${top}V${top + h}`);
    cursor.removeAttribute("hidden");
    tip.innerHTML = `<span class="muted">${clock(start + i * step)}</span>` + sites.map((s, k) => {
      const b = s.response_24h[i];
      return `<div><span style="color:${color(k)}">${esc(s.name)}</span><span class="num">${b.ms != null ? `${b.ms} ms` : b.failed ? "failed" : "no data"}</span></div>`;
    }).join("");
    tip.hidden = false;
    tip.style.left = `${Math.min(W - tip.offsetWidth - 8, Math.max(8, x(i) > W / 2 ? x(i) - tip.offsetWidth - 14 : x(i) + 14))}px`;
  };
  box.onpointerleave = () => { tip.hidden = true; cursor.setAttribute("hidden", ""); };
}

function spark(site, i) {
  const v = site.response_24h.map((b) => b.ms), known = v.filter((m) => m != null);
  if (!known.length) return `<p class="muted" style="margin:0;height:44px">No successful checks yet.</p>`;
  const lo = Math.min(...known), span = Math.max(...known) - lo || 1;
  const d = linePath(v, (n) => (n / (v.length - 1)) * 300, (m) => 41 - ((m - lo) / span) * 38);
  return `<svg class="spark" viewBox="0 0 300 44" preserveAspectRatio="none" aria-hidden="true"><path d="${d}" fill="none" stroke="${color(i)}" stroke-width="1.6" stroke-linecap="round" vector-effect="non-scaling-stroke"/></svg>`;
}

const ends = (a, b) => `<div class="ends"><span>${a}</span><span class="now" data-read></span><span>${b}</span></div>`;

function siteCard(s, i) {
  const since = downSince(s), up90 = s.uptime_90d, week = s.days.slice(-7).filter((d) => d.visits != null);
  const state = s.status === "up" ? ["up", "Up"] : s.status === "down" ? ["down", since ? `Down for ${duration((Date.now() - new Date(since)) / 1000)}` : "Down"] : ["", "No recent check"];
  const uptime = s.days.map((d) => `<i class="${d.uptime_pct == null ? "none" : d.uptime_pct < 95 ? "bad" : d.uptime_pct < 100 ? "some" : ""}" data-t="${day(d.date)}: ${d.uptime_pct == null ? "no checks" : `${d.uptime_pct}% up`}"></i>`).join("");
  const month = s.days.slice(-30), most = Math.max(1, ...month.map((d) => d.visits ?? 0));
  const visits = month.map((d) => `<i class="${d.visits == null ? "none" : ""}" style="--h:${d.visits == null ? 0 : 6 + (94 * d.visits) / most}%" data-t="${day(d.date)}: ${d.visits == null ? "no data" : `${d.visits} ${plural(d.visits, "visit", "visits")}`}"></i>`).join("");
  return `<section class="panel" aria-label="${esc(s.name)}"><div class="site-head"><h2>${esc(s.name)}</h2>${s.url ? `<a href="${esc(s.url)}">${esc(new URL(s.url).host)}</a>` : ""}
    <div class="state">${s.in_maintenance ? `<span class="pill warn">Maintenance</span>` : ""}<span class="pill ${state[0]}">${state[1]}</span></div></div>
  <div class="stats"><div><div class="stat">Uptime ${up90 == null ? `<strong class="none">No checks yet</strong>` : `<strong>${up90}%</strong>`}</div><div class="bars" role="img" aria-label="Uptime for each of the last 90 days">${uptime}</div>${ends("90 days ago", "Today")}</div>
  <div><div class="stat">Average response ${s.latency_ms == null ? `<strong class="none">No data</strong>` : `<strong>${s.latency_ms} ms</strong>`}</div>${spark(s, i)}${ends("24 hours ago", "Now")}</div>
  <div><div class="stat">Visits this week ${week.length ? `<strong>${week.reduce((a, d) => a + d.visits, 0).toLocaleString()}</strong>` : `<strong class="none">${s.counts_visits ? "No data yet" : "Not counted"}</strong>`}</div>${
    s.counts_visits ? `<div class="bars visits" role="img" aria-label="Visits for each of the last 30 days">${visits}</div>${ends("30 days ago", "Today")}` : `<p class="muted" style="margin:0">This site doesn't track its visitors.</p>`}</div></div></section>`;
}

function render() {
  const sites = data.monitors, [title, text] = headline(sites);
  if ($("headline").textContent !== title) $("headline").textContent = title;
  $("summary").textContent = text;
  document.title = `${title} | Nightjar`;
  $("empty").hidden = sites.length > 0;
  $("content").hidden = !sites.length;
  if (!sites.length) return;
  $("key").innerHTML = sites.map((s, i) => `<span><i style="background:${color(i)}"></i>${esc(s.name)}</span>`).join("");
  drawChart(sites);
  $("sites").innerHTML = sites.map(siteCard).join("");
  const rows = [...data.open_incidents, ...data.recent_incidents];
  $("incidents").innerHTML = rows.length
    ? rows.map((i) => `<li><b>${esc(i.monitor_name)}</b><span class="when muted">${when(i.started_at)}</span><span class="num ${i.resolved_at ? "" : "open"}">${duration(i.resolved_at ? i.duration_s : (Date.now() - new Date(i.started_at)) / 1000)}${i.resolved_at ? "" : " so far"}</span></li>`).join("")
    : `<li class="plain">Nothing has gone down in the last 90 days.</li>`;
}

// Point at (or tap) a day to read it under its chart.
$("sites").addEventListener("pointerover", (e) => {
  const read = e.target.closest(".bars")?.parentElement.querySelector("[data-read]");
  if (read && e.target.dataset.t) read.textContent = e.target.dataset.t;
});
$("sites").addEventListener("pointerout", (e) => {
  const read = e.target.closest(".bars")?.parentElement.querySelector("[data-read]");
  if (read && e.pointerType === "mouse") read.textContent = "";
});

const tick = () => { if (data) $("updated").textContent = `Updated ${ago(data.updated_at)}`; };

async function load() {
  try {
    const res = await fetch("/api/status");
    if (!res.ok) throw new Error(res.status);
    data = await res.json();
    received = Date.now();
    $("stale").hidden = true;
    render();
    tick();
  } catch {
    $("stale").hidden = false;
    $("stale").textContent = received ? `Can't reach Nightjar right now. This is how things looked at ${clock(received)}.` : "Can't reach Nightjar right now. Trying again every 30 seconds.";
    if (!received) $("headline").textContent = "Status unavailable";
  }
}

load();
setInterval(() => { if (!document.hidden) load(); }, 30000);
setInterval(tick, 5000);
document.addEventListener("visibilitychange", () => { if (!document.hidden && Date.now() - (received || 0) > 30000) load(); });
let width = innerWidth;
addEventListener("resize", () => { if (data?.monitors.length && innerWidth !== width) { width = innerWidth; drawChart(data.monitors); } });
