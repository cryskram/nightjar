// Top bar and footer. Pages under /admin/ get the owner's menu, everything else the public one.
const MARK = `<svg viewBox="0 0 22 22" aria-hidden="true"><path d="M13.5 2.2a9 9 0 1 0 6.3 12.9A7.6 7.6 0 0 1 13.5 2.2Z" fill="#5b9dff"/><circle cx="16.6" cy="7.4" r="1.7" fill="#e9eef7"/></svg>`;
const admin = location.pathname.startsWith("/admin");
const pages = admin
  ? [["/admin/", "Dashboard"], ["/admin/incidents.html", "Incidents"], ["/admin/settings.html", "Settings"], ["/admin/api.html", "API"], ["/", "Public page"]]
  : [["/", "Status"], ["/agents.html", "How it was built"]];
const here = location.pathname.replace(/index\.html$/, "").replace(/^\/agents$/, "/agents.html");
document.querySelector("nav.top").innerHTML = `<div class="wrap"><a class="brand" href="${admin ? "/admin/" : "/"}">${MARK}Nightjar</a>${
  pages.map(([href, label]) => `<a href="${href}"${href === here ? ' aria-current="page"' : ""}>${label}</a>`).join("")
}<span class="aside" id="updated"></span></div>`;
if (!admin) {
  document.body.insertAdjacentHTML("beforeend", `<footer><div class="wrap"><span>Nightjar watches these sites around the clock.</span><a href="https://github.com/cryskram/nightjar">Source on GitHub</a><a href="/admin/">Admin</a></div></footer>`);
}
