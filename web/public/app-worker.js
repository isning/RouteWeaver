const offlinePage = `<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>控制台离线</title>
<style>
  :root { color-scheme: light dark; font-family: system-ui, sans-serif; }
  main { max-width: 32rem; margin: 15vh auto; padding: 0 1.5rem; line-height: 1.6; }
  h1 { font-size: 1.5rem; }
  a { display: inline-block; padding: .5rem .85rem; border-radius: .5rem; color: HighlightText; background: Highlight; text-decoration: none; }
</style>
<main>
  <h1>控制台离线</h1>
  <p>恢复网络连接后重试</p>
  <a href="/">重新连接</a>
</main>
</html>`;

self.addEventListener("activate", (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (request.method !== "GET" || request.mode !== "navigate") return;
  const url = new URL(request.url);
  // A customized subscription can use a query parameter on the root path.
  if (url.origin !== self.location.origin || url.pathname !== "/" || url.search) return;
  event.respondWith(fetch(request).catch(() => new Response(offlinePage, {
    status: 503,
    headers: {
      "Content-Type": "text/html; charset=utf-8",
      "Cache-Control": "no-store",
      "Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'",
      "Referrer-Policy": "no-referrer",
    },
  })));
});
