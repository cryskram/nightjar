import { api, esc } from "/admin/api.js";
import { linePath } from "/ui.js";

const $ = (id) => document.getElementById(id);
const tilesStatus = $("tiles-status"), tableStatus = $("table-status"), pageError = $("page-error");
const tbody = $("monitors-body"), table = $("monitors-table");
const form = $("add-form"), formError = $("form-error"), pushResult = $("push-result");
const targetInput = $("f-target"), typeSelect = $("f-type"), targetHint = $("target-hint");

const HINTS = {
  http: "Full URL, for example https://example.com",
  tcp: "Host and port, for example example.com:80",
  dns: "Host name, for example example.com",
  ssl: "Host, or host and port, for example example.com",
  push: "Nightjar gives you a URL that your job calls. The target is only a label.",
};
typeSelect.addEventListener("change", () => {
  targetHint.textContent = HINTS[typeSelect.value] || "";
  targetInput.placeholder = typeSelect.value === "http" ? "https://example.com" : "target";
});

function timeAgo(iso) {
  if (!iso) return "never";
  const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

function sparkline(points, w = 96, h = 24) {
  const vals = points.filter((v) => v != null);
  if (!vals.length) return `<span class="muted">—</span>`;
  const min = Math.min(...vals), span = Math.max(...vals) - min || 1;
  const d = linePath(points, (i) => (i * w) / (points.length - 1), (v) => h - 2 - ((v - min) / span) * (h - 4));
  return `<svg class="spark" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" role="img" aria-label="latency trend"><path d="${d}" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`;
}

// The last uptime and trend of each row, so a refresh does not blank them.
const seen = new Map();

const errText = (e) => e.message || String(e);

async function loadSummary() {
  try {
    const s = await api("/stats/summary");
    $("t-monitors").textContent = s.monitors ?? 0;
    $("t-up").textContent = s.up ?? 0;
    $("t-down").textContent = s.down ?? 0;
    $("t-incidents").textContent = s.open_incidents ?? 0;
    $("t-uptime").textContent = s.uptime_pct_24h == null ? "—" : `${s.uptime_pct_24h}%`;
    tilesStatus.hidden = true;
  } catch (e) {
    tilesStatus.textContent = `Could not load summary: ${errText(e)}`;
    tilesStatus.hidden = false;
  }
}

async function enrichRow(tr, id) {
  const upCell = tr.querySelector("[data-uptime]");
  const latCell = tr.querySelector("[data-lat]");
  try {
    const [stats, history] = await Promise.all([
      api(`/monitors/${id}/stats`),
      api(`/monitors/${id}/history?window=24h&buckets=24`),
    ]);
    upCell.textContent = stats.uptime_pct == null ? "—" : `${stats.uptime_pct}%`;
    latCell.innerHTML = sparkline(history.map((b) => b.avg_latency_ms));
    seen.set(id, [upCell.textContent, latCell.innerHTML]);
  } catch {
    upCell.textContent = "—";
    latCell.innerHTML = `<span class="muted">—</span>`;
  }
}

async function loadMonitors() {
  let monitors;
  try {
    monitors = await api("/monitors");
  } catch (e) {
    table.hidden = true;
    tableStatus.hidden = false;
    tableStatus.textContent = `Could not load monitors: ${errText(e)}`;
    return;
  }
  if (!monitors.length) {
    table.hidden = true;
    tableStatus.hidden = false;
    tableStatus.textContent = "No monitors yet. Add your first one below.";
    return;
  }
  table.hidden = false;
  tableStatus.hidden = true;
  const focused = document.activeElement.closest("tr[data-id] [data-act]");
  const focusId = focused?.closest("tr").dataset.id;
  tbody.innerHTML = monitors.map((m) => `<tr data-id="${m.id}">
    <td><span class="pill ${m.enabled ? esc(m.status) : ""}">${m.enabled ? esc(m.status) : "paused"}</span></td>
    <td><a href="/admin/monitor.html?id=${m.id}">${esc(m.name)}</a>${m.config?.public === true ? ` <span class="pill public">public</span>` : ""}<span class="target">${esc(m.target)}</span></td>
    <td class="hide-sm">${esc(m.type)}</td>
    <td class="num hide-sm" data-uptime>${seen.get(m.id)?.[0] ?? "…"}</td>
    <td class="lat hide-sm" data-lat>${seen.get(m.id)?.[1] ?? "…"}</td>
    <td class="hide-sm">${esc(timeAgo(m.last_checked_at))}</td>
    <td><span class="actions">
      ${m.enabled
        ? `<button class="secondary" data-act="pause">Pause</button>`
        : `<button class="secondary" data-act="resume">Resume</button>`}
      <button class="secondary" data-act="delete">Delete</button>
    </span></td>
  </tr>`).join("");
  // Redrawing drops the keyboard focus, so put it back.
  if (focused) tbody.querySelector(`tr[data-id="${focusId}"] [data-act="${focused.dataset.act}"]`)?.focus();
  await Promise.allSettled(
    [...tbody.querySelectorAll("tr")].map((tr) => enrichRow(tr, Number(tr.dataset.id))),
  );
}

tbody.addEventListener("click", async (ev) => {
  const btn = ev.target.closest("button[data-act]");
  if (!btn) return;
  const tr = btn.closest("tr");
  const id = Number(tr.dataset.id);
  const act = btn.dataset.act;
  try {
    if (act === "delete" && !confirm(`Delete “${tr.querySelector("a").textContent}” with all its history?`)) return;
    btn.disabled = true;
    if (act === "pause") await api(`/monitors/${id}/pause`, { method: "POST" });
    else if (act === "resume") await api(`/monitors/${id}/resume`, { method: "POST" });
    else if (act === "delete") { await api(`/monitors/${id}`, { method: "DELETE" }); }
    await refresh();
  } catch (e) {
    pageError.hidden = false;
    pageError.textContent = `Action failed: ${errText(e)}`;
  } finally {
    btn.disabled = false;
  }
});

form.addEventListener("submit", async (ev) => {
  ev.preventDefault();
  formError.hidden = true;
  pushResult.hidden = true;
  const type = typeSelect.value;
  const payload = {
    name: $("f-name").value.trim(),
    type,
    target: targetInput.value.trim(),
    interval_s: Number($("f-interval").value) || 60,
    config: {},
  };
  const kw = $("f-keyword").value.trim();
  if (type === "http" && kw) payload.config.keyword = kw;
  if ($("f-public").checked) payload.config.public = true;
  if ($("f-url").value.trim()) payload.config.url = $("f-url").value.trim();
  if ($("f-tag").value.trim()) payload.config.analytics_site_tag = $("f-tag").value.trim();
  try {
    const created = await api("/monitors", { method: "POST", body: payload });
    form.reset();
    typeSelect.dispatchEvent(new Event("change"));
    $("f-interval").value = "60";
    const token = created && created.config && created.config.token;
    if (created.type === "push" && token) {
      pushResult.hidden = false;
      pushResult.innerHTML = `Push URL (send heartbeats here): <code>${esc(location.origin + "/api/push/" + token)}</code>`;
    }
    await refresh();
  } catch (e) {
    formError.hidden = false;
    formError.textContent = errText(e);
  }
});

async function refresh() {
  pageError.hidden = true;
  await Promise.all([loadSummary(), loadMonitors()]);
}

refresh();
setInterval(() => { if (!document.hidden) refresh(); }, 15000);
