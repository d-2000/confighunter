(() => {
"use strict";
const { h, fmt, w: W } = CH;
const SHORTCUTS = [["Ctrl / ⌘ + K", "باز کردن پالت فرمان"], ["/", "جست‌وجو در صفحه‌ی فعلی"], ["g سپس o", "نمای کلی"], ["g سپس s", "منابع"], ["g سپس c", "کانفیگ‌ها"], ["g سپس r", "امتیازها"], ["g سپس j", "صف کارها"],
  ["g سپس a", "فعالیت‌ها"], ["g سپس p", "پروب‌ها"], ["g سپس t", "تلگرام"], ["R", "به‌روزرسانی صفحه"], ["T", "تغییر تم"], ["?", "راهنمای میانبرها"], ["Esc", "بستن پنل یا گفتگو"]];
CH.shortcuts = SHORTCUTS;

CH.register({ id: "settings", title: "تنظیمات", icon: "gear", group: "سیستم", keys: "x",
  mount(el) {
    const health = h("div", { class: "health" });
    async function check() {
      CH.clear(health).append(W.skeleton(2));
      const probe = async p => { const t = performance.now(); try { const r = await fetch(p, { cache: "no-store" }); return { ok: r.ok, ms: Math.round(performance.now() - t) }; } catch { return { ok: false, ms: null }; } };
      const [a, b] = await Promise.all([probe("/health"), probe("/ready")]);
      CH.clear(health).append(h("div", { class: "kpi-row" },
        h("div", { class: "mini mini-" + (a.ok ? "ok" : "bad") }, h("span", null, "سرویس API (/health)"), h("b", null, a.ok ? "سالم · " + fmt.ms(a.ms) : "ناسالم")),
        h("div", { class: "mini mini-" + (b.ok ? "ok" : "bad") }, h("span", null, "آمادگی پایگاه‌داده (/ready)"), h("b", null, b.ok ? "آماده · " + fmt.ms(b.ms) : "آماده نیست"))));
    }
    const theme = W.segmented([["auto", "خودکار"], ["dark", "تیره"], ["light", "روشن"]], CH.prefs.theme, v => { CH.prefs.theme = v; CH.savePrefs(); CH.applyPrefs(); });
    const density = W.segmented([["comfortable", "راحت"], ["compact", "فشرده"]], CH.prefs.density, v => { CH.prefs.density = v; CH.savePrefs(); CH.applyPrefs(); });
    const auto = W.select([["0", "خاموش"], ["15", "هر ۱۵ ثانیه"], ["30", "هر ۳۰ ثانیه"], ["60", "هر ۱ دقیقه"], ["300", "هر ۵ دقیقه"]], String(CH.prefs.autoRefresh || 0), { "aria-label": "به‌روزرسانی خودکار", onchange: e => { CH.prefs.autoRefresh = Number(e.target.value); CH.savePrefs(); CH.startAuto(); CH.ui.ok("تنظیم ذخیره شد"); } });
    const sess = h("div");
    el.append(h("div", { class: "view-stack" }, h("div", { class: "view-head" }, h("div", null, h("h2", null, "تنظیمات"), h("p", { class: "muted" }, "ظاهر پنل، به‌روزرسانی خودکار و وضعیت سیستم"))),
      h("div", { class: "grid-2" },
        W.card({ title: "ظاهر و رفتار", subtitle: "این تنظیمات فقط روی همین مرورگر ذخیره می‌شوند", body: h("div", { class: "form-stack" }, W.field("تم", theme), W.field("تراکم جدول‌ها", density), W.field("به‌روزرسانی خودکار صفحه‌ی فعال", auto)) }),
        W.card({ title: "نشست", body: sess })),
      W.card({ title: "سلامت سیستم", actions: W.btn("بررسی دوباره", { icon: "refresh", size: "sm", onClick: check }), body: health }),
      h("div", { class: "grid-2" },
        W.card({ title: "میانبرهای صفحه‌کلید", body: h("ul", { class: "plain-list shortcuts" }, SHORTCUTS.map(([k, d]) => h("li", { class: "row-between" }, h("span", null, d), h("kbd", { class: "kbd" }, k)))) }),
        W.card({ title: "وضعیت امنیتی", body: h("ul", { class: "plain-list" },
          h("li", null, W.badge("اجرای کانفیگ ناشناس غیرفعال", "ok"), h("p", { class: "muted" }, "تست‌ها فقط اتصال TCP به نشانی عمومی را می‌سنجند.")),
          h("li", null, W.badge("ورود دومرحله‌ای TOTP", "ok"), h("p", { class: "muted" }, "نشست‌ها با کوکی امن و توکن CSRF محافظت می‌شوند.")),
          h("li", null, W.badge("محتوای کانفیگ رمزنگاری‌شده", "ok"), h("p", { class: "muted" }, "متن کانفیگ در پایگاه‌داده رمز می‌شود و در این پنل نمایش داده نمی‌شود.")),
          h("li", null, W.badge("CSP سخت‌گیرانه", "ok"), h("p", { class: "muted" }, "پنل بدون اسکریپت یا استایل inline و بدون منبع خارجی اجرا می‌شود."))) }))));
    this.refresh = async () => {
      check();
      CH.clear(sess).append(W.kv([["کاربر", CH.state.user], ["انقضای نشست", fmt.dt(CH.state.expires)], ["زمان باقی‌مانده", fmt.rel(CH.state.expires)]]),
        W.btn("خروج از حساب", { icon: "logout", kind: "danger-ghost", onClick: () => CH.logout() }));
    };
  } });
})();
