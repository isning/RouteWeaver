// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { expect, it, vi } from "vitest";

it("refreshes authorized subscription details and removes them when the token stops working", async () => {
  document.head.innerHTML = '<link rel="alternate" type="application/json" href="/feed/example/info">';
  document.body.innerHTML = `
    <div id="subscription-content">
      <h1 id="subscription-title">原订阅</h1>
      <p id="subscription-announcement" hidden></p>
      <a id="subscription-support" hidden>获取支持</a>
      <dl id="subscription-details" hidden>
        <div id="subscription-usage" hidden><dd></dd></div>
        <div id="subscription-expiry" hidden><dd><time></time></dd></div>
      </dl>
    </div>
    <p id="subscription-status" role="status"></p>`;
  const fetchInfo = vi.fn()
    .mockResolvedValueOnce(Response.json({ title: "新订阅", announcement: "<b>维护</b>", supportURL: "https://example.com/help", usedBytes: 1024, quotaBytes: 2048, expiresAt: "2030-01-01T06:30:00Z", expiryLabel: "2030-01-01 15:30 UTC+09:00" }))
    .mockRejectedValueOnce(new Error("temporary network error"))
    .mockResolvedValueOnce(Response.json({ title: "新订阅", supportURL: "javascript:alert(1)" }))
    .mockResolvedValueOnce(new Response(null, { status: 404 }));
  vi.useFakeTimers();
  try {
    const script = readFileSync("../internal/httpapi/subscription_page.js", "utf8");
    new Function("document", "location", "fetch", script)(document, location, fetchInfo);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fetchInfo).toHaveBeenCalledWith(expect.objectContaining({ pathname: "/feed/example/info" }),
      expect.objectContaining({ credentials: "omit", redirect: "error" }));
    expect(document.querySelector("#subscription-usage dd")?.textContent).toBe("1.0 KiB / 2.0 KiB");
    expect(document.querySelector("time")?.textContent).toBe("2030-01-01 15:30 UTC+09:00");
    const announcement = document.getElementById("subscription-announcement")!;
    const support = document.getElementById("subscription-support")!;
    expect(document.title).toBe("新订阅");
    expect(document.querySelector("h1")?.textContent).toBe("新订阅");
    expect(announcement.hidden).toBe(false);
    expect(announcement.textContent).toBe("<b>维护</b>");
    expect(announcement.childElementCount).toBe(0);
    expect(support.getAttribute("href")).toBe("https://example.com/help");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(document.querySelector("time")?.textContent).toBe("2030-01-01 15:30 UTC+09:00");
    expect(support.hidden).toBe(false);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(announcement.hidden).toBe(true);
    expect(support.hidden).toBe(true);
    expect(support.hasAttribute("href")).toBe(false);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(document.getElementById("subscription-content")?.childElementCount).toBe(0);
    expect(document.getElementById("subscription-status")?.textContent).toBe("订阅不可用");
    expect(fetchInfo).toHaveBeenCalledTimes(4);
  } finally {
    vi.useRealTimers();
    document.head.innerHTML = "";
    document.body.innerHTML = "";
  }
});

it("copies the full subscription URL and selects it when clipboard access fails", async () => {
  document.head.innerHTML = '<link rel="alternate" type="application/json" href="https://other.example/info">';
  document.body.innerHTML = `
    <select id="subscription-format" hidden>
      <option value="/feed?sub=example">默认格式</option>
      <option value="/feed/sing-box/download?sub=example">sing-box</option>
    </select>
    <input id="subscription-link" value="/feed?sub=example" readonly>
    <button id="copy-subscription-link" hidden>复制订阅链接</button>
    <p id="subscription-status" role="status"></p>`;
  const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error("denied"));
  try {
    const script = readFileSync("../internal/httpapi/subscription_page.js", "utf8");
    new Function("document", "location", "navigator", script)(document, location, { clipboard: { writeText } });
    const link = document.querySelector<HTMLInputElement>("#subscription-link")!;
    const copy = document.querySelector<HTMLButtonElement>("#copy-subscription-link")!;
    expect(copy.hidden).toBe(false);
    copy.click();
    await Promise.resolve();
    expect(writeText).toHaveBeenCalledWith(location.origin + "/feed?sub=example");
    expect(document.getElementById("subscription-status")?.textContent).toBe("已复制订阅链接");
    const format = document.querySelector<HTMLSelectElement>("#subscription-format")!;
    expect(format.hidden).toBe(false);
    format.selectedIndex = 1;
    format.dispatchEvent(new Event("change"));
    copy.click();
    await Promise.resolve();
    expect(writeText).toHaveBeenLastCalledWith(location.origin + "/feed/sing-box/download?sub=example");
    expect(link.selectionEnd).toBe(link.value.length);
    expect(document.getElementById("subscription-status")?.textContent).toBe("已选中链接，请手动复制");
  } finally {
    document.head.innerHTML = "";
    document.body.innerHTML = "";
  }
});
