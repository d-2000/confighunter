(() => {
"use strict";
const { h, fmt, w: W } = CH;
const CFG_COMP = [{ key: "reliability_score", label: "پایداری اتصال (۵۰٪)" }, { key: "latency_score", label: "تأخیر (۳۰٪)" }, { key: "jitter_score", label: "نوسان تأخیر (۲۰٪)" }, { key: "freshness_factor", label: "تازگی داده", pct: false }];
const SRC_COMP = [{ key: "config_quality_score", label: "کیفیت کانفیگ‌ها (۴۵٪)" }, { key: "fetch_success_rate_pct", label: "موفقیت دریافت (۲۰٪)" }, { key: "originality_score", label: "اصالت (۱۵٪)" },
  { key: "supply_score", label: "تازگی عرضه (۱۰٪)" }, { key: "breadth_score", label: "حجم کانفیگ (۱۰٪)" }, { key: "coverage_factor", label: "پوشش تست (اطمینان)", pct: false }];

CH.register({ id: "scores", title: "امتیازها", icon: "chart", group: "فضای کاری", keys: "r",
  mount(el) {
    const S = { tab: "sources", region: "", status: "", q: "", offset: 0, limit: 50, items: [] };
    const host = h("div"), pager = h("div"), regionHost = h("span");
    const regionSel = W.select([["", "همه‌ی مناطق"], ["iran-vps", "ایران (iran-vps)"], ["external", "خارج (external)"], ["global", "نامشخص (global)"]], "", { "aria-label": "منطقه", onchange: e => { S.region = e.target.value; S.offset = 0; load(); } });
    regionHost.append(regionSel);

    function columns() {
      const common = [
        { key: "score", label: "امتیاز", sort: r => r.score, render: r => W.score(r.score) },
        { key: "conf", label: "اطمینان", cls: "col-num", sort: r => r.confidence, render: r => fmt.pct(r.confidence) },
        { key: "st", label: "وضعیت", sort: r => r.status, render: r => W.status("score", r.status) },
        { key: "obs", label: "مشاهده", cls: "col-num", sort: r => r.observations, render: r => fmt.int(r.observations) },
        { key: "at", label: "محاسبه", sort: r => r.calculated_at, render: r => fmt.rel(r.calculated_at) }];
      return S.tab === "sources" ?
        [{ key: "name", label: "منبع", sort: r => (r.name || "").toLowerCase(), render: r => h("div", { class: "cell-main" }, h("b", null, r.name), h("span", { class: "muted mono-sm" }, r.url)) }, ...common] :
        [{ key: "name", label: "کانفیگ", sort: r => (r.display_name || r.protocol), render: r => h("div", { class: "cell-main" }, h("b", null, r.display_name || (r.protocol || "").toUpperCase()), h("span", { class: "muted mono-sm" }, r.config_id)) },
          { key: "proto", label: "پروتکل", sort: r => r.protocol, render: r => W.badge(r.protocol, "neutral", false) },
          { key: "region", label: "منطقه", sort: r => r.region, render: r => h("span", { class: "chip" }, r.region) }, ...common];
    }
    let table = null;
    function build() {
      table = W.table({ rowKey: S.tab === "sources" ? "source_id" : "config_id", columns: columns(), onRow: detail,
        empty: W.empty({ icon: "chart", title: "هنوز امتیازی محاسبه نشده", hint: S.tab === "sources" ? "منبع پس از ۳ دریافت موفق و ۳ کانفیگ تست‌شده امتیاز می‌گیرد." : "هر کانفیگ دست‌کم به ۳ نتیجه‌ی تست نیاز دارد.", action: W.btn("بازمحاسبه", { icon: "chart", onClick: CH.recalc }) }) });
      CH.clear(host).append(W.card({ body: table.el }));
    }
    async function load() {
      try {
        const r = await CH.api("/admin/scoring/" + S.tab + CH.qs({ limit: S.limit, offset: S.offset, region: S.tab === "configs" ? S.region : "" }));
        S.items = r.items; draw();
      } catch (e) { CH.ui.err(e); }
    }
    function draw() {
      const q = S.q.toLowerCase();
      let rows = S.items;
      if (S.status) rows = rows.filter(r => r.status === S.status);
      if (q) rows = rows.filter(r => ((r.name || r.display_name || "") + " " + (r.url || "") + " " + (r.protocol || "") + " " + (r.config_id || "")).toLowerCase().includes(q));
      table.setRows(rows);
      CH.clear(pager).append(h("div", { class: "pager" }, h("span", { class: "muted" }, fmt.int(rows.length) + " ردیف در این صفحه"),
        h("div", { class: "pager-btns" }, h("button", { class: "btn btn-ghost btn-sm", disabled: S.offset <= 0, onclick: () => { S.offset = Math.max(0, S.offset - S.limit); load(); } }, CH.icon("right", 16), "قبلی"),
          h("button", { class: "btn btn-ghost btn-sm", disabled: S.items.length < S.limit, onclick: () => { S.offset += S.limit; load(); } }, "بعدی", CH.icon("left", 16)))));
    }
    function detail(r) {
      const src = S.tab === "sources", c = r.components || {};
      CH.ui.drawer({ title: src ? r.name : (r.display_name || (r.protocol || "").toUpperCase()), subtitle: src ? r.url : r.config_id + " · " + r.region, wide: true,
        content: h("div", { class: "stack-gap" },
          h("div", { class: "kpi-row" }, h("div", { class: "mini" }, h("span", null, "امتیاز نهایی"), W.score(r.score)), h("div", { class: "mini" }, h("span", null, "اطمینان"), h("b", null, fmt.pct(r.confidence))),
            h("div", { class: "mini" }, h("span", null, "وضعیت"), W.status("score", r.status)), h("div", { class: "mini" }, h("span", null, "مشاهده‌ها"), h("b", null, fmt.int(r.observations)))),
          r.status !== "scored" ? h("p", { class: "note" }, CH.icon("info", 16), src ? "برای امتیاز گرفتن، منبع به ۳ دریافت موفق در ۳۰ روز اخیر و دست‌کم ۳ کانفیگ تست‌شده نیاز دارد." : "برای امتیاز گرفتن، کانفیگ به ۳ نتیجه‌ی تست در ۳۰ روز اخیر نیاز دارد.") : null,
          W.card({ title: "اجزای امتیاز", subtitle: "هر جزء از ۱۰۰ و با وزن نمایش‌داده‌شده در امتیاز نهایی اثر دارد", body: W.componentBars(c, src ? SRC_COMP : CFG_COMP) }),
          src ? W.kv([["کانفیگ‌های منتشرشده", fmt.int(c.unique_configs)], ["کانفیگ‌های تست‌شده", fmt.int(c.tested_configs)], ["آمادگی امتیاز کیفیت", c.config_quality_ready ? "بله" : "خیر"]]) : W.kv([["میانه‌ی تأخیر", c.latency_available ? fmt.ms(c.median_latency_ms) : "—"], ["میانگین نوسان", c.jitter_available ? fmt.ms(c.average_jitter_ms) : "—"], ["پایداری اتصال", fmt.pct(c.reliability_pct)], ["دامنه‌ی اندازه‌گیری", c.measurement_scope || "tcp_connect"]]),
          h("details", { class: "raw" }, h("summary", null, "داده‌ی خام"), h("pre", { class: "code-box" }, JSON.stringify(c, null, 2)))) });
    }
    function exportCsv() {
      const cols = S.tab === "sources" ? [{ label: "source_id", key: "source_id" }, { label: "name", key: "name" }, { label: "url", key: "url" }, { label: "score", key: "score" }, { label: "confidence", key: "confidence" }, { label: "status", key: "status" }, { label: "observations", key: "observations" }]
        : [{ label: "config_id", key: "config_id" }, { label: "name", key: "display_name" }, { label: "protocol", key: "protocol" }, { label: "region", key: "region" }, { label: "score", key: "score" }, { label: "confidence", key: "confidence" }, { label: "status", key: "status" }];
      CH.download(new Blob([CH.csv(cols, S.items)], { type: "text/csv;charset=utf-8" }), "confighunter-scores-" + S.tab + ".csv");
    }
    const tabsHost = h("span", { class: "tabs-host" });
    const drawTabs = () => CH.clear(tabsHost).append(W.tabs([["sources", "منابع"], ["configs", "کانفیگ‌ها"]], S.tab, t => { S.tab = t; S.offset = 0; regionHost.hidden = t !== "configs"; build(); load(); }));
    drawTabs();
    const statusSeg = W.segmented([["", "همه"], ["scored", "امتیازدار"], ["insufficient_data", "داده ناکافی"]], "", v => { S.status = v; draw(); });
    const search = W.search("جست‌وجو…", v => { S.q = v; draw(); });
    regionHost.hidden = true;
    build();
    el.append(h("div", { class: "view-stack" },
      h("div", { class: "view-head" }, h("div", null, h("h2", null, "امتیازها"), h("p", { class: "muted" }, "رتبه‌بندی توضیح‌پذیر منابع و کانفیگ‌ها بر پایه‌ی داده‌ی واقعی تست")),
        h("div", { class: "view-actions" }, W.btn("CSV", { icon: "download", onClick: exportCsv }), W.btn("بازمحاسبه", { icon: "chart", kind: "primary", onClick: CH.recalc }))),
      h("div", { class: "toolbar" }, tabsHost, search, regionHost, statusSeg),
      host, pager,
      h("details", { class: "card method" }, h("summary", null, "روش امتیازدهی چطور کار می‌کند؟"),
        h("div", { class: "method-body" },
          h("p", null, h("b", null, "کانفیگ: "), "۵۰٪ پایداری اتصال TCP، ۳۰٪ تأخیر میانه، ۲۰٪ نوسان تأخیر. دست‌کم ۳ نتیجه‌ی تست در ۳۰ روز اخیر لازم است."),
          h("p", null, h("b", null, "منبع: "), "۴۵٪ کیفیت کانفیگ‌های خودش (با اولویت نتیجه‌ی ایران)، ۲۰٪ موفقیت دریافت، ۱۵٪ اصالت، ۱۰٪ تازگی عرضه و ۱۰٪ حجم. منبعی که کانفیگ تست‌شده ندارد امتیاز نمی‌گیرد."),
          h("p", { class: "muted" }, "اطمینان از تعداد مشاهده، تازگی و (برای منبع) پوشش تست محاسبه می‌شود. امتیاز فعلی فقط اتصال TCP را می‌سنجد و جایگزین تست کامل پروکسی نیست.")))));
    this.refresh = async () => { const p = CH.takeParams("scores"); if (p.tab && p.tab !== S.tab && (p.tab === "sources" || p.tab === "configs")) { S.tab = p.tab; drawTabs(); regionHost.hidden = S.tab !== "configs"; build(); } await load(); };
    this.search = search.querySelector("input");
  } });
})();
