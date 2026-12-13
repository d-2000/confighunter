(() => {
"use strict";
const CH = window.CH = { views: {}, order: [], fmt: {}, ui: {}, w: {}, state: { csrf: "", user: "", expires: null } };
const SVGNS = "http://www.w3.org/2000/svg";

/* ---------- DOM helpers (never innerHTML; CSP forbids inline styles) ---------- */
CH.$ = (s, r = document) => r.querySelector(s);
CH.$$ = (s, r = document) => Array.from(r.querySelectorAll(s));

function append(el, kids) {
  for (const k of kids) {
    if (k == null || k === false) continue;
    if (Array.isArray(k)) append(el, k);
    else if (k instanceof Node) el.append(k);
    else el.append(document.createTextNode(String(k)));
  }
}
CH.h = function h(tag, props, ...kids) {
  const svg = tag.startsWith("svg:");
  const el = svg ? document.createElementNS(SVGNS, tag.slice(4)) : document.createElement(tag);
  const late = {};
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === "class") el.setAttribute("class", v);
    else if (k === "dataset") Object.assign(el.dataset, v);
    else if (k === "style") { for (const [p, val] of Object.entries(v)) el.style.setProperty(p, String(val)); }
    else if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2).toLowerCase(), v);
    else if (k === "text") el.textContent = v;
    else if (k === "value" || k === "checked" || k === "selected" || k === "disabled" || k === "hidden") late[k] = v;
    else if (v === true) el.setAttribute(k, "");
    else el.setAttribute(k, String(v));
  }
  append(el, kids);
  Object.assign(el, late);
  return el;
};
const h = CH.h;
CH.clear = el => { el.replaceChildren(); return el; };

