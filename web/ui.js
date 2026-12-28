export const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

/** 5025 -> "1 hr 23 min" */
export function duration(seconds) {
  const s = Math.max(0, Math.floor(seconds || 0));
  const parts = [[Math.floor(s / 86400), "day"], [Math.floor((s % 86400) / 3600), "hr"], [Math.floor((s % 3600) / 60), "min"]]
    .filter(([n]) => n).slice(0, 2).map(([n, u]) => `${n} ${u}${u === "day" && n > 1 ? "s" : ""}`);
  return parts.join(" ") || `${s} sec`;
}

/** An SVG path through the points, lifting the pen wherever a value is null. */
export function linePath(values, x, y) {
  let d = "", pen = false;
  values.forEach((v, i) => {
    if (v == null) { pen = false; return; }
    const at = `${x(i).toFixed(1)},${y(v).toFixed(1)}`;
    const alone = !pen && values[i + 1] == null;
    d += (pen ? "L" : "M") + at + (alone ? `h.1` : "");
    pen = true;
  });
  return d;
}

/** The smallest round axis maximum that fits, and its gridlines. */
export function axis(max) {
  const step = [5, 10, 20, 25, 50, 100, 200, 250, 500, 1000, 2000, 2500, 5000, 10000, 20000].find((s) => s * 4 >= max) || Math.ceil(max / 4);
  return [0, 1, 2, 3, 4].map((n) => n * step);
}
