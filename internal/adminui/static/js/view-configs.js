(() => {
"use strict";
const { h, fmt, w: W } = CH;
const VIS = [["private", "خصوصی"], ["curated", "منتخب"]];
const MANAGED = [["candidate", "نامزد"], ["disabled", "غیرفعال"], ["rejected", "ردشده"]];
const COMP = [{ key: "reliability_score", label: "پایداری اتصال (۵۰٪)" }, { key: "latency_score", label: "تأخیر (۳۰٪)" }, { key: "jitter_score", label: "نوسان تأخیر (۲۰٪)" }, { key: "freshness_factor", label: "تازگی داده", pct: false }];
const bestRegion = ins => { const r = (ins && ins.regions) || []; return r.find(x => x.status === "scored" && x.region === "iran-vps") || r.find(x => x.status === "scored" && x.region !== "external") || r.find(x => x.status === "scored") || r[0] || null; };
const lat = reg => (reg && reg.components && reg.components.latency_available ? reg.components.median_latency_ms : null);
const label = c => c.display_name || (c.protocol || "").toUpperCase() + " · " + c.id.slice(0, 8);
const tagsOf = s => s.split(/[,،\n]/).map(x => x.trim()).filter(Boolean);

CH.register({ id: "configs", title: "کانفیگ‌ها", icon: "layers", group: "فضای کاری", keys: "c",
  mount(el) {
    const S = { protocol: "", status: "", visibility: "", q: "", offset: 0, limit: 50, items: [], ins: {}, total: 0, sel: new Set(), ov: null, timer: null };
    const banner = h("div");
    const testBadge = r => {
      const x = S.ins[r.id] || {};
      if (x.benchmark_state === "running") return W.badge("در حال تست", "info");
      if (x.benchmark_state === "queued") return W.badge("در صف تست", "info");
      if (x.last_measured_at) return h("span", { class: "test-done", title: fmt.dt(x.last_measured_at) }, W.badge("تست‌شده", "ok"), h("span", { class: "muted" }, fmt.rel(x.last_measured_at)));
      return W.badge("تست‌نشده", "warn");
    };
    const pager = h("div"), bulk = h("div", { class: "bulkbar", hidden: true });
    const protocolSel = W.select([["", "همه‌ی پروتکل‌ها"]], "", { "aria-label": "پروتکل", onchange: e => { S.protocol = e.target.value; S.offset = 0; load(); } });
    const statusSel = W.select([["", "همه‌ی وضعیت‌ها"]].concat(["new", "candidate", "verified", "stale", "disabled", "rejected"].map(s => [s, fmt.label("config", s)])), "", { "aria-label": "وضعیت", onchange: e => { S.status = e.target.value; S.offset = 0; load(); } });
    const visSel = W.select([["", "همه‌ی سطوح نمایش"]].concat(VIS), "", { "aria-label": "نمایش", onchange: e => { S.visibility = e.target.value; S.offset = 0; load(); } });

    const table = W.table({
      selectable: true,
      onSelect: sel => { S.sel = new Set(sel); drawBulk(); },
      columns: [
        { key: "name", label: "کانفیگ", sort: r => label(r).toLowerCase(), render: r => h("div", { class: "cell-main" }, h("b", null, label(r)), h("span", { class: "muted mono-sm" }, r.fingerprint ? r.fingerprint.slice(0, 16) + "…" : r.id)) },
        { key: "protocol", label: "پروتکل", sort: r => r.protocol, render: r => W.badge(r.protocol, "neutral", false) },
        { key: "status", label: "وضعیت", sort: r => r.status, render: r => W.status("config", r.status) },
        { key: "score", label: "امتیاز", sort: r => { const g = bestRegion(S.ins[r.id]); return g && g.score; }, render: r => { const g = bestRegion(S.ins[r.id]); return g && g.score != null ? h("span", { class: "with-chip" }, W.score(g.score, g.confidence), h("span", { class: "chip" }, g.region)) : h("span", { class: "muted" }, "—"); } },
        { key: "lat", label: "تأخیر", cls: "col-num", sort: r => lat(bestRegion(S.ins[r.id])), render: r => fmt.ms(lat(bestRegion(S.ins[r.id]))) },
        { key: "rel", label: "پایداری", cls: "col-num", sort: r => { const g = bestRegion(S.ins[r.id]); return g && g.components && g.components.reliability_pct; }, render: r => { const g = bestRegion(S.ins[r.id]); return g && g.components && g.components.reliability_pct != null ? fmt.pct(g.components.reliability_pct) : "—"; } },
        { key: "src", label: "منبع", cls: "col-num", sort: r => (S.ins[r.id] || {}).source_count, render: r => fmt.int((S.ins[r.id] || {}).source_count) },
        { key: "meas", label: "وضعیت تست", sort: r => { const x = S.ins[r.id] || {}; return x.benchmark_state ? "0" + x.benchmark_state : x.last_measured_at ? "2" + x.last_measured_at : "1"; }, render: testBadge },
        { key: "vis", label: "نمایش", render: r => h("span", { class: "muted" }, fmt.label("visibility", r.visibility)) },
        { key: "act", label: "", cls: "col-act", render: r => h("span", { class: "row-actions" }, W.iconBtn("play", "اجرای تست TCP برای این کانفیگ", async () => { await runBench(r.id, "quick"); load(); }), W.iconBtn("copy", "کپی URI آخرین نسخه", () => copyLatest(r.id)), h("button", { class: "icon-btn", "aria-label": "عملیات", onclick: e => rowMenu(e.currentTarget, r) }, CH.icon("more"))) }
      ],
      onRow: r => detail(r, "info"),
      empty: W.empty({ icon: "layers", title: "کانفیگی یافت نشد", hint: "کانفیگ را وارد کنید یا منبعی را دریافت کنید.", action: W.btn("ورود کانفیگ", { icon: "plus", kind: "primary", onClick: () => importDrawer() }) })
    });

    function drawBulk() {
      const n = S.sel.size;
      bulk.hidden = n === 0;
      CH.clear(bulk).append(h("b", null, fmt.int(n) + " کانفیگ انتخاب شد"),
        W.btn("دانلود خروجی", { icon: "download", size: "sm", disabled: n > 500, title: n > 500 ? "حداکثر ۵۰۰ مورد" : "", onClick: exportSel }),
        W.btn("تست TCP", { icon: "wifi", size: "sm", disabled: n > 50, title: n > 50 ? "حداکثر ۵۰ مورد در هر بار" : "", onClick: benchSel }),
        W.btn("غیرفعال‌سازی", { icon: "close", size: "sm", onClick: () => statusSel_("disabled") }),
        W.btn("رد کردن", { icon: "trash", size: "sm", onClick: () => statusSel_("rejected") }),
        W.btn("لغو انتخاب", { kind: "ghost", size: "sm", onClick: () => table.clear() }));
    }
    async function exportSel() {
      try {
        const r = await CH.api("/admin/configs/export", { method: "POST", body: JSON.stringify({ config_ids: [...S.sel] }), raw: true });
        CH.download(await r.blob(), "confighunter-export.txt"); CH.ui.ok("خروجی " + fmt.int(S.sel.size) + " کانفیگ آماده شد");
      } catch (e) { CH.ui.err(e); }
    }
    async function pool(ids, worker, limit = 3) {
      let ok = 0, fail = 0, i = 0;
      await Promise.all(Array.from({ length: Math.min(limit, ids.length) }, async () => { while (i < ids.length) { const id = ids[i++]; try { await worker(id); ok++; } catch { fail++; } } }));
      return { ok, fail };
    }
    async function benchSel() {
      const ids = [...S.sel];
      if (!await CH.ui.confirm({ title: "تست TCP برای " + fmt.int(ids.length) + " کانفیگ", body: "برای هر کانفیگ یک تست سریع (Quick) در صف قرار می‌گیرد. فقط اتصال TCP سنجیده می‌شود و کانفیگی اجرا نمی‌شود.", ok: "ثبت در صف" })) return;
      const r = await pool(ids, id => CH.api("/admin/configs/" + id + "/benchmark", { method: "POST", body: JSON.stringify({ profile: "quick" }) }));
      CH.ui.toast(fmt.int(r.ok) + " تست در صف قرار گرفت" + (r.fail ? " · " + fmt.int(r.fail) + " ناموفق" : ""), r.fail ? "warn" : "ok");
    }
    async function statusSel_(status) {
      const ids = [...S.sel];
      if (!await CH.ui.confirm({ title: "تغییر وضعیت " + fmt.int(ids.length) + " کانفیگ", body: "وضعیت به «" + fmt.label("config", status) + "» تغییر می‌کند. نسخه‌های ذخیره‌شده حذف نمی‌شوند.", ok: "اعمال", danger: status !== "candidate" })) return;
      const r = await pool(ids, id => CH.api("/admin/configs/" + id, { method: "PATCH", body: JSON.stringify({ status }) }));
      CH.ui.toast(fmt.int(r.ok) + " کانفیگ به‌روزرسانی شد" + (r.fail ? " · " + fmt.int(r.fail) + " ناموفق" : ""), r.fail ? "warn" : "ok");
      table.clear(); load();
    }
    function rowMenu(anchor, r) {
      CH.ui.menu(anchor, [
        { label: "جزئیات و ویرایش", icon: "edit", onClick: () => detail(r, "info") },
        { label: "امتیاز و نتایج تست", icon: "chart", onClick: () => detail(r, "scores") },
        { label: "کپی URI آخرین نسخه", icon: "copy", onClick: () => copyLatest(r.id) },
        { label: "اجرای تست TCP (Quick)", icon: "wifi", onClick: () => runBench(r.id, "quick") },
        { label: "نسخه‌ها و دانلود", icon: "download", onClick: () => detail(r, "versions") },
        { label: "کپی شناسه", icon: "copy", onClick: () => CH.copy(r.id) }]);
    }
    async function copyLatest(id) {
      try {
        const response = await CH.api("/admin/configs/export", {
          method: "POST", body: JSON.stringify({ config_ids: [id] }), raw: true
        });
        const uri = (await response.text()).trim();
        if (!uri) throw new Error("محتوای کانفیگ خالی است.");
        await CH.copy(uri);
      } catch (e) { CH.ui.err(e); }
    }
    async function runBench(id, profile) {
      if (!await CH.ui.confirm({ title: "تأیید تست TCP", body: "فقط اتصال TCP سنجیده می‌شود؛ این کار پروکسی را اجرا یا عملکرد واقعی آن را تأیید نمی‌کند.", ok: "ثبت تست در صف" })) return;
      try { const q = await CH.api("/admin/configs/" + id + "/benchmark", { method: "POST", body: JSON.stringify({ profile }) }); CH.ui.ok(q.status === "already_queued" ? "این تست از قبل در صف است" : "تست در صف قرار گرفت"); } catch (e) { CH.ui.err(e); }
    }

    async function load() {
      try {
        const page = await CH.api("/admin/configs" + CH.qs({ limit: S.limit, offset: S.offset, protocol: S.protocol, status: S.status, visibility: S.visibility }));
        S.items = page.items; S.total = page.total;
        S.ins = S.items.length ? (await CH.api("/admin/configs/insights?ids=" + S.items.map(i => i.id).join(","))).items : {};
        draw();
        await loadOverview();
        clearTimeout(S.timer);
        if (Object.values(S.ins).some(i => i.benchmark_state)) S.timer = setTimeout(() => { if (CH.currentView() === "configs" && !CH.$("#overlays").children.length) load(); }, 5000);
      } catch (e) { CH.ui.err(e); }
    }
    function draw() {
      const q = S.q.toLowerCase();
      table.setRows(q ? S.items.filter(r => (label(r) + " " + r.id + " " + (r.tags || []).join(" ")).toLowerCase().includes(q)) : S.items);
      CH.clear(pager).append(W.pager({ total: S.total, limit: S.limit, offset: S.offset, onPage: o => { S.offset = o; table.clear(); load(); } }));
    }
    async function loadOverview() {
      try {
        const o = await CH.api("/admin/overview");
        S.ov = o;
        const queued = o.jobs.by_status.queued || 0, running = o.jobs.by_status.running || 0;
        CH.clear(banner);
        if (CH.queueStalled(o)) banner.append(h("p", { class: "note note-warn" }, CH.icon("warn", 16), "تست‌ها در صف مانده‌اند و چیزی تمام نمی‌شود. سرویس worker باید اجرا باشد: docker compose ps و docker compose logs worker."));
        else if (queued || running) banner.append(h("p", { class: "note" }, CH.icon("info", 16), "تست در حال انجام است: " + fmt.int(running) + " در حال اجرا و " + fmt.int(queued) + " در صف. این صفحه خودکار به‌روز می‌شود."));
        return o;
      } catch { return null; }
    }
    async function loadProtocols() {
      try {
        const o = S.ov || await CH.api("/admin/overview");
        const cur = protocolSel.value;
        CH.clear(protocolSel).append(...[["", "همه‌ی پروتکل‌ها"]].concat(Object.entries(o.configs.by_protocol).map(([k, v]) => [k, k + " (" + fmt.int(v) + ")"])).map(([v, l]) => h("option", { value: v, selected: v === cur }, l)));
      } catch { /* filter list is optional */ }
    }

    function detail(r, tab) {
      let cur = r;
      const body = h("div"), tabsHost = h("div");
      const d = CH.ui.drawer({ title: label(r), subtitle: r.id, wide: true, content: h("div", { class: "stack-gap" }, tabsHost, body) });
      let seq = 0, active = tab; // a slow tab must never overwrite the tab the user switched to
      const show = t => { active = t; seq++; CH.clear(body); ({ info: infoTab, scores: scoresTab, versions: versionsTab })[t](); };
      CH.clear(tabsHost).append(W.tabs([["info", "اطلاعات"], ["scores", "امتیاز و تست"], ["versions", "نسخه‌ها"]], tab, show));
      show(tab);

      function infoTab() {
        const name = W.input({ value: cur.display_name || "", maxlength: 120, placeholder: "نام نمایشی" });
        const notes = h("textarea", { class: "textarea", rows: 3, maxlength: 2000, placeholder: "یادداشت خصوصی" }, cur.notes || "");
        const tags = W.input({ value: (cur.tags || []).join("، "), placeholder: "برچسب‌ها با ویرایش جدا شوند" });
        const vis = W.select(VIS, cur.visibility);
        const managed = MANAGED.some(([v]) => v === cur.status);
        const status = W.select(managed ? MANAGED : [[cur.status, fmt.label("config", cur.status) + " (مدیریت سیستمی)"]].concat(MANAGED), cur.status);
        const save = W.btn("ذخیره", { kind: "primary", icon: "check", onClick: () => W.busy(save, async () => {
          const patch = { display_name: name.value, notes: notes.value, tags: tagsOf(tags.value), visibility: vis.value };
          if (status.value !== cur.status) patch.status = status.value;
          try { cur = await CH.api("/admin/configs/" + cur.id, { method: "PATCH", body: JSON.stringify(patch) }); d.setTitle(label(cur)); CH.ui.ok("ذخیره شد"); load(); } catch (e) { CH.ui.err(e); } }) });
        body.append(h("div", { class: "stack-gap" },
          W.kv([["پروتکل", cur.protocol], ["وضعیت", W.status("config", cur.status)], ["اولین مشاهده", fmt.dt(cur.first_seen_at)], ["آخرین مشاهده", fmt.dt(cur.last_seen_at)], ["اثر انگشت", W.mono(cur.fingerprint)]]),
          h("p", { class: "note" }, CH.icon("shield", 16), "وضعیت «تأییدشده» فقط توسط خود سامانه تعیین می‌شود و دستی قابل تغییر نیست. محتوای کانفیگ در این پنل نمایش داده نمی‌شود."),
          W.btn("کپی URI آخرین نسخه", { icon: "copy", kind: "secondary", onClick: () => copyLatest(cur.id) }),
          h("form", { class: "form-stack", onsubmit: e => e.preventDefault() }, W.field("نام نمایشی", name), W.field("یادداشت", notes), W.field("برچسب‌ها", tags), h("div", { class: "form-row" }, W.field("نمایش", vis), W.field("وضعیت", status)), save)));
      }
      async function scoresTab() {
        const mine = seq;
        body.append(W.skeleton(4));
        try {
          const [ins, runs] = await Promise.all([CH.api("/admin/configs/insights?ids=" + r.id), CH.api("/admin/configs/" + r.id + "/benchmarks")]);
          if (mine !== seq) return;
          const regions = (ins.items[r.id] || {}).regions || [];
          const profile = W.select([["quick", "Quick"], ["standard", "Standard"], ["deep", "Deep"]], "quick", { "aria-label": "پروفایل تست" });
          const tcp = W.btn("اجرای تست TCP", { icon: "wifi", kind: "primary", onClick: () => W.busy(tcp, async () => { await runBench(r.id, profile.value); scoresTabReload(); }) });
          const iso = W.btn("Benchmark ایزوله", { icon: "shield", onClick: () => W.busy(iso, async () => { if (!await CH.ui.confirm({ title: "تأیید Benchmark ایزوله", body: "درخواست اجرای ایزوله برای همین کانفیگ ثبت شود؟ اجرای واقعی فقط در صورت فعال بودن کنترل‌های Runner و Egress انجام می‌شود.", ok: "تأیید درخواست" })) return; try { const q = await CH.api("/admin/configs/" + r.id + "/benchmark-isolated", { method: "POST" }); CH.ui.ok("درخواست ثبت شد: " + q.status); scoresTabReload(); } catch (e) { CH.ui.err(e); } }) });
          const runTable = W.table({ rowKey: "id", columns: [
            { key: "t", label: "زمان", render: x => fmt.dt(x.started_at || x.finished_at) === "—" ? "در صف" : fmt.dt(x.started_at || x.finished_at) },
            { key: "p", label: "پروفایل", render: x => x.profile }, { key: "rg", label: "منطقه", render: x => x.region },
            { key: "s", label: "وضعیت", render: x => W.status("run", x.status) },
            { key: "l", label: "تأخیر", cls: "col-num", render: x => fmt.ms(x.latency_ms) }, { key: "j", label: "نوسان", cls: "col-num", render: x => fmt.ms(x.jitter_ms) },
            { key: "o", label: "موفق/نمونه", cls: "col-num", render: x => x.sample_count != null ? fmt.int(x.success_count) + "/" + fmt.int(x.sample_count) : "—" },
            { key: "e", label: "خطا", render: x => (x.error_code || x.run_error_code) ? W.mono(x.error_code || x.run_error_code) : "—" }],
            rows: runs.items, empty: W.empty({ icon: "wifi", title: "هنوز نتیجه‌ای ثبت نشده", hint: "یک تست TCP اجرا کنید." }) });
          CH.clear(body).append(h("div", { class: "stack-gap" },
            h("div", { class: "toolbar" }, W.field("پروفایل", profile), tcp, iso),
            regions.length ? h("div", { class: "grid-2" }, regions.map(g => W.card({ title: "منطقه: " + g.region, subtitle: fmt.label("score", g.status) + " · " + fmt.int(g.observations) + " مشاهده",
              body: h("div", { class: "stack-gap" }, W.score(g.score, g.confidence), W.componentBars(g.components, COMP), g.components && g.components.median_latency_ms != null && g.components.latency_available ? h("p", { class: "muted" }, "میانه‌ی تأخیر: " + fmt.ms(g.components.median_latency_ms)) : null) }))) : W.empty({ icon: "chart", title: "هنوز امتیازی محاسبه نشده", hint: "هر کانفیگ دست‌کم به ۳ نتیجه‌ی تست نیاز دارد." }),
            h("p", { class: "note" }, CH.icon("info", 16), "امتیاز فعلی فقط بر اساس اتصال TCP است و نشان نمی‌دهد پروکسی واقعاً کار می‌کند."),
            W.card({ title: "سابقه‌ی تست‌ها", body: runTable.el })));
        } catch (e) { if (mine === seq) CH.clear(body).append(W.empty({ icon: "warn", title: "بارگذاری ممکن نشد", hint: e.message })); }
      }
      function scoresTabReload() { if (active !== "scores") return; CH.clear(body); scoresTab(); }
      async function versionsTab() {
        const mine = seq;
        body.append(W.skeleton(3));
        try {
          const v = await CH.api("/admin/configs/" + r.id + "/versions"), list = Array.isArray(v) ? v : v.items || [];
          if (mine !== seq) return;
          CH.clear(body).append(list.length ? h("ul", { class: "plain-list" }, list.map(x => h("li", { class: "row-between" },
            h("div", null, h("b", null, fmt.dt(x.created_at)), h("span", { class: "muted mono-sm" }, " " + fmt.short(x.version_hash, 12))),
            W.btn("دانلود", { icon: "download", size: "sm", onClick: async () => { try { const resp = await CH.api("/admin/configs/" + r.id + "/versions/" + x.id + "/download", { raw: true }); CH.download(await resp.blob(), "confighunter-" + r.id.slice(0, 8) + "-" + x.id.slice(0, 8) + ".txt"); CH.ui.ok("نسخه دانلود شد"); } catch (e) { CH.ui.err(e); } } })))) :
            W.empty({ icon: "layers", title: "نسخه‌ای ثبت نشده" }));
        } catch (e) { if (mine === seq) CH.clear(body).append(W.empty({ icon: "warn", title: "بارگذاری ممکن نشد", hint: e.message })); }
      }
    }

    function importDrawer() {
      let preview = null, snap = "";
      const urlWarn = h("div"), text = h("textarea", { class: "textarea", rows: 9, dir: "ltr", spellcheck: "false", placeholder: "vless://…\nvmess://…\nیا محتوای Subscription", oninput: () => checkUrls() });
      const report = h("div"), importBtn = W.btn("تأیید ورود خصوصی", { kind: "primary", icon: "check", disabled: true });
      const previewBtn = W.btn("بررسی و پیش‌نمایش", { icon: "search", onClick: () => W.busy(previewBtn, async () => {
        try {
          snap = text.value; preview = await CH.api("/admin/configs/import/preview", { method: "POST", body: JSON.stringify({ content: text.value }) });
          CH.clear(report).append(h("div", { class: "kpi-row" }, ...[["خط‌ها", preview.total_lines, "neutral"], ["پذیرفته", preview.accepted, "ok"], ["جدید", preview.new, "ok"], ["موجود", preview.existing, "neutral"], ["تکراری", preview.duplicates, "warn"], ["رد‌شده", preview.rejected, "bad"]].map(([l, v, t]) => h("div", { class: "mini mini-" + t }, h("span", null, l), h("b", null, fmt.int(v))))));
          importBtn.disabled = !(preview.accepted > 0);
        } catch (e) { preview = null; importBtn.disabled = true; CH.ui.err(e); } }) });
      importBtn.onclick = () => W.busy(importBtn, async () => {
        if (!preview || snap !== text.value) { CH.ui.toast("متن پس از پیش‌نمایش تغییر کرده؛ دوباره بررسی کنید.", "warn"); importBtn.disabled = true; return; }
        try { const r = await CH.api("/admin/configs/import", { method: "POST", body: JSON.stringify({ content: text.value }) }); const n = r.imported != null ? r.imported : r.accepted; CH.ui.ok(fmt.int(n) + " کانفیگ به‌صورت خصوصی ثبت شد"); d.close(); await load(); } catch (e) { CH.ui.err(e); } });
      function checkUrls() {
        const lines = text.value.split(/\r?\n/).map(x => x.trim()).filter(Boolean);
        CH.clear(urlWarn);
        if (lines.length && lines.every(x => /^https?:\/\//i.test(x))) {
          urlWarn.append(h("div", { class: "note note-warn" }, CH.icon("warn", 16), h("div", null, h("b", null, "این‌ها لینک هستند، نه متن کانفیگ."),
            h("p", null, "لینک Subscription باید به‌عنوان «منبع» اضافه شود تا سامانه خودش آن را دریافت و کانفیگ‌ها را استخراج کند."),
            W.btn("افزودن این لینک‌ها به‌عنوان منبع", { icon: "globe", kind: "primary", size: "sm", onClick: () => { const t = text.value; d.close(); CH.nav("sources", { batch: t }); } }))));
        }
      }
      const d = CH.ui.drawer({ title: "ورود کانفیگ یا Subscription", subtitle: "ابتدا فقط تحلیل می‌شود؛ تا تأیید نهایی چیزی ذخیره نمی‌شود", wide: true,
        content: h("div", { class: "form-stack" }, W.field("متن کانفیگ‌ها یا محتوای Subscription", text, "هر کانفیگ در یک خط (vless:// ، vmess:// ، trojan:// ، ss://) یا کل محتوای Subscription. اگر فقط لینک Subscription داری، آن را از «منابع» اضافه کن."), urlWarn, h("div", { class: "btn-row" }, previewBtn, importBtn), report) });
    }
    function exportCsv() {
      const cols = [{ label: "id", csv: r => r.id }, { label: "name", csv: r => r.display_name }, { label: "protocol", csv: r => r.protocol }, { label: "status", csv: r => r.status },
        { label: "visibility", csv: r => r.visibility }, { label: "score", csv: r => { const g = bestRegion(S.ins[r.id]); return g && g.score; } }, { label: "region", csv: r => { const g = bestRegion(S.ins[r.id]); return g && g.region; } },
        { label: "latency_ms", csv: r => lat(bestRegion(S.ins[r.id])) }, { label: "sources", csv: r => (S.ins[r.id] || {}).source_count }];
      CH.download(new Blob([CH.csv(cols, S.items)], { type: "text/csv;charset=utf-8" }), "confighunter-configs.csv");
    }

    const search = W.search("جست‌وجو در نام، برچسب یا شناسه…", v => { S.q = v; draw(); });
    el.append(h("div", { class: "view-stack" },
      h("div", { class: "view-head" }, h("div", null, h("h2", null, "کانفیگ‌ها"), h("p", { class: "muted" }, "ورود، نسخه‌بندی، تست و امتیاز کانفیگ‌ها — محتوای کانفیگ هرگز نمایش داده نمی‌شود")),
        h("div", { class: "view-actions" }, W.badge("اجرای کانفیگ غیرفعال", "neutral"), W.btn("CSV فهرست", { icon: "download", onClick: exportCsv }), W.btn("ورود کانفیگ", { icon: "plus", kind: "primary", onClick: importDrawer }))),
      banner, h("div", { class: "toolbar" }, search, protocolSel, statusSel, visSel, W.btn("", { icon: "refresh", kind: "ghost", title: "بارگذاری دوباره", onClick: load })),
      bulk, W.card({ body: table.el }), pager));
    this.search = search.querySelector("input");
    this.refresh = async () => {
      const p = CH.takeParams("configs");
      if (p.status) { S.status = p.status; statusSel.value = p.status; }
      if (p.import) setTimeout(importDrawer, 0);
      await Promise.all([loadProtocols(), load()]);
    };
  } });
})();
