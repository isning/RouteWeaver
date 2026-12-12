import { readFileSync } from "node:fs";
import { expect, it, vi } from "vitest";

const script = readFileSync(new URL("../public/app-worker.js", import.meta.url), "utf8");
const origin = "https://console.example";

function installWorker(fetch: (request: Request) => Promise<Response>) {
  let onFetch: ((event: { request: Request; respondWith: (response: Promise<Response>) => void }) => void) | undefined;
  const self = {
    location: { origin },
    addEventListener(type: string, handler: typeof onFetch) {
      if (type === "fetch") onFetch = handler;
    },
  };
  new Function("self", "fetch", script)(self, fetch);
  if (!onFetch) throw new Error("offline navigation handler is missing");
  return onFetch;
}

it("serves the offline page only when the console launch request fails", async () => {
  const live = new Response("real response", { status: 503 });
  const fetch = vi.fn().mockResolvedValueOnce(live).mockRejectedValueOnce(new Error("offline"));
  const onFetch = installWorker(fetch);
  const request = { url: origin + "/", mode: "navigate", method: "GET" } as Request;
  const respondWith = vi.fn();
  onFetch({ request, respondWith });
  expect(await respondWith.mock.calls[0][0]).toBe(live);
  onFetch({ request, respondWith });
  const fallback = await respondWith.mock.calls[1][0] as Response;
  expect(fallback.status).toBe(503);
  expect(fallback.headers.get("Cache-Control")).toBe("no-store");
  expect(await fallback.text()).toContain("重新连接");
  expect(fetch.mock.calls).toEqual([[request], [request]]);
});

it("leaves subscription URLs, API calls, assets and writes to the network", () => {
  const fetch = vi.fn();
  const onFetch = installWorker(fetch);
  const respondWith = vi.fn();
  for (const [url, mode, method] of [
    [origin + "/?sub=fixture", "navigate", "GET"],
    [origin + "/feed/fixture", "navigate", "GET"],
    [origin + "/api/auth/me", "same-origin", "GET"],
    [origin + "/assets/main.js", "same-origin", "GET"],
    [origin + "/", "navigate", "POST"],
    ["https://other.example/", "navigate", "GET"],
  ]) {
    onFetch({ request: { url, mode, method } as Request, respondWith });
  }
  expect(respondWith).not.toHaveBeenCalled();
  expect(fetch).not.toHaveBeenCalled();
});
