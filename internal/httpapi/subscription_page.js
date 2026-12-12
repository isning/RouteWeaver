(() => {
  function canParseURL(value) {
    try {
      new URL(value);
      return true;
    } catch {
      return false;
    }
  }

  function encodeBase64UTF8(text) {
    const bytes = new TextEncoder().encode(text);
    let binary = "";
    for (let i = 0; i < bytes.length; i++) binary += String.fromCharCode(bytes[i]);
    return btoa(binary);
  }

  function resolveClientImportLinks(remark) {
    document.querySelectorAll("a[data-import-client][data-import-url]").forEach((anchor) => {
      const rawURL = anchor.dataset.importUrl;
      if (!rawURL || canParseURL(rawURL)) return;
      let absoluteURL;
      try {
        absoluteURL = new URL(rawURL, window.location.origin).href;
      } catch {
        return;
      }
      const client = anchor.dataset.importClient;
      const scheme = client + "://";
      if (client === "shadowrocket") {
        anchor.href = scheme + "add/sub://" + encodeBase64UTF8(absoluteURL) + "?remark=" + encodeURIComponent(remark);
      } else if (client === "v2rayng") {
        anchor.href = scheme + "install-sub?url=" + encodeURIComponent(absoluteURL) + "&name=" + encodeURIComponent(remark);
      } else if (client === "sing-box") {
        anchor.href = scheme + "import-remote-profile?url=" + encodeURIComponent(absoluteURL) + "#" + encodeURIComponent(remark);
      }
    });
  }

  const status = document.getElementById("subscription-status");
  const link = document.getElementById("subscription-link");
  const copy = document.getElementById("copy-subscription-link");
  const initialTitle = document.getElementById("subscription-title")?.textContent || document.title;
  resolveClientImportLinks(initialTitle);
  if (link && copy) {
    link.value = new URL(link.value, window.location.origin).href;
    const format = document.getElementById("subscription-format");
    if (format) {
      format.hidden = false;
      format.addEventListener("change", () => {
        link.value = new URL(format.value, location.origin).href;
        status.textContent = "";
      });
    }
    copy.hidden = false;
    copy.addEventListener("click", async () => {
      try {
        await navigator.clipboard.writeText(link.value);
        if (link.isConnected) status.textContent = "已复制订阅链接";
      } catch {
        if (!link.isConnected) return;
        link.focus();
        link.select();
        status.textContent = "已选中链接，请手动复制";
      }
    });
  }

  const infoLink = document.querySelector('link[rel="alternate"][type="application/json"]');
  const endpoint = new URL(infoLink.href);
  if (endpoint.origin !== location.origin) return;

  const content = document.getElementById("subscription-content");
  const title = document.getElementById("subscription-title");
  const announcement = document.getElementById("subscription-announcement");
  const support = document.getElementById("subscription-support");
  const details = document.getElementById("subscription-details");
  const usage = document.getElementById("subscription-usage");
  const expiry = document.getElementById("subscription-expiry");
  const interval = 60_000;
  let timer;
  let reading = false;
  let stopped = false;

  function formatBytes(bytes) {
    let index = 0;
    const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
    while (bytes >= 1024 && index < units.length - 1) {
      bytes /= 1024;
      index++;
    }
    return bytes.toFixed(index ? 1 : 0) + " " + units[index];
  }

  function schedule() {
    clearTimeout(timer);
    if (!stopped && !document.hidden) timer = setTimeout(refresh, interval);
  }

  async function refresh() {
    if (reading || stopped || document.hidden) return;
    reading = true;
    try {
      const response = await fetch(endpoint, {
        credentials: "omit",
        redirect: "error",
        cache: "no-store",
        signal: AbortSignal.timeout(10_000),
      });
      if (response.status === 403 || response.status === 404) {
        stopped = true;
        document.title = "订阅不可用";
        content.replaceChildren();
        status.textContent = "订阅不可用";
        return;
      }
      if (!response.ok) return;
      const info = await response.json();
      if (typeof info.title === "string" && info.title) {
        title.textContent = info.title;
        document.title = info.title;
      }
      announcement.textContent = typeof info.announcement === "string" ? info.announcement : "";
      announcement.hidden = !announcement.textContent;
      const supportURL = typeof info.supportURL === "string" && canParseURL(info.supportURL)
        ? new URL(info.supportURL)
        : null;
      if (supportURL && (supportURL.protocol === "https:" || supportURL.protocol === "http:") &&
          !supportURL.username && !supportURL.password) {
        support.href = supportURL.href;
        support.hidden = false;
      } else {
        support.hidden = true;
        support.removeAttribute("href");
      }
      usage.hidden = !Number.isFinite(info.usedBytes);
      if (!usage.hidden) {
        const quota = Number.isFinite(info.quotaBytes) ? " / " + formatBytes(info.quotaBytes) : "";
        usage.querySelector("dd").textContent = formatBytes(info.usedBytes) + quota;
      }
      const date = new Date(info.expiresAt);
      expiry.hidden = !info.expiresAt || !Number.isFinite(date.getTime());
      if (!expiry.hidden) {
        const time = expiry.querySelector("time");
        time.dateTime = date.toISOString();
        time.textContent = info.expiryLabel || time.dateTime.slice(0, 16).replace("T", " ") + " UTC";
      }
      details.hidden = usage.hidden && expiry.hidden;
    } catch {
      // Keep the last successful values when the request fails temporarily.
    } finally {
      reading = false;
      schedule();
    }
  }

  document.addEventListener("visibilitychange", () => {
    if (document.hidden) clearTimeout(timer);
    else void refresh();
  });
  schedule();
})();
