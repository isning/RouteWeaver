import { test, expect } from "./isolated-control-plane-fixture";
import {
  demoPassword,
  requireLoopback,
  signInAPI,
} from "./account-security-backend";
import {
  originPath,
  originState,
  stageOrigin,
} from "./settings-origin-backend";

// No DNS/HTTPS probe: custom addresses are reserved synthetic public strings only.
test("E13 real settings reject invalid or private origins and activate valid public origins and link templates under LWW", async ({
  request,
  baseURL,
}) => {
  requireLoopback(baseURL);
  const session = await signInAPI(request, "routeweaver", demoPassword);
  const initial = await originState(request);
  await stageOrigin(
    request,
    session.csrfToken,
    "http://invalid.example/path",
    initial.revision,
    400,
  );
  await stageOrigin(
    request,
    session.csrfToken,
    "http://127.0.0.1:8080",
    initial.revision,
    400,
  );
  expect(await originState(request)).toEqual(initial);
  const first = await (
    await stageOrigin(
      request,
      session.csrfToken,
      "https://draft.example",
      initial.revision,
    )
  ).json();
  expect(first.effectiveOrigin).toBe("https://draft.example");
  expect(first.effectiveRevision).toBe(first.configuredRevision);
  expect(first.verificationStatus).toBe("unverified");
  expect(first.tokensUnchanged).toBe(true);
  const replacement = await (
    await stageOrigin(
      request,
      session.csrfToken,
      "https://replacement.example",
      initial.revision,
    )
  ).json();
  expect(replacement.effectiveOrigin).toBe("https://replacement.example");
  expect(replacement.revision).toBeGreaterThan(first.revision);
  const templateResponse = await request.put(originPath, {
    headers: { "X-CSRF-Token": session.csrfToken },
    data: {
      origin: "",
      linkTemplate: "https://subscribe.example/sub/{token}",
      applyImmediately: true,
    },
  });
  expect(templateResponse.status()).toBe(200);
  const templated = await templateResponse.json();
  expect(templated.linkTemplate).toBe("https://subscribe.example/sub/{token}");
  expect(templated.currentLinkExample).toBe(
    "https://subscribe.example/sub/{existing-token}",
  );
  const resetResponse = await request.put(originPath, {
    headers: { "X-CSRF-Token": session.csrfToken },
    data: { origin: "", linkTemplate: "", applyImmediately: true },
  });
  expect(resetResponse.status()).toBe(200);
  const effective = await resetResponse.json();
  expect(effective.effectiveRevision).toBe(effective.configuredRevision);
  expect(effective.effectiveOrigin).toBe("");
  expect(effective.linkTemplate).toBe("");
  expect(effective.verificationStatus).toBe("not-required");
  expect(effective.currentLinkExample).toBe(initial.currentLinkExample);
  expect(effective.tokensUnchanged).toBe(true);
  expect(await originState(request)).toEqual(effective);
});
