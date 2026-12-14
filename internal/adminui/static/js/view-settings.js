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
    const reportEnabled = h("input", { type: "checkbox", id: "tg-report-enabled" });
    const reportTime = h("input", { type: "time", id: "tg-report-time", value: "09:00" });
    const reportTimezone = h("input", { type: "text", id: "tg-report-timezone", value: "Asia/Tehran", placeholder: "Asia/Tehran", maxlength: "64" });
    const reportStatus = h("div", { class: "muted" }, "در حال دریافت وضعیت گزارش…");
    async function loadReport() {
      const data = await CH.api("/admin/settings/telegram-report");
      reportEnabled.checked = !!data.enabled;
      reportTime.value = data.send_time || "09:00";
      reportTimezone.value = data.timezone || "Asia/Tehran";
      const credential = data.delivery_configured
        ? "اتصال ربات تلگرام پیکربندی شده است."
        : "برای ارسال، TELEGRAM_BOT_TOKEN و TELEGRAM_REPORT_CHAT_ID باید در فایل .env سرور تنظیم شوند.";
      const latest = data.latest_report;
      const delivery = !latest ? "هنوز گزارشی ثبت نشده است."
        : latest.status === "sent" ? "آخرین گزارش " + latest.date + " با موفقیت ارسال شد؛ کانفیگ تازه: " + fmt.int(latest.new_configs) + "، منابع بررسی‌شده: " + fmt.int(latest.sources_checked)
        : latest.status === "failed" ? "ارسال گزارش " + latest.date + " ناموفق بود؛ کد خطا: " + (latest.error_code || "نامشخص")
        : "ارسال گزارش " + latest.date + " در وضعیت نامشخص متوقف شده است.";
      CH.clear(reportStatus).append(h("p", null, credential), h("p", null, delivery));
    }
    async function saveReport() {
      await CH.api("/admin/settings/telegram-report", { method: "PUT", body: JSON.stringify({
        enabled: reportEnabled.checked, send_time: reportTime.value, timezone: reportTimezone.value.trim()
      }) });
      CH.ui.ok("تنظیمات گزارش روزانه ذخیره شد");
      await loadReport();
    }
    const publicEnabled = h("input", { type: "checkbox", id: "public-access-enabled" });
    const publicStatus = h("div", { class: "muted" }, "در حال دریافت وضعیت دسترسی عمومی…");
    async function loadPublicAccess() {
      const data = await CH.api("/admin/settings/public-access");
      publicEnabled.checked = !!data.enabled;
      const lines = [];
      if (data.controller_available) {
        lines.push(data.effective_enabled ? "وضعیت مؤثر: دسترسی HTTPS عمومی فعال است." : "وضعیت مؤثر: دسترسی HTTPS عمومی بسته است.");
        lines.push(data.certificate_ready
          ? "گواهی TLS معتبر است" + (data.certificate_expires_at ? "؛ انقضا: " + fmt.dt(data.certificate_expires_at) : "") + "."
          : "گواهی TLS معتبر برای دامنه هنوز آماده نیست؛ تا آن زمان فعال‌سازی رد می‌شود.");
      } else {
        lines.push("سرویس کنترل ورودی در دسترس نیست؛ وضعیت عمومی قابل تأیید نیست.");
      }
      if (data.public_host) lines.push("دامنه: " + data.public_host);
      if (data.https_port) lines.push("پورت HTTPS عمومی: " + data.https_port);
      if (data.certificate_path) lines.push("مسیر گواهی روی میزبان: " + data.certificate_path);
      if (data.key_path) lines.push("مسیر کلید خصوصی روی میزبان: " + data.key_path);
      lines.push("گواهی را خارج از برنامه تهیه و در مسیرهای بالا قرار دهید. فایل‌ها فقط به‌صورت read-only در اختیار پراکسی ورودی هستند.");
      lines.push("پورت HTTPS از طریق PUBLIC_ACCESS_HTTPS_PORT در فایل .env تغییر می‌کند؛ پس از تغییر، سرویس ingress-proxy باید با تأیید مدیر دوباره راه‌اندازی شود.");
      lines.push("پس از هر بار راه‌اندازی مجدد سرور، دسترسی عمومی به‌صورت امن بسته می‌شود و در صورت نیاز باید دوباره از پنل محلی یا تونل SSH فعال شود.");
      CH.clear(publicStatus).append(...lines.map(line => h("p", null, line)));
    }
    async function savePublicAccess() {
      if (publicEnabled.checked && !window.confirm("دسترسی HTTPS پنل از اینترنت عمومی فعال شود؟ فقط پس از آماده‌بودن گواهی معتبر دامنه این کار انجام می‌شود.")) {
        await loadPublicAccess();
        return;
      }
      try {
        await CH.api("/admin/settings/public-access", { method: "PUT", body: JSON.stringify({ enabled: publicEnabled.checked }) });
      } catch (error) {
        await loadPublicAccess().catch(CH.ui.err);
        throw error;
      }
      CH.ui.ok(publicEnabled.checked ? "دسترسی عمومی فعال شد" : "دسترسی عمومی بسته شد");
      await loadPublicAccess();
    }
    const publicCard = W.card({ title: "دسترسی عمومی پنل", subtitle: "کنترل واقعی ورودی HTTPS؛ پیش‌فرض خاموش", body: h("div", { class: "form-stack" },
      h("label", { class: "field-label", for: "public-access-enabled" }, "اجازه دسترسی از اینترنت به پنل"),
      publicEnabled,
      publicStatus,
      W.btn("ذخیره وضعیت دسترسی", { icon: "shield", onClick: () => savePublicAccess().catch(CH.ui.err) })
    ) });
    const reportCard = W.card({ title: "گزارش روزانه تلگرام", subtitle: "گزارش هر روز، درباره‌ی روز تقویمی قبل ارسال می‌شود.", body: h("div", { class: "form-stack" },
      h("label", { class: "field-label", for: "tg-report-enabled" }, "فعال‌سازی گزارش روزانه"),
      reportEnabled,
      W.field("ساعت ارسال", reportTime),
      W.field("منطقه‌ی زمانی (IANA)", reportTimezone),
      reportStatus,
      W.btn("ذخیره تنظیمات گزارش", { icon: "check", onClick: () => saveReport().catch(CH.ui.err) })
    ) });
    el.append(h("div", { class: "view-stack" }, h("div", { class: "view-head" }, h("div", null, h("h2", null, "تنظیمات"), h("p", { class: "muted" }, "ظاهر پنل، به‌روزرسانی خودکار و وضعیت سیستم"))),
      h("div", { class: "grid-2" },
        W.card({ title: "ظاهر و رفتار", subtitle: "این تنظیمات فقط روی همین مرورگر ذخیره می‌شوند", body: h("div", { class: "form-stack" }, W.field("تم", theme), W.field("تراکم جدول‌ها", density), W.field("به‌روزرسانی خودکار صفحه‌ی فعال", auto)) }),
        W.card({ title: "نشست", body: sess })),
      reportCard,
      publicCard,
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
      loadReport().catch(CH.ui.err);
      loadPublicAccess().catch(CH.ui.err);
      CH.clear(sess).append(W.kv([["کاربر", CH.state.user], ["انقضای نشست", fmt.dt(CH.state.expires)], ["زمان باقی‌مانده", fmt.rel(CH.state.expires)]]),
        W.btn("خروج از حساب", { icon: "logout", kind: "danger-ghost", onClick: () => CH.logout() }));
    };
  } });
})();
