(() => {
"use strict";
const { h, fmt, w: W, icon } = CH;
const ACTIONS = {
  "source.created": "ثبت منبع", "source.updated": "ویرایش منبع", "source.status.changed": "تغییر وضعیت منبع", "source.refresh.requested": "درخواست دریافت منبع",
  "source.batch.registered": "ثبت گروهی منابع", "config.metadata.updated": "ویرایش کانفیگ", "config.imported": "ورود کانفیگ", "config.exported": "خروجی کانفیگ",
  "benchmark.requested": "درخواست تست TCP", "scoring.recalculated": "بازمحاسبه امتیاز", "probe.created": "ساخت پروب", "probe.revoked": "ابطال پروب",
  "benchmark.isolated_requested": "درخواست Benchmark ایزوله", "config.version.downloaded": "دانلود نسخه‌ی کانفیگ", "probe.benchmark.queued": "تست از طریق پروب",
  "telegram.channel.added": "ثبت کانال تلگرام", "telegram.channel.status_changed": "تغییر وضعیت کانال تلگرام"
};
CH.actionLabel = a => ACTIONS[a] || a;

function insights(o) {
  const out = [], s = o.sources, c = o.configs, j = o.jobs, b = o.benchmarks;
  const sc = (c.scores && c.scores.scored) || 0;
  if (!s.total) out.push({ tone: "info", icon: "globe", title: "هنوز منبعی ثبت نشده", text: "برای شروع، یک منبع (وب یا GitHub) اضافه کنید یا چند منبع را گروهی وارد کنید.", action: ["افزودن منبع", () => CH.nav("sources", { add: 1 })] });
  else if (!(s.by_status.active || 0)) out.push({ tone: "warn", icon: "play", title: "هیچ منبع فعالی وجود ندارد", text: "منبع‌ها تا اولین دریافت موفق «در انتظار» می‌مانند. یک بار دستی «دریافت اکنون» بزنید؛ بعد از آن زمان‌بند خودش ادامه می‌دهد.", action: ["رفتن به منابع", () => CH.nav("sources")] });
  if (!c.total && s.total) out.push({ tone: "info", icon: "layers", title: "کانفیگی ثبت نشده", text: "هنوز کانفیگی از منابع دریافت نشده است. وضعیت صف کارها را بررسی کنید.", action: ["صف کارها", () => CH.nav("jobs")] });
  if (CH.queueStalled(o)) out.push({ tone: "warn", icon: "warn", title: "کارهای صف پردازش نمی‌شوند", text: fmt.int(j.by_status.queued) + " کار بیش از ۳ دقیقه در صف مانده و کار تازه‌ای تمام نشده است. سرویس worker باید در حال اجرا باشد (docker compose ps و docker compose logs worker).", action: ["صف کارها", () => CH.nav("jobs", { status: "queued" })] });
  if (b.untested_configs > 0) out.push({ tone: "info", icon: "wifi", title: fmt.int(b.untested_configs) + " کانفیگ هنوز تست نشده", text: "با یک کلیک برای همه‌ی آن‌ها تست سریع TCP در صف قرار می‌گیرد. نتیجه‌ها در صفحه‌ی کانفیگ‌ها و امتیازها دیده می‌شود.", action: ["شروع تست", () => CH.runPending()] });
  if (j.failed_24h > 0) out.push({ tone: "warn", icon: "warn", title: fmt.int(j.failed_24h) + " کار در ۲۴ ساعت گذشته ناموفق بوده", text: "کد خطای هر کار در صف کارها دیده می‌شود.", action: ["مشاهده کارهای ناموفق", () => CH.nav("jobs", { status: "failed" })] });
  if (c.total && !b.tcp_results_24h && !b.untested_configs) out.push({ tone: "info", icon: "bolt", title: "در ۲۴ ساعت گذشته تستی انجام نشده", text: "زمان‌بند را با SCHEDULER_ENABLED=true روی worker روشن کنید یا از صفحه‌ی کانفیگ‌ها تست دستی بگیرید.", action: ["کانفیگ‌ها", () => CH.nav("configs")] });
  if (c.total && !o.scheduler.last_activity_at) out.push({ tone: "neutral", icon: "clock", title: "فعالیتی از زمان‌بند ثبت نشده", text: "اگر زمان‌بند خاموش است، دریافت منابع و تست کانفیگ‌ها فقط دستی انجام می‌شود." });
  if (b.tcp_success_rate_24h != null && b.tcp_success_rate_24h < 30 && b.tcp_results_24h >= 10) out.push({ tone: "warn", icon: "wifi", title: "نرخ موفقیت TCP پایین است (" + fmt.pct(b.tcp_success_rate_24h) + ")", text: "ممکن است اتصال از شبکه‌ی سرور فیلتر شود. برای نتیجه‌ی معتبر ایران از یک پروب داخل کشور استفاده کنید.", action: ["پروب‌ها", () => CH.nav("probes")] });
  if (b.tcp_results_24h && !sc) out.push({ tone: "info", icon: "chart", title: "امتیازی محاسبه نشده", text: "هر کانفیگ حداقل به ۳ نتیجه‌ی تست نیاز دارد. بعد از چند دور تست، امتیازها را بازمحاسبه کنید.", action: ["بازمحاسبه", CH.recalc] });
  const q = (o.jobs.queued_by_queue || {}).benchmark || 0;
  if (q > 150) out.push({ tone: "info", icon: "list", title: fmt.int(q) + " تست در صف مانده", text: "صف تست‌ها شلوغ است؛ زمان‌بند تا خالی شدن آن تست جدید اضافه نمی‌کند." });
  if (!out.length) out.push({ tone: "ok", icon: "check", title: "همه‌چیز عادی است", text: "هشدار فعالی وجود ندارد." });
  return out;
}
CH.runPending = async (limit = 200) => {
  try {
    const r = await CH.api("/admin/benchmarks/run-pending", { method: "POST", body: JSON.stringify({ limit }) });
    if (!r.queued) CH.ui.toast(r.considered ? "این تست‌ها از قبل در صف هستند." : "کانفیگ تست‌نشده‌ای باقی نمانده است.", "info");
    else CH.ui.ok(fmt.int(r.queued) + " تست در صف قرار گرفت" + (r.remaining_untested > 0 ? " · " + fmt.int(r.remaining_untested) + " کانفیگ دیگر باقی است؛ دوباره بزنید" : ""));
    CH.refreshCurrent && CH.refreshCurrent();
    return r;
  } catch (e) { CH.ui.err(e); }
};
/* Jobs are waiting but nothing has finished for a while: the worker is probably not running. */
CH.queueStalled = o => {
  const j = o.jobs, queued = (j.by_status && j.by_status.queued) || 0;
  if (!queued || !j.oldest_queued_at) return false;
  const age = Date.now() - new Date(j.oldest_queued_at).getTime(), idle = j.last_completed_at ? Date.now() - new Date(j.last_completed_at).getTime() : Infinity;
  return age > 3 * 60 * 1000 && idle > 3 * 60 * 1000;
};
CH.recalc = async () => {
  if (!await CH.ui.confirm({ title: "بازمحاسبه‌ی امتیازها", body: "امتیاز همه‌ی منابع و کانفیگ‌ها با داده‌های فعلی دوباره محاسبه می‌شود. این کار فقط خواندن و نوشتن امتیاز است و چیزی اجرا نمی‌کند.", ok: "بازمحاسبه" })) return;
  try { await CH.api("/admin/scoring/recalculate", { method: "POST", body: null }); CH.ui.ok("امتیازها بازمحاسبه شدند"); CH.refreshCurrent && CH.refreshCurrent(); } catch (e) { CH.ui.err(e); }
};

CH.register({ id: "overview", title: "نمای کلی", icon: "home", group: "فضای کاری", keys: "o",
  mount(host) {
    const root = h("div", { class: "view-stack" });
    host.append(root);
    let first = true;
    this.refresh = async () => {
      if (first) CH.clear(root).append(W.skeleton(6));
      try {
        const [o, a] = await Promise.all([CH.api("/admin/overview"), CH.api("/admin/audit?limit=8")]);
        first = false;
        const st = o.sources.by_status, cs = o.configs.by_status;
        const sched = o.scheduler.last_activity_at;
        const kpis = h("div", { class: "kpi-grid" },
          W.kpi({ label: "منابع فعال", value: fmt.int(st.active || 0), sub: "از " + fmt.int(o.sources.total) + " منبع ثبت‌شده", tone: "info", icon: "globe", onClick: () => CH.nav("sources") }),
          W.kpi({ label: "کانفیگ‌ها", value: fmt.int(o.configs.total), sub: fmt.int(o.configs.seen_last_7d) + " مورد در ۷ روز اخیر", tone: "info", icon: "layers", onClick: () => CH.nav("configs") }),
          W.kpi({ label: "کانفیگ امتیازدار", value: fmt.int((o.configs.scores || {}).scored || 0), sub: o.scores.last_calculated_at ? "آخرین محاسبه " + fmt.rel(o.scores.last_calculated_at) : "هنوز محاسبه نشده", tone: "ok", icon: "chart", onClick: () => CH.nav("scores") }),
          W.kpi({ label: "تست TCP در ۲۴ ساعت", value: fmt.int(o.benchmarks.tcp_results_24h), sub: o.benchmarks.tcp_success_rate_24h != null ? "نرخ موفقیت " + fmt.pct(o.benchmarks.tcp_success_rate_24h) : "بدون نتیجه", tone: (o.benchmarks.tcp_success_rate_24h || 100) < 30 ? "warn" : "ok", icon: "wifi" }),
          W.kpi({ label: "کارهای در صف", value: fmt.int(o.jobs.by_status.queued || 0), sub: o.jobs.failed_24h ? fmt.int(o.jobs.failed_24h) + " ناموفق در ۲۴ ساعت" : "بدون خطای اخیر", tone: o.jobs.failed_24h ? "warn" : "neutral", icon: "list", onClick: () => CH.nav("jobs") }),
          W.kpi({ label: "زمان‌بند", value: sched ? "فعال" : "بی‌فعالیت", sub: sched ? "آخرین فعالیت " + fmt.rel(sched) : "فعالیتی ثبت نشده", tone: sched ? "ok" : "neutral", icon: "bolt" }));

        const items = insights(o);
        const insightCard = W.card({ title: "پیشنهادهای هوشمند", subtitle: "بر اساس وضعیت واقعی سامانه", cls: "insight-card",
          body: h("ul", { class: "insights" }, items.map(i => h("li", { class: "insight insight-" + i.tone }, h("span", { class: "insight-icon" }, icon(i.icon, 20)),
            h("div", null, h("b", null, i.title), h("p", { class: "muted" }, i.text)), i.action ? W.btn(i.action[0], { size: "sm", onClick: i.action[1] }) : null))) });

        const steps = [["کشف منبع", fmt.int(st.active || 0) + " فعال", "ok"], ["دریافت و پردازش", fmt.int(o.jobs.by_status.succeeded || o.jobs.by_status.completed || 0) + " کار موفق", "ok"],
          ["مدیریت کانفیگ", fmt.int(o.configs.total) + " کانفیگ", "ok"], ["تست TCP", fmt.int(o.benchmarks.tcp_results_24h) + " / ۲۴ساعت", o.benchmarks.tcp_results_24h ? "ok" : "warn"],
          ["امتیازدهی", fmt.int((o.configs.scores || {}).scored || 0) + " امتیازدار", (o.configs.scores || {}).scored ? "ok" : "warn"], ["انتشار خروجی", "به‌زودی", "soon"]];
        const pipe = W.card({ title: "چرخه‌ی کار", body: h("ol", { class: "pipeline" }, steps.map(([t, v, tone], i) => h("li", { class: "step step-" + tone }, h("span", { class: "step-n" }, fmt.int(i + 1)), h("b", null, t), h("span", { class: "muted" }, v)))) });

        const hourly = o.benchmarks.hourly.map(p => ({ value: p.count, title: fmt.dt(p.hour) }));
        const proto = Object.entries(o.configs.by_protocol).map(([k, v]) => ({ label: k, value: v }));
        const cfgStatus = Object.entries(cs).map(([k, v]) => ({ label: fmt.label("config", k), value: v }));
        const jobStatus = Object.entries(o.jobs.by_status).map(([k, v]) => ({ label: fmt.label("job", k), value: v, cls: ({ failed: "c-bad", succeeded: "c-ok", completed: "c-ok", queued: "c-info", running: "c-accent" })[k] }));
        const charts = h("div", { class: "grid-3" },
          W.card({ title: "تست‌های TCP در ۲۴ ساعت اخیر", subtitle: "تعداد نتیجه در هر ساعت", body: W.bars(hourly) }),
          W.card({ title: "توزیع پروتکل", body: W.donut(proto, "پروتکل‌ها") }),
          W.card({ title: "وضعیت کانفیگ‌ها", body: W.donut(cfgStatus, "وضعیت کانفیگ‌ها") }));

        const topS = W.card({ title: "برترین منابع", subtitle: "بر اساس کیفیت کانفیگ‌های منتشرشده", actions: W.btn("همه", { kind: "ghost", size: "sm", onClick: () => CH.nav("scores", { tab: "sources" }) }),
          body: o.top_sources.length ? h("ol", { class: "rank" }, o.top_sources.map((s, i) => h("li", null, h("span", { class: "rank-n" }, fmt.int(i + 1)),
            h("div", { class: "rank-main" }, h("b", null, s.name), h("span", { class: "muted mono-sm" }, s.url)), W.score(s.score, s.confidence)))) :
            W.empty({ icon: "chart", title: "هنوز منبعی امتیاز نگرفته", hint: "منبع پس از ۳ دریافت موفق و ۳ کانفیگ تست‌شده امتیاز می‌گیرد." }) });
        const topC = W.card({ title: "برترین کانفیگ‌ها", subtitle: "بهترین نتیجه‌ی هر کانفیگ (اولویت با ایران)", actions: W.btn("همه", { kind: "ghost", size: "sm", onClick: () => CH.nav("scores", { tab: "configs" }) }),
          body: o.top_configs.length ? h("ol", { class: "rank" }, o.top_configs.map((c, i) => h("li", null, h("span", { class: "rank-n" }, fmt.int(i + 1)),
            h("div", { class: "rank-main" }, h("b", null, c.display_name || c.protocol.toUpperCase()), h("span", { class: "muted" }, c.protocol + " · " + c.region + " · " + fmt.ms(c.median_latency_ms))), W.score(c.score, c.confidence)))) :
            W.empty({ icon: "chart", title: "هنوز کانفیگی امتیاز نگرفته" }) });

        const feed = W.card({ title: "فعالیت اخیر", actions: W.btn("همه", { kind: "ghost", size: "sm", onClick: () => CH.nav("activity") }),
          body: a.items.length ? h("ul", { class: "timeline" }, a.items.map(e => h("li", null, h("i", { class: "tl-dot" }), h("div", null, h("b", null, CH.actionLabel(e.action)), h("span", { class: "muted" }, e.actor + " · " + fmt.rel(e.created_at)))))) : W.empty({ icon: "clock", title: "فعالیتی ثبت نشده" }) });
        const jobsCard = W.card({ title: "وضعیت کارها", body: W.stack(jobStatus) });

        CH.clear(root).append(
          h("div", { class: "view-head" }, h("div", null, h("h2", null, "نمای کلی"), h("p", { class: "muted" }, "وضعیت زنده‌ی چرخه‌ی کشف، تست و امتیازدهی")),
            h("div", { class: "view-actions" }, W.btn("بازمحاسبه امتیاز", { icon: "chart", onClick: CH.recalc }), W.btn("افزودن منبع", { icon: "plus", kind: "primary", onClick: () => CH.nav("sources", { add: 1 }) }))),
          kpis, insightCard, pipe, charts, h("div", { class: "grid-2" }, topS, topC), h("div", { class: "grid-2" }, feed, jobsCard));
      } catch (e) { CH.clear(root).append(W.empty({ icon: "warn", title: "بارگذاری نمای کلی ممکن نشد", hint: e.message, action: W.btn("تلاش دوباره", { onClick: () => this.refresh() }) })); }
    };
  } });
})();
