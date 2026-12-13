(() => {
"use strict";
const { h, icon, fmt } = CH, W = CH.w;

W.badge = (text, tone = "neutral", dot = true) => h("span", { class: "badge badge-" + tone }, dot ? h("i", { class: "badge-dot" }) : null, text);
W.status = (kind, v) => W.badge(fmt.label(kind, v), fmt.tone(v));
W.mono = (text, title) => h("code", { class: "mono", title: title || text }, text);
W.idChip = id => h("button", { class: "id-chip", title: "کپی شناسه: " + id, onclick: e => { e.stopPropagation(); CH.copy(id); } }, fmt.short(id, 8));

W.scoreTone = s => (s == null ? "neutral" : s >= 80 ? "ok" : s >= 60 ? "info" : s >= 40 ? "warn" : "bad");
W.score = (score, confidence) => {
  if (score == null) return h("span", { class: "muted" }, "—");
  const bar = h("span", { class: "meter-fill tone-" + W.scoreTone(score), style: { "--w": Math.max(2, Math.min(100, score)) + "%" } });
  return h("span", { class: "meter", title: confidence != null ? "اطمینان: " + fmt.pct(confidence) : "" },
    h("b", { class: "meter-num" }, fmt.n(score)), h("span", { class: "meter-track" }, bar));
};

W.kpi = ({ label, value, sub, tone = "neutral", icon: ic, onClick }) => {
  const tag = onClick ? "button" : "div";
  return h(tag, { class: "kpi kpi-" + tone + (onClick ? " is-link" : ""), onclick: onClick },
    h("span", { class: "kpi-icon" }, icon(ic || "info", 20)),
    h("span", { class: "kpi-body" }, h("span", { class: "kpi-label" }, label), h("b", { class: "kpi-value" }, value), sub ? h("span", { class: "kpi-sub" }, sub) : null));
};
W.card = ({ title, subtitle, actions, body, cls = "" }) => h("section", { class: "card " + cls },
  title ? h("header", { class: "card-head" }, h("div", null, h("h3", null, title), subtitle ? h("p", { class: "muted" }, subtitle) : null), actions ? h("div", { class: "card-actions" }, actions) : null) : null,
  body);
W.empty = ({ icon: ic = "info", title, hint, action }) => h("div", { class: "empty" }, h("span", { class: "empty-icon" }, icon(ic, 28)), h("b", null, title), hint ? h("p", { class: "muted" }, hint) : null, action || null);
W.skeleton = (rows = 4) => h("div", { class: "skeleton-list", "aria-busy": "true", "aria-label": "در حال بارگذاری" }, Array.from({ length: rows }, () => h("div", { class: "skeleton" })));
W.btn = (label, { icon: ic, kind = "secondary", size = "", onClick, title, disabled } = {}) =>
  h("button", { class: "btn btn-" + kind + (size ? " btn-" + size : ""), title, disabled: !!disabled, onclick: onClick }, ic ? icon(ic, 16) : null, label ? h("span", null, label) : null);
W.iconBtn = (ic, label, onClick) => h("button", { class: "icon-btn", "aria-label": label, title: label, onclick: onClick }, icon(ic, 18));

/* busy wrapper: disables a button while an async action runs */
W.busy = async (btn, fn) => {
  if (btn.disabled) return;
  btn.disabled = true; btn.classList.add("is-busy");
  try { return await fn(); } finally { btn.disabled = false; btn.classList.remove("is-busy"); }
};

/* ---------- form fields ---------- */
let uid = 0;
W.field = (label, control, hint) => {
  const id = "f" + (++uid);
  if (control.id === "") control.id = id;
  return h("label", { class: "field", for: control.id || id }, h("span", { class: "field-label" }, label), control, hint ? h("span", { class: "field-hint" }, hint) : null);
};
W.input = (props = {}) => h("input", { class: "input", ...props });
W.select = (options, value, props = {}) => h("select", { class: "select", value, ...props }, options.map(o => { const [v, l] = Array.isArray(o) ? o : [o, o]; return h("option", { value: v, selected: v === value }, l); }));
W.search = (placeholder, onInput) => {
  const input = h("input", { class: "input search-input", type: "search", placeholder, "aria-label": placeholder, oninput: CH.debounce(() => onInput(input.value.trim()), 180) });
  return h("span", { class: "search-box" }, icon("search", 16), input);
};
W.segmented = (options, value, onChange) => {
  const wrap = h("div", { class: "segmented", role: "group" });
  const draw = v => { CH.clear(wrap).append(...options.map(([k, l]) => h("button", { class: "seg" + (k === v ? " is-on" : ""), "aria-pressed": String(k === v), onclick: () => { draw(k); onChange(k); } }, l))); };
  draw(value);
  return wrap;
};
W.tabs = (tabs, active, onChange) => {
  const wrap = h("div", { class: "tabs", role: "tablist" });
  const draw = a => { CH.clear(wrap).append(...tabs.map(([k, l]) => h("button", { class: "tab" + (k === a ? " is-on" : ""), role: "tab", "aria-selected": String(k === a), onclick: () => { draw(k); onChange(k); } }, l))); };
  draw(active);
  return wrap;
};
W.kv = pairs => h("dl", { class: "kv" }, pairs.filter(Boolean).flatMap(([k, v]) => [h("dt", null, k), h("dd", null, v == null || v === "" ? "—" : v)]));

/* ---------- pager ---------- */
W.pager = ({ total, limit, offset, onPage }) => {
  if (!total || total <= limit) return h("div", { class: "pager pager-single" }, h("span", { class: "muted" }, total ? fmt.int(total) + " مورد" : ""));
  const from = offset + 1, to = Math.min(total, offset + limit);
  return h("div", { class: "pager" },
    h("span", { class: "muted" }, fmt.int(from) + " تا " + fmt.int(to) + " از " + fmt.int(total)),
    h("div", { class: "pager-btns" },
      h("button", { class: "btn btn-ghost btn-sm", disabled: offset <= 0, onclick: () => onPage(Math.max(0, offset - limit)) }, icon("right", 16), "قبلی"),
      h("button", { class: "btn btn-ghost btn-sm", disabled: to >= total, onclick: () => onPage(offset + limit) }, "بعدی", icon("left", 16))));
};

/* ---------- data table with sorting and optional selection ---------- */
W.table = ({ columns, rows = [], rowKey = "id", selectable = false, onRow, empty, onSelect }) => {
  let data = rows, sortKey = null, sortDir = 1;
  const selected = new Set();
  const wrap = h("div", { class: "table-wrap" });
  const render = () => {
    CH.clear(wrap);
    if (!data.length) { wrap.append(empty || W.empty({ icon: "info", title: "داده‌ای برای نمایش نیست" })); return; }
    const sorted = sortKey ? data.slice().sort((a, b) => {
      const c = columns.find(x => x.key === sortKey), va = c.sort(a), vb = c.sort(b);
      if (va == null && vb == null) return 0; if (va == null) return 1; if (vb == null) return -1;
      return (typeof va === "string" ? va.localeCompare(vb, "fa") : va - vb) * sortDir;
    }) : data;
    const all = h("input", { type: "checkbox", "aria-label": "انتخاب همه", checked: sorted.length > 0 && sorted.every(r => selected.has(r[rowKey])),
      onchange: e => { sorted.forEach(r => e.target.checked ? selected.add(r[rowKey]) : selected.delete(r[rowKey])); render(); onSelect && onSelect(selected); } });
    const head = h("tr", null, selectable ? h("th", { class: "col-check" }, all) : null, columns.map(c => h("th", { class: c.cls || "", "aria-sort": sortKey === c.key ? (sortDir > 0 ? "ascending" : "descending") : "none" },
      c.sort ? h("button", { class: "th-sort", onclick: () => { if (sortKey === c.key) sortDir = -sortDir; else { sortKey = c.key; sortDir = 1; } render(); } }, c.label, h("i", { class: "sort-ind" })) : c.label)));
    const body = sorted.map(r => {
      const tr = h("tr", { class: onRow ? "is-clickable" : "", tabindex: onRow ? "0" : null, onclick: e => { if (onRow && !e.target.closest("button,a,input,select,label")) onRow(r); },
        onkeydown: e => { if (onRow && e.key === "Enter" && e.target === tr) onRow(r); } },
        selectable ? h("td", { class: "col-check" }, h("input", { type: "checkbox", "aria-label": "انتخاب ردیف", checked: selected.has(r[rowKey]),
          onchange: e => { e.target.checked ? selected.add(r[rowKey]) : selected.delete(r[rowKey]); onSelect && onSelect(selected); } })) : null,
        columns.map(c => h("td", { class: c.cls || "", "data-label": c.label }, c.render ? c.render(r) : r[c.key] == null || r[c.key] === "" ? "—" : String(r[c.key]))));
      return tr;
    });
    wrap.append(h("table", { class: "table" }, h("thead", null, head), h("tbody", null, body)));
  };
  render();
  return { el: wrap, setRows: r => { data = r; for (const k of [...selected]) if (!r.some(x => x[rowKey] === k)) selected.delete(k); render(); onSelect && onSelect(selected); },
    selected: () => [...selected], clear: () => { selected.clear(); render(); onSelect && onSelect(selected); }, rows: () => data };
};

/* ---------- charts (SVG, themeable through CSS classes) ---------- */
W.donut = (items, centerLabel) => {
  const total = items.reduce((a, b) => a + b.value, 0);
  const svg = h("svg:svg", { class: "donut", viewBox: "0 0 42 42", role: "img", "aria-label": centerLabel || "نمودار توزیع" });
  svg.append(h("svg:circle", { class: "donut-track", cx: 21, cy: 21, r: 15.915, fill: "none", "stroke-width": 5 }));
  let acc = 0;
  items.forEach((it, i) => {
    if (!it.value || !total) return;
    const pct = it.value / total * 100;
    svg.append(h("svg:circle", { class: "donut-seg c" + (i % 6 + 1), cx: 21, cy: 21, r: 15.915, fill: "none", "stroke-width": 5,
      "stroke-dasharray": pct.toFixed(3) + " " + (100 - pct).toFixed(3), "stroke-dashoffset": (25 - acc).toFixed(3) }, h("svg:title", null, it.label + ": " + fmt.int(it.value))));
    acc += pct;
  });
  svg.append(h("svg:text", { class: "donut-num", x: 21, y: 22.5, "text-anchor": "middle" }, fmt.int(total)));
  const legend = h("ul", { class: "legend" }, items.map((it, i) => h("li", null, h("i", { class: "dot c" + (i % 6 + 1) }), h("span", null, it.label), h("b", null, fmt.int(it.value)))));
  return h("div", { class: "donut-wrap" }, total ? svg : W.empty({ icon: "info", title: "بدون داده" }), total ? legend : null);
};
W.bars = (points, { label = v => fmt.int(v) } = {}) => {
  const W_ = 240, H_ = 70, n = points.length, max = Math.max(1, ...points.map(p => p.value)), gap = 2, bw = (W_ - gap * (n - 1)) / Math.max(1, n);
  const svg = h("svg:svg", { class: "bars", viewBox: "0 0 " + W_ + " " + H_, preserveAspectRatio: "none", role: "img", "aria-label": "نمودار میله‌ای" });
  points.forEach((p, i) => {
    const bh = p.value ? Math.max(2, p.value / max * (H_ - 6)) : 1;
    svg.append(h("svg:rect", { class: "bar" + (p.value ? "" : " is-zero"), x: (i * (bw + gap)).toFixed(2), y: (H_ - bh).toFixed(2), width: bw.toFixed(2), height: bh.toFixed(2), rx: 1.5 }, h("svg:title", null, p.title + ": " + label(p.value))));
  });
  return svg;
};
W.stack = items => {
  const total = items.reduce((a, b) => a + b.value, 0);
  if (!total) return W.empty({ icon: "info", title: "بدون داده" });
  return h("div", null,
    h("div", { class: "stack", role: "img", "aria-label": "توزیع وضعیت" }, items.filter(i => i.value).map((it, i) => h("span", { class: "stack-seg " + (it.cls || "c" + (i % 6 + 1)), style: { "--w": (it.value / total * 100) + "%" }, title: it.label + ": " + fmt.int(it.value) }))),
    h("ul", { class: "legend legend-inline" }, items.filter(i => i.value).map((it, i) => h("li", null, h("i", { class: "dot " + (it.cls || "c" + (i % 6 + 1)) }), h("span", null, it.label), h("b", null, fmt.int(it.value))))));
};
W.componentBars = (components, defs) => h("div", { class: "comp-list" }, defs.filter(d => components && components[d.key] != null).map(d => {
  const v = Number(components[d.key]);
  const val = d.pct === false ? v * 100 : v;
  return h("div", { class: "comp" }, h("div", { class: "comp-top" }, h("span", null, d.label), h("b", null, d.fmt ? d.fmt(v) : fmt.n(val))),
    h("span", { class: "meter-track" }, h("span", { class: "meter-fill tone-" + W.scoreTone(Math.min(100, val)), style: { "--w": Math.max(1, Math.min(100, val)) + "%" } })));
}));
})();
