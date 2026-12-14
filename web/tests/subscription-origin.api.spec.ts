import { expect, test } from "@playwright/test";
test("subscription origin activates public origins immediately, rejects invalid or non-public SSRF addresses, and restores the default without a network probe", async ({
  request,
}) => {
  const login = await request.post("/api/auth/login", {
    data: { username: "routeweaver", password: "local-demo-password" },
  });
  expect(login.status()).toBe(200);
  const headers = { "X-CSRF-Token": (await login.json()).csrfToken },
    base = "/api/admin/subscription-origin";
  const initial = await (await request.get(base)).json();
  const stage = await request.put(base, {
    headers,
    data: {
      origin: "https://subscription.example.com",
      expectedRevision: initial.revision,
    },
  });
  expect(stage.ok(), await stage.text()).toBeTruthy();
  const activeCustom = await stage.json();
  expect(activeCustom.draftOrigin).toBe("https://subscription.example.com");
  expect(activeCustom.effectiveOrigin).toBe("https://subscription.example.com");
  expect(activeCustom.effectiveRevision).toBe(activeCustom.configuredRevision);
  expect(activeCustom.verificationStatus).toBe("unverified");
  expect(activeCustom.tokensUnchanged).toBe(true);
  const invalidScheme = await request.put(base, {
    headers,
    data: { origin: "ftp://subscription.example.com", expectedRevision: activeCustom.revision },
  });
  expect(invalidScheme.status()).toBe(400);
  const loopbackSSRF = await request.put(base, {
    headers,
    data: {
      origin: "http://127.0.0.1:8080",
      expectedRevision: activeCustom.revision,
    },
  });
  expect(loopbackSSRF.status()).toBe(400);
  expect((await (await request.get(base)).json()).effectiveOrigin).toBe(
    "https://subscription.example.com",
  );
  const publicHTTP = await request.put(base, {
    headers,
    data: {
      origin: "http://subscription.example.com:8080",
      expectedRevision: activeCustom.revision,
    },
  });
  expect(publicHTTP.ok(), await publicHTTP.text()).toBeTruthy();
  const httpActive = await publicHTTP.json();
  expect(httpActive.effectiveOrigin).toBe("http://subscription.example.com:8080");
  const restore = await request.put(base, {
    headers,
    data: { origin: "", expectedRevision: httpActive.revision },
  });
  expect(restore.ok(), await restore.text()).toBeTruthy();
  const reset = await restore.json();
  expect(reset.verificationStatus).toBe("not-required");
  expect(reset.effectiveOrigin).toBe("");
  expect(reset.effectiveRevision).toBe(reset.configuredRevision);
  expect(reset.tokensUnchanged).toBe(true);
});
