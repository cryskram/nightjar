import { api, esc } from "/admin/api.js";

try {
  const { paths } = await api("/openapi.json");
  const groups = {};
  for (const [path, methods] of Object.entries(paths)) {
    for (const [method, op] of Object.entries(methods)) {
      const query = (op.parameters || []).filter((p) => p.in === "query").map((p) => p.name);
      (groups[path.split("/")[2]] ||= []).push(`<div class="route"><b>${esc(method.toUpperCase())}</b><code>${esc(path)}</code><span class="muted">${esc(op.summary || "")}${query.length ? `. Options: ${esc(query.join(", "))}` : ""}</span></div>`);
    }
  }
  document.getElementById("routes").innerHTML = Object.entries(groups).map(([name, rows]) => `<section class="card"><h2>${esc(name)}</h2>${rows.join("")}</section>`).join("");
} catch (e) {
  const box = document.getElementById("page-error");
  box.textContent = `Could not load the API reference: ${e.message}`;
  box.hidden = false;
}
