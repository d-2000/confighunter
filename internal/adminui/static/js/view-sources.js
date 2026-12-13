(() => {
"use strict";
const { h, fmt, w: W } = CH;
const INTERVALS = [[900, "هر ۱۵ دقیقه"], [1800, "هر ۳۰ دقیقه"], [3600, "هر ساعت"], [10800, "هر ۳ ساعت"], [21600, "هر ۶ ساعت"], [43200, "هر ۱۲ ساعت"], [86400, "روزانه"], [604800, "هفتگی"]];
const STATUSES = ["pending", "active", "paused", "disabled", "blocked", "retired"];
const TYPE_LABEL = { web: "وب", github: "GitHub", telegram: "تلگرام", manual: "دستی" };
const COLLECTABLE = new Set(["web", "github"]);
const host = u => { try { return new URL(u).host; } catch { return u; } };

CH.register({ id: "sources", title: "منابع", icon: "globe", group: "فضای کاری", keys: "s",
  mount(el) {
    const S = { status: "", type: "", q: "", offset: 0, limit: 50, items: [], health: {}, total: 0 };
    const chips = h("div", { class: "chips" });
    const pager = h("div");
    const table = W.table({
      columns: [
        { key: "name", label: "منبع", sort: r => (r.name || r.url).toLowerCase(), render: r => h("div", { class: "cell-main" }, h("b", null, r.name || host(r.url)), h("span", { class: "muted mono-sm", title: r.url }, r.url)) },
        { key: "type", label: "نوع", sort: r => r.type, render: r => W.badge(TYPE_LABEL[r.type] || r.type, "neutral", false) },
        { key: "status", label: "وضعیت", sort: r => r.status, render: r => W.status("source", r.status) },
        { key: "score", label: "امتیاز", sort: r => (S.health[r.id] || {}).score, render: r => { const x = S.health[r.id] || {}; return x.score != null ? W.score(x.score, x.confidence) : h("span", { class: "muted", title: "پس از ۳ دریافت موفق و ۳ کانفیگ تست‌شده" }, "—"); } },
        { key: "cfg", label: "کانفیگ", cls: "col-num", sort: r => (S.health[r.id] || {}).config_count, render: r => fmt.int((S.health[r.id] || {}).config_count) },
        { key: "rate", label: "موفقیت دریافت", cls: "col-num", sort: r => (S.health[r.id] || {}).fetch_success_rate_30d, render: r => { const x = S.health[r.id] || {}; return x.fetch_observations_30d ? fmt.pct(x.fetch_success_rate_30d) : "—"; } },
        { key: "last", label: "آخرین بررسی", sort: r => (S.health[r.id] || {}).last_checked_at || "", render: r => fmt.rel((S.health[r.id] || {}).last_checked_at) },
        { key: "next", label: "دریافت بعدی", render: r => { const x = S.health[r.id] || {}; return r.status === "active" ? fmt.rel(x.next_fetch_at) : "—"; } },
        { key: "fail", label: "خطا", cls: "col-num", sort: r => (S.health[r.id] || {}).consecutive_failures, render: r => { const f = (S.health[r.id] || {}).consecutive_failures || 0; return f ? W.badge(fmt.int(f) + " متوالی", f >= 3 ? "bad" : "warn") : h("span", { class: "muted" }, "۰"); } },
        { key: "act", label: "", cls: "col-act", render: r => h("button", { class: "icon-btn", "aria-label": "عملیات", onclick: e => rowMenu(e.currentTarget, r) }, CH.icon("more")) }
      ],
      onRow: r => detail(r),
      empty: W.empty({ icon: "globe", title: "منبعی یافت نشد", hint: "یک منبع اضافه کنید یا فیلترها را تغییر دهید.", action: W.btn("افزودن منبع", { icon: "plus", kind: "primary", onClick: () => addDrawer() }) })
    });

    async function load() {
      try {
        const [page, o] = await Promise.all([CH.api("/admin/sources" + CH.qs({ limit: S.limit, offset: S.offset, status: S.status, type: S.type })), CH.api("/admin/overview")]);
        S.items = page.items; S.total = page.total;
        const by = o.sources.by_status;
        CH.clear(chips).append(W.segmented([["", "همه (" + fmt.int(o.sources.total) + ")"]].concat(STATUSES.filter(s => by[s]).map(s => [s, fmt.label("source", s) + " (" + fmt.int(by[s]) + ")"])), S.status, v => { S.status = v; S.offset = 0; load(); }));
        S.health = S.items.length ? (await CH.api("/admin/sources/health?ids=" + S.items.map(i => i.id).join(","))).items : {};
        draw();
      } catch (e) { CH.ui.err(e); }
    }
    function draw() {
      const q = S.q.toLowerCase();
      table.setRows(q ? S.items.filter(r => (r.name + " " + r.url).toLowerCase().includes(q)) : S.items);
      CH.clear(pager).append(W.pager({ total: S.total, limit: S.limit, offset: S.offset, onPage: o => { S.offset = o; load(); } }));
    }
    async function refreshSource(r) {
      try { await CH.api("/admin/sources/" + r.id + "/refresh", { method: "POST" }); CH.ui.ok("دریافت منبع در صف قرار گرفت"); } catch (e) { CH.ui.err(e); }
    }
    async function setStatus(r, status) {
      const danger = ["disabled", "blocked", "retired"].includes(status);
      if (danger && !await CH.ui.confirm({ title: "تغییر وضعیت به «" + fmt.label("source", status) + "»", body: "دریافت خودکار از «" + (r.name || host(r.url)) + "» متوقف می‌شود.", ok: "تغییر وضعیت", danger: true })) return;
      try { await CH.api("/admin/sources/" + r.id + "/status", { method: "POST", body: JSON.stringify({ status }) }); CH.ui.ok("وضعیت تغییر کرد"); load(); } catch (e) { CH.ui.err(e.status === 409 ? new Error("تغییر وضعیت ممکن نیست: فعال‌سازی فقط پس از یک دریافت موفق مجاز است.") : e); }
    }
    function rowMenu(anchor, r) {
      CH.ui.menu(anchor, [
        { label: "دریافت اکنون", icon: "refresh", disabled: !COLLECTABLE.has(r.type), onClick: () => refreshSource(r) },
        { label: "ویرایش و جزئیات", icon: "edit", onClick: () => detail(r) },
        { label: "کپی نشانی", icon: "copy", onClick: () => CH.copy(r.url) },
        { sep: true },
        r.status === "active" ? { label: "توقف موقت", icon: "pause", onClick: () => setStatus(r, "paused") } : { label: "فعال‌سازی", icon: "play", onClick: () => setStatus(r, "active") },
        { label: "غیرفعال‌سازی", icon: "close", danger: true, onClick: () => setStatus(r, "disabled") },
        { label: "مسدود کردن", icon: "shield", danger: true, onClick: () => setStatus(r, "blocked") },
        { label: "بازنشسته کردن", icon: "trash", danger: true, onClick: () => setStatus(r, "retired") }]);
    }
    function detail(r) {
      const x = S.health[r.id] || {};
      const name = W.input({ value: r.name || "", maxlength: 120, placeholder: "نام نمایشی" });
      const desc = h("textarea", { class: "textarea", rows: 3, maxlength: 2000, placeholder: "توضیح اختیاری" }, r.description || "");
      const interval = W.select(INTERVALS.map(([v, l]) => [String(v), l]), String(r.polling_interval_seconds || 3600));
      if (![...interval.options].some(o => o.value === String(r.polling_interval_seconds))) interval.append(h("option", { value: String(r.polling_interval_seconds), selected: true }, fmt.int(r.polling_interval_seconds) + " ثانیه"));
      const save = W.btn("ذخیره تغییرات", { kind: "primary", icon: "check", onClick: () => W.busy(save, async () => {
        try { await CH.api("/admin/sources/" + r.id, { method: "PATCH", body: JSON.stringify({ name: name.value, description: desc.value, polling_interval_seconds: Number(interval.value) }) }); CH.ui.ok("منبع به‌روزرسانی شد"); d.close(); load(); } catch (e) { CH.ui.err(e); } }) });
      const d = CH.ui.drawer({ title: r.name || host(r.url), subtitle: r.url, content: h("div", { class: "stack-gap" },
        h("div", { class: "kpi-row" },
          h("div", { class: "mini" }, h("span", null, "وضعیت"), W.status("source", r.status)),
          h("div", { class: "mini" }, h("span", null, "امتیاز"), x.score != null ? W.score(x.score, x.confidence) : "—"),
          h("div", { class: "mini" }, h("span", null, "کانفیگ‌ها"), h("b", null, fmt.int(x.config_count))),
          h("div", { class: "mini" }, h("span", null, "موفقیت دریافت (۳۰ روز)"), h("b", null, x.fetch_observations_30d ? fmt.pct(x.fetch_success_rate_30d) : "—"))),
        W.kv([["شناسه", W.mono(r.id)], ["نوع", TYPE_LABEL[r.type] || r.type], ["کشف‌شده توسط", r.discovered_by], ["آخرین بررسی", fmt.dt(x.last_checked_at)], ["آخرین موفقیت", fmt.dt(x.last_success_at)],
          ["دریافت بعدی", r.status === "active" ? fmt.dt(x.next_fetch_at) : "—"], ["خطاهای متوالی", fmt.int(x.consecutive_failures || 0)], ["آخرین کد خطا", x.last_error_code ? W.mono(x.last_error_code) : "—"]]),
        h("form", { class: "form-stack", onsubmit: e => e.preventDefault() }, h("h4", null, "ویرایش"), W.field("نام نمایشی", name), W.field("توضیح", desc), W.field("فاصله‌ی دریافت خودکار", interval, "فقط برای منبع «فعال» اعمال می‌شود. حداقل ۵ دقیقه."), save),
        h("div", { class: "btn-row" }, W.btn("دریافت اکنون", { icon: "refresh", disabled: !COLLECTABLE.has(r.type), onClick: () => refreshSource(r) }), W.btn("کپی نشانی", { icon: "copy", onClick: () => CH.copy(r.url) }))) });
    }
    function addDrawer() {
      const type = W.select([["web", "وب"], ["github", "GitHub"], ["telegram", "تلگرام"], ["manual", "دستی"]], "web");
      const url = W.input({ type: "url", required: true, placeholder: "https://…", dir: "ltr" });
      const name = W.input({ placeholder: "اختیاری", maxlength: 120 });
      const submit = W.btn("افزودن منبع", { kind: "primary", icon: "plus" });
      const now = h("input", { type: "checkbox", checked: true });
      const form = h("form", { class: "form-stack", onsubmit: async e => { e.preventDefault(); await W.busy(submit, async () => {
        try {
          const created = await CH.api("/admin/sources", { method: "POST", body: JSON.stringify({ type: type.value, url: url.value.trim(), name: name.value.trim() }) });
          const sid = created.source && created.source.id;
          if (created.created === false) CH.ui.toast("این منبع از قبل ثبت شده بود.", "info");
          if (sid && now.checked && COLLECTABLE.has(type.value)) { await CH.api("/admin/sources/" + sid + "/refresh", { method: "POST" }); CH.ui.ok("منبع ثبت شد و دریافت آن در صف قرار گرفت"); }
          else CH.ui.ok("منبع ثبت شد؛ برای شروع «دریافت اکنون» را بزنید");
          d.close(); load();
        } catch (err) { CH.ui.err(err); } }); } },
        W.field("نوع منبع", type), W.field("نشانی", url, "لینک Subscription یا صفحه‌ی حاوی کانفیگ. فقط نشانی‌های عمومی HTTPS با پورت ۴۴۳ پذیرفته می‌شوند."), W.field("نام نمایشی", name),
        h("label", { class: "check" }, now, h("span", null, "همین حالا دریافت شود (نیازمند اجرای سرویس worker)")), submit);
      const d = CH.ui.drawer({ title: "افزودن منبع", subtitle: "منبع جدید تا اولین دریافت موفق «در انتظار» می‌ماند", content: form });
      url.focus();
    }
    function batchDrawer(prefill) {
      let preview = null, snap = "";
      const type = W.select([["web", "وب"], ["github", "GitHub"]], "web");
      const text = h("textarea", { class: "textarea", rows: 8, dir: "ltr", spellcheck: "false", placeholder: "https://example.org/sub.txt\nhttps://github.com/user/repo" }, prefill || "");
      const fetchNow = h("input", { type: "checkbox", checked: true });
      const report = h("div"), importBtn = W.btn("تأیید و ثبت منابع", { kind: "primary", icon: "check", disabled: true });
      const previewBtn = W.btn("پیش‌نمایش", { icon: "search", onClick: () => W.busy(previewBtn, async () => {
        try {
          snap = type.value + "\n" + text.value;
          preview = await CH.api("/admin/sources/import/preview", { method: "POST", body: JSON.stringify({ type: type.value, content: text.value }) });
          CH.clear(report).append(h("div", { class: "kpi-row" }, ...[["مجموع", preview.total, "neutral"], ["قابل ثبت", preview.accepted, "ok"], ["تکراری", preview.duplicates, "warn"], ["نامعتبر", preview.rejected, "bad"]].map(([l, v, t]) => h("div", { class: "mini mini-" + t }, h("span", null, l), h("b", null, fmt.int(v))))),
            (preview.sources || []).length ? h("ul", { class: "plain-list" }, preview.sources.slice(0, 30).map(s => h("li", null, W.badge(TYPE_LABEL[s.type] || s.type, "neutral", false), h("span", { class: "mono-sm" }, s.url)))) : null);
          importBtn.disabled = !(preview.accepted > 0);
        } catch (e) { preview = null; importBtn.disabled = true; CH.ui.err(e); } }) });
      importBtn.onclick = () => W.busy(importBtn, async () => {
        if (!preview || snap !== type.value + "\n" + text.value) { CH.ui.toast("متن پس از پیش‌نمایش تغییر کرده؛ دوباره پیش‌نمایش بگیرید.", "warn"); importBtn.disabled = true; return; }
        try { const r = await CH.api("/admin/sources/import", { method: "POST", body: JSON.stringify({ type: type.value, content: text.value }) }); CH.ui.ok(fmt.int(r.accepted) + " منبع ثبت شد");
          if (fetchNow.checked) { const ids = (r.sources || []).filter(x => COLLECTABLE.has(x.type)).map(x => x.id); let n = 0; for (const id of ids.slice(0, 100)) { try { await CH.api("/admin/sources/" + id + "/refresh", { method: "POST" }); n++; } catch { /* reported below */ } } if (n) CH.ui.ok("دریافت " + fmt.int(n) + " منبع در صف قرار گرفت"); }
          d.close(); load(); } catch (e) { CH.ui.err(e); } });
      const d = CH.ui.drawer({ title: "ورود گروهی منابع", subtitle: "هر نشانی در یک خط؛ قبل از ذخیره، گزارش پیش‌نمایش را ببینید", wide: true,
        content: h("div", { class: "form-stack" }, W.field("نوع منبع", type), W.field("نشانی‌ها", text), h("label", { class: "check" }, fetchNow, h("span", null, "بعد از ثبت، دریافت همه همین حالا شروع شود")), h("div", { class: "btn-row" }, previewBtn, importBtn), report) });
      if (prefill) setTimeout(() => previewBtn.click(), 50);
    }

    const search = W.search("جست‌وجو در منبع‌ها…", v => { S.q = v; draw(); });
    const typeSel = W.select([["", "همه‌ی انواع"], ["web", "وب"], ["github", "GitHub"], ["telegram", "تلگرام"], ["manual", "دستی"]], "", { "aria-label": "نوع منبع", onchange: e => { S.type = e.target.value; S.offset = 0; load(); } });
    el.append(h("div", { class: "view-stack" },
      h("div", { class: "view-head" }, h("div", null, h("h2", null, "منابع"), h("p", { class: "muted" }, "مدیریت منابع کشف کانفیگ و سلامت دریافت آن‌ها")),
        h("div", { class: "view-actions" }, W.btn("ورود گروهی", { icon: "layers", onClick: () => batchDrawer() }), W.btn("افزودن منبع", { icon: "plus", kind: "primary", onClick: addDrawer }))),
      chips, h("div", { class: "toolbar" }, search, typeSel, W.btn("", { icon: "refresh", kind: "ghost", title: "بارگذاری دوباره", onClick: load })),
      W.card({ body: table.el }), pager));
    this.search = search.querySelector("input");
    this.refresh = async () => {
      const p = CH.takeParams("sources");
      if (p.add) setTimeout(addDrawer, 0);
      if (p.batch) setTimeout(() => batchDrawer(p.batch), 0);
      await load();
    };
  } });
})();
