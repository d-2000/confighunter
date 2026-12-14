(() => {
"use strict";
const { h, $, fmt, w: W, icon } = CH;
const params = {};
CH.takeParams = id => { const p = params[id] || {}; delete params[id]; return p; };
let current = "";
const mounted = new Set();
const sections = {};

CH.nav = (id, p) => {
  if (p) params[id] = p;
  const target = "#/" + id;
  if (location.hash === target) route(); else location.hash = target;
};
CH.currentView = () => current;
CH.refreshCurrent = () => { const v = CH.views[current]; if (v && v.refresh) return v.refresh(); };

function route() {
  const id = (location.hash.match(/^#\/([a-z]+)/) || [])[1];
  const view = CH.views[id] ? id : "overview";
  const v = CH.views[view];
  if (!sections[view]) { sections[view] = h("section", { class: "view", id: "view-" + view, "aria-labelledby": "nav-" + view }); $("#view-host").append(sections[view]); }
  for (const [k, s] of Object.entries(sections)) s.hidden = k !== view;
  if (!mounted.has(view)) { mounted.add(view); v.mount(sections[view]); }
  current = view;
  CH.$$(".nav-item").forEach(n => { const on = n.dataset.view === view; n.classList.toggle("is-active", on); if (on) n.setAttribute("aria-current", "page"); else n.removeAttribute("aria-current"); });
  document.title = v.title + " | ConfigHunter";
  document.body.classList.remove("nav-open");
  window.scrollTo(0, 0);
  if (v.refresh) Promise.resolve(v.refresh()).catch(CH.ui.err);
}

function buildNav() {
  const groups = {};
  const advanced = new Set(["scores", "jobs", "activity", "probes", "telegram"]);
  for (const id of CH.order) {
    const view = CH.views[id];
    const group = advanced.has(id) ? "ابزارهای پیشرفته" : view.group;
    (groups[group] = groups[group] || []).push(view);
  }
  CH.clear($("#nav")).append(...Object.entries(groups).map(([g, list]) => h("div", { class: "nav-group" }, h("div", { class: "nav-label" }, g),
    ...list.map(v => h("a", { class: "nav-item", id: "nav-" + v.id, href: "#/" + v.id, "data-view": v.id, title: v.title + (v.keys ? " (g ثم " + v.keys + ")" : "") }, icon(v.icon, 19), h("span", null, v.title))))));
}

/* ---------- auto refresh ---------- */
let autoTimer = null;
CH.startAuto = () => {
  clearInterval(autoTimer);
  const s = CH.prefs.autoRefresh;
  const pill = $("#auto-pill");
  pill.hidden = !s;
  if (s) pill.querySelector("span").textContent = "زنده · " + (s >= 60 ? fmt.int(s / 60) + "د" : fmt.int(s) + "ث");
  if (!s) return;
  autoTimer = setInterval(() => { if (!document.hidden && !$("#overlays").children.length && !$("#console").hidden) CH.refreshCurrent(); }, s * 1000);
};

/* ---------- session ---------- */
function show(on) { $("#login").hidden = on; $("#console").hidden = !on; $("#logout").hidden = !on; $("#who").hidden = !on; CH.$$(".needs-session").forEach(e => { e.hidden = !on; }); }
const notice = m => { $("#auth-notice").textContent = m || ""; };
CH.logout = async () => { try { await CH.api("/auth/logout", { method: "POST" }); } catch { /* already logged out */ } CH.state.csrf = ""; show(false); notice("از حساب خارج شدید."); };
CH.onUnauthorized = () => { if (!$("#console").hidden) { show(false); notice("نشست شما منقضی شد؛ دوباره وارد شوید."); } };
async function session() {
  let me;
  try { me = await CH.api("/auth/me"); } catch { show(false); return false; }
  CH.state.user = me.username; CH.state.expires = me.expires_at;
  $("#who").textContent = me.username;
  show(true);
  buildNav(); CH.startAuto(); route();
  return true;
}

/* ---------- command palette ---------- */
function palette() {
  const cmds = [
    ...CH.order.map(id => ({ label: "رفتن به " + CH.views[id].title, hint: CH.views[id].keys ? "g " + CH.views[id].keys : "", icon: CH.views[id].icon, run: () => CH.nav(id) })),
    { label: "افزودن منبع جدید", icon: "plus", run: () => CH.nav("sources", { add: 1 }) },
    { label: "ورود کانفیگ یا Subscription", icon: "plus", run: () => CH.nav("configs", { import: 1 }) },
    { label: "بازمحاسبه‌ی امتیازها", icon: "chart", run: CH.recalc },
    { label: "نمایش کارهای ناموفق", icon: "warn", run: () => CH.nav("jobs", { status: "failed" }) },
    { label: "به‌روزرسانی صفحه‌ی فعلی", icon: "refresh", hint: "R", run: () => CH.refreshCurrent() },
    { label: "تغییر تم تیره/روشن", icon: CH.isDark() ? "sun" : "moon", hint: "T", run: CH.toggleTheme },
    { label: "راهنمای میانبرها", icon: "command", hint: "?", run: help },
    { label: "خروج از حساب", icon: "logout", run: CH.logout }];
  let shown = cmds, idx = 0;
  const list = h("ul", { class: "palette-list", role: "listbox" });
  const input = h("input", { class: "palette-input", placeholder: "جست‌وجوی صفحه یا فرمان…", "aria-label": "پالت فرمان", role: "combobox", "aria-expanded": "true", oninput: () => { const q = input.value.trim().toLowerCase(); shown = cmds.filter(c => c.label.toLowerCase().includes(q)); idx = 0; draw(); } });
  const run = c => { dlg.close(); setTimeout(c.run, 0); };
  function draw() {
    CH.clear(list).append(...(shown.length ? shown.map((c, i) => h("li", { class: "palette-item" + (i === idx ? " is-on" : ""), role: "option", "aria-selected": String(i === idx), onclick: () => run(c), onmousemove: () => { if (idx !== i) { idx = i; draw(); } } },
      icon(c.icon, 18), h("span", null, c.label), c.hint ? h("kbd", { class: "kbd" }, c.hint) : null)) : [h("li", { class: "palette-empty muted" }, "موردی پیدا نشد")]));
    const on = list.querySelector(".is-on"); if (on && on.scrollIntoView) on.scrollIntoView({ block: "nearest" });
  }
  input.addEventListener("keydown", e => {
    if (e.key === "ArrowDown") { e.preventDefault(); idx = Math.min(shown.length - 1, idx + 1); draw(); }
    else if (e.key === "ArrowUp") { e.preventDefault(); idx = Math.max(0, idx - 1); draw(); }
    else if (e.key === "Enter" && shown[idx]) { e.preventDefault(); run(shown[idx]); }
  });
  const dlg = CH.ui.drawer({ title: "پالت فرمان", content: h("div", { class: "palette" }, input, list) });
  dlg.body.closest(".drawer").classList.add("palette-drawer");
  draw(); input.focus();
}
function help() {
  CH.ui.drawer({ title: "میانبرهای صفحه‌کلید", content: h("ul", { class: "plain-list shortcuts" }, CH.shortcuts.map(([k, d]) => h("li", { class: "row-between" }, h("span", null, d), h("kbd", { class: "kbd" }, k)))) });
}

/* ---------- keyboard ---------- */
let gPending = false, gTimer = null;
document.addEventListener("keydown", e => {
  if ($("#console").hidden) return;
  const tag = (e.target.tagName || "").toLowerCase(), typing = ["input", "textarea", "select"].includes(tag) || e.target.isContentEditable;
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") { e.preventDefault(); if (!$("#overlays").children.length) palette(); return; }
  if (typing || e.ctrlKey || e.metaKey || e.altKey || $("#overlays").children.length) return;
  if (gPending) {
    gPending = false; clearTimeout(gTimer);
    const id = CH.order.find(x => CH.views[x].keys === e.key.toLowerCase());
    if (id) { e.preventDefault(); CH.nav(id); }
    return;
  }
  if (e.key === "g") { gPending = true; gTimer = setTimeout(() => { gPending = false; }, 900); }
  else if (e.key === "/") { const v = CH.views[current]; if (v && v.search) { e.preventDefault(); v.search.focus(); } }
  else if (e.key === "?") { help(); }
  else if (e.key === "R") { CH.refreshCurrent(); }
  else if (e.key === "T") { CH.toggleTheme(); }
});

/* ---------- boot ---------- */
CH.applyPrefs();
CH.$$("[data-icon]").forEach(e => e.prepend(CH.icon(e.dataset.icon, Number(e.dataset.size) || 18)));
const themeIcon = () => { const b = $("#theme-toggle"); b.replaceChildren(CH.icon(CH.isDark() ? "sun" : "moon")); };
themeIcon();
CH.themeHook = themeIcon;
$("#login-form").onsubmit = async e => {
  e.preventDefault();
  const f = new FormData(e.target), btn = e.target.querySelector("button");
  await W.busy(btn, async () => {
    try {
      const x = await CH.api("/auth/login", { method: "POST", body: JSON.stringify({ username: f.get("username"), password: f.get("password"), code: f.get("code") }) });
      CH.state.csrf = x.csrf_token; e.target.reset(); notice("");
      await session();
    } catch (err) { notice(err.message); }
  });
};
$("#setup-form").onsubmit = async e => {
  e.preventDefault();
  const f = new FormData(e.target);
  try {
    const x = await CH.api("/auth/setup/confirm", { method: "POST", body: JSON.stringify({ bootstrap_token: f.get("bootstrap_token"), code: f.get("code") }) });
    const box = $("#recovery"); box.textContent = "کدهای بازیابی — فقط همین بار:\n" + x.recovery_codes.join("\n"); box.hidden = false; e.target.reset();
    notice("TOTP فعال شد؛ کدهای بازیابی را همین حالا در محل امن ذخیره کنید."); box.scrollIntoView({ behavior: "smooth", block: "center" });
  } catch (err) { notice(err.message); }
};
$("#logout").onclick = CH.logout;
$("#theme-toggle").onclick = () => { CH.toggleTheme(); themeIcon(); };
$("#palette-open").onclick = palette;
$("#refresh-now").onclick = e => W.busy(e.currentTarget, async () => { await CH.refreshCurrent(); CH.ui.toast("به‌روزرسانی شد", "ok", 1800); });
$("#nav-toggle").onclick = () => document.body.classList.toggle("nav-open");
$("#nav-scrim").onclick = () => document.body.classList.remove("nav-open");
window.addEventListener("hashchange", () => { if (!$("#console").hidden) route(); });
window.addEventListener("keydown", e => { if (e.key === "Escape") document.body.classList.remove("nav-open"); });
session();
})();
