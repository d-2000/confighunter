(() => {
"use strict";
const { h, fmt, w: W } = CH;
const JOB_TYPES = [["", "همه‌ی انواع"], ["collect_source", "دریافت منبع"], ["benchmark_tcp", "تست TCP"], ["benchmark_isolated", "Benchmark ایزوله"], ["probe_tcp", "تست پروب"]];
const JOB_TYPE_LABEL = Object.fromEntries(JOB_TYPES.filter(x => x[0]));
const ms = (a, b) => { const x = a && b ? new Date(b) - new Date(a) : null; return x != null && x >= 0 ? x : null; };

/* ---------------- jobs ---------------- */
CH.register({ id: "jobs", title: "صف کارها", icon: "list", group: "عملیات", keys: "j",
  mount(el) {
    const S = { status: "", type: "", offset: 0, limit: 50 };
    const pager = h("div");
    const table = W.table({ columns: [
      { key: "t", label: "نوع", sort: r => r.job_type, render: r => h("b", null, JOB_TYPE_LABEL[r.job_type] || r.job_type) },
      { key: "s", label: "وضعیت", sort: r => r.status, render: r => W.status("job", r.status) },
      { key: "a", label: "تلاش", cls: "col-num", sort: r => r.attempts, render: r => fmt.int(r.attempts) + " / " + fmt.int(r.max_attempts) },
      { key: "e", label: "کد خطا", render: r => r.last_error_code ? W.mono(r.last_error_code) : "—" },
      { key: "c", label: "ایجاد", sort: r => r.created_at, render: r => h("span", { title: fmt.dt(r.created_at) }, fmt.rel(r.created_at)) },
      { key: "d", label: "مدت اجرا", cls: "col-num", sort: r => ms(r.started_at, r.completed_at), render: r => fmt.dur(ms(r.started_at, r.completed_at)) },
      { key: "i", label: "شناسه", render: r => W.idChip(r.id) }],
      empty: W.empty({ icon: "list", title: "کاری با این فیلتر وجود ندارد" }) });
    const statusSel = W.select([["", "همه‌ی وضعیت‌ها"], ["queued", "در صف"], ["running", "در حال اجرا"], ["succeeded", "موفق"], ["failed", "ناموفق"]], "", { "aria-label": "وضعیت", onchange: e => { S.status = e.target.value; S.offset = 0; load(); } });
    const typeSel = W.select(JOB_TYPES, "", { "aria-label": "نوع", onchange: e => { S.type = e.target.value; S.offset = 0; load(); } });
    async function load() {
      try {
        const r = await CH.api("/admin/jobs" + CH.qs({ limit: S.limit, offset: S.offset, status: S.status, type: S.type }));
        table.setRows(r.items);
        CH.clear(pager).append(W.pager({ total: r.total, limit: S.limit, offset: S.offset, onPage: o => { S.offset = o; load(); } }));
      } catch (e) { CH.ui.err(e); }
    }
    el.append(h("div", { class: "view-stack" },
      h("div", { class: "view-head" }, h("div", null, h("h2", null, "صف کارها"), h("p", { class: "muted" }, "وضعیت پردازش دریافت منابع و تست‌ها؛ با «به‌روزرسانی خودکار» زنده می‌ماند"))),
      h("div", { class: "toolbar" }, statusSel, typeSel, W.btn("", { icon: "refresh", kind: "ghost", title: "بارگذاری دوباره", onClick: load })),
      W.card({ body: table.el }), pager));
    this.refresh = async () => { const p = CH.takeParams("jobs"); if (p.status) { S.status = p.status; statusSel.value = p.status; S.offset = 0; } await load(); };
  } });

/* ---------------- activity (audit log) ---------------- */
CH.register({ id: "activity", title: "فعالیت‌ها", icon: "pulse", group: "عملیات", keys: "a",
  mount(el) {
    const S = { actor: "", offset: 0, limit: 30 };
    const feed = h("div"), pager = h("div");
    const actor = W.select([["", "همه‌ی عاملان"], ["scheduler", "زمان‌بند"]], "", { "aria-label": "عامل", onchange: e => { S.actor = e.target.value; S.offset = 0; load(); } });
    const meta = m => { const k = Object.keys(m || {}); return k.length ? k.map(x => x + ": " + (typeof m[x] === "object" ? JSON.stringify(m[x]) : m[x])).join("  ·  ") : ""; };
    async function load() {
      try {
        const r = await CH.api("/admin/audit" + CH.qs({ limit: S.limit, offset: S.offset, actor: S.actor }));
        CH.clear(feed).append(r.items.length ? h("ul", { class: "timeline timeline-lg" }, r.items.map(e => h("li", null, h("i", { class: "tl-dot" }),
          h("div", { class: "tl-body" }, h("div", { class: "row-between" }, h("b", null, CH.actionLabel(e.action)), h("span", { class: "muted", title: fmt.dt(e.created_at) }, fmt.rel(e.created_at))),
            h("span", { class: "muted" }, "توسط " + (e.actor === "scheduler" ? "زمان‌بند" : e.actor)), meta(e.metadata) ? h("code", { class: "mono-sm tl-meta" }, meta(e.metadata)) : null)))) :
          W.empty({ icon: "clock", title: "فعالیتی ثبت نشده" }));
        CH.clear(pager).append(h("div", { class: "pager" }, h("span", { class: "muted" }, fmt.int(r.items.length) + " رویداد"),
          h("div", { class: "pager-btns" }, h("button", { class: "btn btn-ghost btn-sm", disabled: S.offset <= 0, onclick: () => { S.offset = Math.max(0, S.offset - S.limit); load(); } }, CH.icon("right", 16), "جدیدتر"),
            h("button", { class: "btn btn-ghost btn-sm", disabled: r.items.length < S.limit, onclick: () => { S.offset += S.limit; load(); } }, "قدیمی‌تر", CH.icon("left", 16)))));
      } catch (e) { CH.ui.err(e); }
    }
    el.append(h("div", { class: "view-stack" }, h("div", { class: "view-head" }, h("div", null, h("h2", null, "فعالیت‌ها"), h("p", { class: "muted" }, "ثبت ممیزی عملیات مدیریتی و زمان‌بند؛ محتوای حساس ذخیره نمی‌شود"))),
      h("div", { class: "toolbar" }, actor, W.btn("", { icon: "refresh", kind: "ghost", title: "بارگذاری دوباره", onClick: load })), W.card({ body: feed }), pager));
    this.refresh = load;
  } });

/* ---------------- probes ---------------- */
CH.register({ id: "probes", title: "پروب‌ها", icon: "wifi", group: "عملیات", keys: "p",
  mount(el) {
    const host = h("div");
    async function load() {
      try {
        const r = await CH.api("/admin/probes");
        const table = W.table({ columns: [
          { key: "n", label: "پروب", sort: x => x.name, render: x => h("div", { class: "cell-main" }, h("b", null, x.name), h("span", { class: "muted mono-sm" }, x.id)) },
          { key: "r", label: "منطقه", sort: x => x.region, render: x => h("span", { class: "chip" }, x.region) },
          { key: "p", label: "ارائه‌دهنده", render: x => x.provider || "—" }, { key: "a", label: "ASN", render: x => x.asn || "—" },
          { key: "s", label: "وضعیت", sort: x => x.status, render: x => W.status("probe", x.status) },
          { key: "l", label: "آخرین ارتباط", sort: x => x.last_seen_at || "", render: x => x.last_seen_at ? fmt.rel(x.last_seen_at) : h("span", { class: "muted" }, "هنوز متصل نشده") },
          { key: "act", label: "", cls: "col-act", render: x => x.status === "disabled" || x.status === "revoked" ? "" : W.btn("ابطال", { icon: "trash", size: "sm", kind: "danger-ghost", onClick: async () => {
            if (!await CH.ui.confirm({ title: "ابطال پروب «" + x.name + "»", body: "توکن این پروب بی‌اعتبار می‌شود و دیگر نمی‌تواند کار بگیرد. این کار قابل بازگشت نیست.", ok: "ابطال", danger: true })) return;
            try { await CH.api("/admin/probes/" + x.id, { method: "DELETE" }); CH.ui.ok("پروب ابطال شد"); load(); } catch (e) { CH.ui.err(e); } } }) }],
          rows: r.items, empty: W.empty({ icon: "wifi", title: "هنوز پروبی ساخته نشده", hint: "برای تست از داخل ایران، یک پروب روی سرور ایرانی بسازید.", action: W.btn("ساخت پروب", { icon: "plus", kind: "primary", onClick: create }) }) });
        CH.clear(host).append(W.card({ body: table.el }));
      } catch (e) { CH.ui.err(e); }
    }
    function create() {
      const name = W.input({ required: true, maxlength: 80, placeholder: "مثلاً iran-tehran-1" });
      const region = W.select([["iran-vps", "ایران (iran-vps)"], ["external", "خارج (external)"]], "iran-vps");
      const provider = W.input({ placeholder: "اختیاری" }), asn = W.input({ placeholder: "اختیاری، مثلاً AS12345", dir: "ltr" });
      const submit = W.btn("ساخت پروب", { kind: "primary", icon: "plus" });
      const form = h("form", { class: "form-stack", onsubmit: async e => { e.preventDefault(); await W.busy(submit, async () => {
        try {
          const r = await CH.api("/admin/probes", { method: "POST", body: JSON.stringify({ name: name.value.trim(), region: region.value, provider: provider.value.trim(), asn: asn.value.trim() }) });
          CH.clear(d.body).append(h("div", { class: "stack-gap" }, h("p", { class: "note note-warn" }, CH.icon("warn", 16), "این توکن فقط همین یک بار نمایش داده می‌شود. همین حالا در محل امن ذخیره کنید."),
            W.kv([["نام", r.name], ["منطقه", r.region], ["شناسه", W.mono(r.id)]]), h("div", { class: "copy-field" }, h("code", { class: "mono token" }, r.token), W.btn("کپی", { icon: "copy", onClick: () => CH.copy(r.token) })),
            W.btn("بستن", { kind: "primary", onClick: () => { d.close(); load(); } })));
        } catch (err) { CH.ui.err(err); } }); } }, W.field("نام پروب", name), W.field("منطقه", region, "امتیاز «ایران» فقط از پروب‌هایی با منطقه‌ی iran-vps ساخته می‌شود."), W.field("ارائه‌دهنده", provider), W.field("ASN", asn), submit);
      const d = CH.ui.drawer({ title: "ساخت پروب جدید", subtitle: "توکن پروب پس از ساخت فقط یک بار نمایش داده می‌شود", content: form });
      name.focus();
    }
    el.append(h("div", { class: "view-stack" }, h("div", { class: "view-head" }, h("div", null, h("h2", null, "پروب‌ها"), h("p", { class: "muted" }, "نقاط تست از مناطق مختلف؛ ارتباط پروب‌ها با توکن اختصاصی و بدون اجرای کانفیگ ناشناس است")),
      h("div", { class: "view-actions" }, W.btn("ساخت پروب", { icon: "plus", kind: "primary", onClick: create }))), host));
    this.refresh = load;
  } });

/* ---------------- telegram ---------------- */
CH.register({ id: "telegram", title: "تلگرام", icon: "send", group: "عملیات", keys: "t",
  mount(el) {
    const host = h("div");
    async function load() {
      try {
        const r = await CH.api("/admin/telegram/channels");
        const table = W.table({ rowKey: "chat_id", columns: [
          { key: "t", label: "کانال", sort: x => x.title || x.username, render: x => h("div", { class: "cell-main" }, h("b", null, x.title || x.username), h("span", { class: "muted mono-sm" }, x.username)) },
          { key: "c", label: "Chat ID", render: x => W.mono(String(x.chat_id)) },
          { key: "e", label: "وضعیت", sort: x => x.enabled ? 1 : 0, render: x => W.badge(x.enabled ? "فعال" : "غیرفعال", x.enabled ? "ok" : "neutral") },
          { key: "a", label: "", cls: "col-act", render: x => W.btn(x.enabled ? "غیرفعال‌سازی" : "فعال‌سازی", { size: "sm", icon: x.enabled ? "pause" : "play", onClick: async () => {
            try { await CH.api("/admin/telegram/channels/" + encodeURIComponent(x.chat_id), { method: "PATCH", body: JSON.stringify({ enabled: !x.enabled }) }); CH.ui.ok("وضعیت کانال تغییر کرد"); load(); } catch (e) { CH.ui.err(e); } } }) }],
          rows: r.items, empty: W.empty({ icon: "send", title: "کانالی ثبت نشده", hint: "فقط کانال‌های مجاز برای دریافت داده ثبت می‌شوند.", action: W.btn("افزودن کانال", { icon: "plus", kind: "primary", onClick: add }) }) });
        CH.clear(host).append(W.card({ body: table.el }));
      } catch (e) { CH.ui.err(e); }
    }
    function add() {
      const chat = W.input({ required: true, inputmode: "numeric", dir: "ltr", placeholder: "-1001234567890" }), user = W.input({ required: true, placeholder: "@channel", dir: "ltr" }), title = W.input({ placeholder: "اختیاری" });
      const submit = W.btn("افزودن کانال", { kind: "primary", icon: "plus" });
      const d = CH.ui.drawer({ title: "افزودن کانال تلگرام", subtitle: "کانال برای دریافت پست‌ها از طریق وب‌هوک مجاز می‌شود", content: h("form", { class: "form-stack", onsubmit: async e => { e.preventDefault(); await W.busy(submit, async () => {
        try { await CH.api("/admin/telegram/channels", { method: "POST", body: JSON.stringify({ chat_id: Number(chat.value), username: user.value.trim(), title: title.value.trim() }) }); CH.ui.ok("کانال ثبت شد"); d.close(); load(); } catch (err) { CH.ui.err(err); } }); } },
        W.field("Chat ID", chat), W.field("Username", user), W.field("عنوان", title), submit) });
      chat.focus();
    }
    el.append(h("div", { class: "view-stack" }, h("div", { class: "view-head" }, h("div", null, h("h2", null, "کانال‌های تلگرام"), h("p", { class: "muted" }, "ثبت و مدیریت کانال‌های مجاز برای دریافت داده")),
      h("div", { class: "view-actions" }, W.btn("افزودن کانال", { icon: "plus", kind: "primary", onClick: add }))), host));
    this.refresh = load;
  } });
})();