/* ---------- icons ---------- */
const ICONS = {
  home: "M3 11l9-8 9 8v10a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z",
  globe: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M3 12h18 M12 3c3 3.5 3 14.5 0 18 M12 3c-3 3.5-3 14.5 0 18",
  layers: "M12 2l9 5-9 5-9-5z M3 12l9 5 9-5 M3 17l9 5 9-5",
  chart: "M4 20V10 M10 20V4 M16 20v-7 M22 20H2",
  wifi: "M5 12a10 10 0 0 1 14 0 M8.5 15.5a5 5 0 0 1 7 0 M12 19h.01",
  send: "M22 2L11 13 M22 2l-7 20-4-9-9-4z",
  list: "M8 6h13 M8 12h13 M8 18h13 M3 6h.01 M3 12h.01 M3 18h.01",
  pulse: "M3 12h4l3-8 4 16 3-8h4",
  gear: "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z",
  search: "M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16z M21 21l-4.3-4.3",
  refresh: "M21 12a9 9 0 1 1-3-6.7L21 8 M21 3v5h-5",
  sun: "M12 17a5 5 0 1 0 0-10 5 5 0 0 0 0 10z M12 1v2 M12 21v2 M4.2 4.2l1.4 1.4 M18.4 18.4l1.4 1.4 M1 12h2 M21 12h2 M4.2 19.8l1.4-1.4 M18.4 5.6l1.4-1.4",
  moon: "M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z",
  menu: "M3 6h18 M3 12h18 M3 18h18",
  close: "M18 6L6 18 M6 6l12 12",
  plus: "M12 5v14 M5 12h14",
  download: "M12 3v12 M7 10l5 5 5-5 M4 21h16",
  copy: "M9 9h11v11H9z M5 15H4V4h11v1",
  check: "M20 6L9 17l-5-5",
  warn: "M12 9v4 M12 17h.01 M10.3 3.9L1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z",
  info: "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z M12 16v-4 M12 8h.01",
  play: "M6 4l14 8-14 8z",
  pause: "M6 4h4v16H6z M14 4h4v16h-4z",
  trash: "M3 6h18 M8 6V4h8v2 M19 6l-1 14H6L5 6",
  edit: "M12 20h9 M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z",
  external: "M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6 M15 3h6v6 M10 14L21 3",
  down: "M6 9l6 6 6-6",
  left: "M15 18l-6-6 6-6",
  right: "M9 18l6-6-6-6",
  filter: "M22 3H2l8 9.5V19l4 2v-8.5z",
  bolt: "M13 2L3 14h9l-1 8 10-12h-9z",
  shield: "M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z",
  logout: "M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4 M16 17l5-5-5-5 M21 12H9",
  more: "M5 12h.01 M12 12h.01 M19 12h.01",
  user: "M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2 M12 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8z",
  clock: "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z M12 6v6l4 2",
  key: "M15 7a4 4 0 1 1-3.9 4.9L3 20v-3l3-1v-2l2-1 3.1-3.1A4 4 0 0 1 15 7z",
  command: "M9 6a3 3 0 1 0-3 3h12a3 3 0 1 0-3-3v12a3 3 0 1 0 3-3H6a3 3 0 1 0 3 3z"
};
CH.icon = (name, size = 18) => {
  const svg = h("svg:svg", { class: "icon", width: size, height: size, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", "stroke-width": 1.8, "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true", focusable: "false" });
  for (const d of (ICONS[name] || ICONS.info).split(" M")) svg.append(h("svg:path", { d: (d.startsWith("M") ? "" : "M") + d }));
  return svg;
};

/* ---------- formatting ---------- */
const nf = new Intl.NumberFormat("fa-IR", { maximumFractionDigits: 1 });
const nf0 = new Intl.NumberFormat("fa-IR", { maximumFractionDigits: 0 });
const df = new Intl.DateTimeFormat("fa-IR", { dateStyle: "medium", timeStyle: "short" });
const rtf = new Intl.RelativeTimeFormat("fa", { numeric: "auto" });
const F = CH.fmt;
F.n = v => (v == null || Number.isNaN(Number(v)) ? "—" : nf.format(Number(v)));
F.int = v => (v == null || Number.isNaN(Number(v)) ? "—" : nf0.format(Number(v)));
F.pct = v => (v == null ? "—" : nf.format(Number(v)) + "٪");
F.ms = v => (v == null ? "—" : "\u2066" + nf0.format(Math.round(Number(v))) + " ms\u2069"); // isolate so the unit stays after the number in RTL text
F.dt = v => { const d = v ? new Date(v) : null; return d && !Number.isNaN(d.getTime()) ? df.format(d) : "—"; };
F.rel = v => {
  const d = v ? new Date(v) : null;
  if (!d || Number.isNaN(d.getTime())) return "—";
  const s = Math.round((d.getTime() - Date.now()) / 1000), a = Math.abs(s);
  if (a < 45) return "هم‌اکنون";
  for (const [unit, sec] of [["day", 86400], ["hour", 3600], ["minute", 60]]) if (a >= sec) return rtf.format(Math.round(s / sec), unit);
  return "هم‌اکنون";
};
F.dur = ms => {
  if (ms == null || ms < 0) return "—";
  if (ms < 1000) return nf0.format(ms) + " ms";
  const s = ms / 1000;
  return s < 60 ? nf.format(s) + " ثانیه" : nf.format(s / 60) + " دقیقه";
};
F.short = (s, n = 10) => (s && s.length > n ? s.slice(0, n) + "…" : s || "—");
const LABELS = {
  source: { pending: "در انتظار", active: "فعال", paused: "متوقف", disabled: "غیرفعال", blocked: "مسدود", retired: "بازنشسته" },
  config: { new: "جدید", candidate: "نامزد", verified: "تأییدشده", stale: "قدیمی", disabled: "غیرفعال", rejected: "ردشده" },
  job: { queued: "در صف", running: "در حال اجرا", succeeded: "موفق", completed: "موفق", failed: "ناموفق", canceled: "لغوشده", dead: "از‌کارافتاده" },
  score: { scored: "امتیازدار", insufficient_data: "داده ناکافی" },
  probe: { pending: "در انتظار", active: "فعال", disabled: "ابطال‌شده", revoked: "ابطال‌شده" },
  visibility: { private: "خصوصی", public: "عمومی", unlisted: "فهرست‌نشده" },
  run: { queued: "در صف", running: "در حال اجرا", succeeded: "موفق", failed: "ناموفق", canceled: "لغوشده" }
};
const TONES = { active: "ok", verified: "ok", succeeded: "ok", completed: "ok", scored: "ok", running: "info", candidate: "info", queued: "info",
  pending: "warn", paused: "warn", stale: "warn", new: "warn", insufficient_data: "warn", failed: "bad", blocked: "bad", rejected: "bad", revoked: "bad", dead: "bad" };
F.label = (kind, v) => (LABELS[kind] && LABELS[kind][v]) || v || "—";
F.tone = v => TONES[v] || "neutral";
CH.LABELS = LABELS;

/* ---------- preferences & theme ---------- */
const PREF_KEY = "ch-prefs";
const prefs = CH.prefs = Object.assign({ theme: "auto", density: "comfortable", autoRefresh: 0 }, (() => {
  try { return JSON.parse(localStorage.getItem(PREF_KEY) || "{}"); } catch { return {}; }
})());
CH.savePrefs = () => { try { localStorage.setItem(PREF_KEY, JSON.stringify(prefs)); } catch { /* storage may be blocked */ } };
CH.applyPrefs = () => {
  const root = document.documentElement;
  root.dataset.theme = ["dark", "light", "auto"].includes(prefs.theme) ? prefs.theme : "auto";
  root.dataset.density = prefs.density === "compact" ? "compact" : "comfortable";
  if (CH.themeHook) CH.themeHook();
};
CH.isDark = () => prefs.theme === "dark" || (prefs.theme === "auto" && window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
CH.toggleTheme = () => { prefs.theme = CH.isDark() ? "light" : "dark"; CH.savePrefs(); CH.applyPrefs(); };

/* ---------- API ---------- */
const cookie = n => { const x = document.cookie.split("; ").find(v => v.startsWith(n + "=")); return x ? decodeURIComponent(x.slice(n.length + 1)) : ""; };
CH.api = async function api(path, o = {}) {
  const hd = new Headers(o.headers || {});
  const method = (o.method || "GET").toUpperCase();
  const init = { ...o, method, headers: hd, credentials: "same-origin", cache: "no-store" };
  if (method !== "GET") {
    if (init.body === undefined) init.body = "{}";
    else if (init.body === null) delete init.body; // endpoints such as recalculation reject any body
    hd.set("Content-Type", "application/json");
    hd.set("X-CSRF-Token", CH.state.csrf || cookie("confighunter_csrf"));
  }
  const r = await fetch(path, init);
  if (o.raw) {
    if (!r.ok) { const d = await r.json().catch(() => ({})); throw Object.assign(new Error(d.error || "درخواست ناموفق"), { status: r.status }); }
    return r;
  }
  const d = await r.json().catch(() => ({}));
  if (!r.ok) {
    const err = Object.assign(new Error(CH.friendlyError(d.error, r.status)), { status: r.status, code: d.error });
    if (r.status === 401 && !path.startsWith("/auth/") && CH.onUnauthorized) CH.onUnauthorized();
    throw err;
  }
  return d;
};
const KNOWN = [[/config batch could not be parsed/i, "هیچ کانفیگ معتبری در متن پیدا نشد. متن باید شامل لینک‌های vless:// ، vmess:// ، trojan:// ، ss:// یا محتوای یک Subscription باشد. اگر فقط «لینک Subscription» (آدرس http) داری، آن را از صفحه‌ی «منابع» اضافه کن تا سامانه خودش دریافتش کند.", true],
  [/disabled/i, "این قابلیت در این استقرار غیرفعال است."], [/authentication required/i, "نشست منقضی شده؛ دوباره وارد شوید."], [/CSRF/i, "اعتبار درخواست منقضی شده؛ صفحه را تازه کنید."],
  [/too many/i, "تعداد درخواست‌ها زیاد است؛ کمی بعد دوباره تلاش کنید."], [/unavailable/i, "سرویس موقتاً در دسترس نیست."]];
CH.friendlyError = (msg, status) => {
  if (!msg) return "درخواست ناموفق (" + status + ")";
  const hit = KNOWN.find(([re]) => re.test(msg));
  return hit ? (hit[2] ? hit[1] : hit[1] + " (" + msg + ")") : msg;
};
CH.qs = obj => {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(obj)) if (v !== "" && v != null) p.set(k, v);
  const s = p.toString();
  return s ? "?" + s : "";
};

/* ---------- toast ---------- */
CH.ui.toast = (msg, kind = "info", ms = 5000) => {
  const host = CH.$("#toasts");
  if (!host) return;
  const t = h("div", { class: "toast toast-" + kind, role: kind === "bad" ? "alert" : "status" },
    CH.icon(kind === "ok" ? "check" : kind === "bad" || kind === "warn" ? "warn" : "info", 18),
    h("span", { class: "toast-text" }, msg),
    h("button", { class: "icon-btn", "aria-label": "بستن", onclick: () => t.remove() }, CH.icon("close", 16)));
  host.append(t);
  while (host.children.length > 4) host.firstChild.remove();
  setTimeout(() => t.remove(), ms);
};
CH.ui.ok = m => CH.ui.toast(m, "ok");
CH.ui.err = e => CH.ui.toast(e && e.message ? e.message : String(e), "bad", 8000);

/* ---------- overlays: dialog, drawer, menu ---------- */
const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';
function layer(node, { onClose, closeOnBackdrop = true }) {
  const host = CH.$("#overlays");
  const prev = document.activeElement;
  const wrap = h("div", { class: "overlay" }, node);
  let closed = false;
  const close = result => {
    if (closed) return;
    closed = true;
    document.removeEventListener("keydown", key, true);
    wrap.remove();
    if (prev && prev.focus) { try { prev.focus(); } catch { /* element may be gone */ } }
    if (onClose) onClose(result);
  };
  const key = e => {
    if (e.key === "Escape") { e.stopPropagation(); close(); }
    else if (e.key === "Tab") {
      const f = CH.$$(FOCUSABLE, node).filter(x => !x.hidden && x.offsetParent !== null || x === document.activeElement);
      if (!f.length) return;
      const first = f[0], last = f[f.length - 1];
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
    }
  };
  if (closeOnBackdrop) wrap.addEventListener("mousedown", e => { if (e.target === wrap) close(); });
  document.addEventListener("keydown", key, true);
  host.append(wrap);
  return { close, wrap };
}
CH.ui.confirm = ({ title, body, ok = "تأیید", cancel = "انصراف", danger = false }) => new Promise(resolve => {
  const okBtn = h("button", { class: "btn " + (danger ? "btn-danger" : "btn-primary"), onclick: () => L.close(true) }, ok);
  const node = h("div", { class: "dialog", role: "alertdialog", "aria-modal": "true", "aria-label": title },
    h("h3", null, title), body ? h("p", { class: "muted" }, body) : null,
    h("div", { class: "dialog-actions" }, okBtn, h("button", { class: "btn btn-ghost", onclick: () => L.close(false) }, cancel)));
  const L = layer(node, { onClose: r => resolve(r === true) });
  okBtn.focus();
});
CH.ui.drawer = ({ title, subtitle, wide = false, content, actions }) => {
  const titleEl = h("h2", { class: "drawer-title" }, title);
  const subEl = h("p", { class: "muted drawer-sub" }, subtitle || "");
  const body = h("div", { class: "drawer-body" }, content);
  const closeBtn = h("button", { class: "icon-btn", "aria-label": "بستن پنل", onclick: () => L.close() }, CH.icon("close"));
  const node = h("aside", { class: "drawer" + (wide ? " drawer-wide" : ""), role: "dialog", "aria-modal": "true", "aria-label": title },
    h("header", { class: "drawer-head" }, h("div", null, titleEl, subtitle ? subEl : null), h("div", { class: "drawer-head-actions" }, actions, closeBtn)),
    body);
  const L = layer(node, {});
  closeBtn.focus();
  return { body, close: L.close, setTitle: t => { titleEl.textContent = t; }, setSubtitle: t => { subEl.textContent = t; } };
};
let openMenu = null;
CH.ui.menu = (anchor, items) => {
  if (openMenu) openMenu();
  const m = h("div", { class: "menu", role: "menu" }, items.filter(Boolean).map(it => it.sep ? h("div", { class: "menu-sep" }) :
    h("button", { class: "menu-item" + (it.danger ? " is-danger" : ""), role: "menuitem", disabled: !!it.disabled,
      onclick: () => { cleanup(); it.onClick && it.onClick(); } }, it.icon ? CH.icon(it.icon, 16) : null, h("span", null, it.label))));
  document.body.append(m);
  const r = anchor.getBoundingClientRect();
  m.style.setProperty("--top", Math.min(r.bottom + 6, window.innerHeight - 20) + "px");
  m.style.setProperty("--left", Math.max(8, Math.min(r.left, window.innerWidth - 230)) + "px");
  const away = e => { if (!m.contains(e.target)) cleanup(); };
  const esc = e => { if (e.key === "Escape") cleanup(); };
  function cleanup() { m.remove(); document.removeEventListener("mousedown", away, true); document.removeEventListener("keydown", esc, true); openMenu = null; }
  setTimeout(() => document.addEventListener("mousedown", away, true), 0);
  document.addEventListener("keydown", esc, true);
  openMenu = cleanup;
  const first = m.querySelector("button:not([disabled])");
  if (first) first.focus();
};

/* ---------- misc ---------- */
CH.debounce = (fn, ms = 250) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };
CH.copy = async text => {
  try { await navigator.clipboard.writeText(text); CH.ui.ok("در کلیپ‌بورد کپی شد"); }
  catch {
    const ta = h("textarea", { class: "sr-only", "aria-hidden": "true", value: text });
    document.body.append(ta); ta.select();
    try { document.execCommand("copy"); CH.ui.ok("در کلیپ‌بورد کپی شد"); } catch { CH.ui.toast("کپی خودکار ممکن نشد", "warn"); }
    ta.remove();
  }
};
CH.download = (blob, name) => {
  const url = URL.createObjectURL(blob);
  const a = h("a", { href: url, download: name });
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 30000);
};
CH.csv = (columns, rows) => {
  const esc = v => { const s = v == null ? "" : String(v); return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s; };
  return "\ufeff" + [columns.map(c => esc(c.label)).join(",")].concat(rows.map(r => columns.map(c => esc(c.csv ? c.csv(r) : r[c.key])).join(","))).join("\n");
};
CH.register = view => { CH.views[view.id] = view; CH.order.push(view.id); };
CH.wait = ms => new Promise(r => setTimeout(r, ms));
})();
