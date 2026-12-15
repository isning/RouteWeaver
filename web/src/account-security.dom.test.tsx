// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  act,
  within,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { flushSync } from "react-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import { AccountSecurityPage } from "./AccountSecurity";
import { SecuritySettings } from "./Security";
import type { Session } from "./types";
import { SessionBoundary } from "./SessionBoundary";
import { UsersPage } from "./UsersManagement";
import { setCSRF, setToken } from "./api";
const json = (v: unknown, status = 200) =>
  new Response(JSON.stringify(v), {
    status,
    headers: { "Content-Type": "application/json" },
  });
let client: QueryClient;
beforeEach(() => {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: false,
      addListener() {},
      removeListener() {},
      addEventListener() {},
      removeEventListener() {},
    }),
  });
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});
afterEach(() => {
  Object.defineProperty(window, "innerHeight", {
    configurable: true,
    value: 768,
  });
  cleanup();
  client.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  setCSRF("");
  setToken("");
  sessionStorage.clear();
});

function mountAdminUsers(adminSession: Session) {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <SessionBoundary login={() => null}>
          <UsersPage />
        </SessionBoundary>
      </UIProviders>
    </QueryClientProvider>,
  );
}

function adminReadFallback(url: unknown, adminSession: unknown, accounts: unknown[]) {
  const s = String(url);
  if (s.endsWith("/auth/me")) return json(adminSession);
  if (s.endsWith("/api/state")) return json({ users: [], nodes: [], routes: [], revisions: [], capabilities: [] });
  if (s.endsWith("/admin/accounts")) return json(accounts);
  return json([]);
}
it("lets an ordinary user change their password with fresh credentials and accepts the rotated session", async () => {
  const before = {
    user: { id: "person", name: "Person", role: "user" },
    csrfToken: "old",
  };
  const after = { ...before, csrfToken: "rotated" };
  const changed = vi.fn();
  const writes: any[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      if (init?.method === "POST") {
        writes.push({ url, body: JSON.parse(init.body) });
        return json(after);
      }
      return json([
        { id: "opaque", current: true, expiresAt: "2027-01-01T00:00:00Z" },
      ]);
    }),
  );
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <AccountSecurityPage
          session={before}
          onSessionChanged={changed}
          onSignedOut={() => {}}
        />
      </UIProviders>
    </QueryClientProvider>,
  );
  await openTab("登录与两步验证");
  fireEvent.change(screen.getByLabelText("当前密码"), {
    target: { value: "old-password-example" },
  });
  fireEvent.change(screen.getByLabelText("新密码"), {
    target: { value: "new-password-example" },
  });
  fireEvent.change(screen.getByLabelText("确认新密码"), {
    target: { value: "new-password-example" },
  });
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await waitFor(() => expect(changed).toHaveBeenCalledWith(after));
  expect(writes).toEqual([
    {
      url: "/api/auth/password",
      body: {
        currentPassword: "old-password-example",
        newPassword: "new-password-example",
      },
    },
  ]);
  expect((screen.getByLabelText("新密码") as HTMLInputElement).value).toBe("");
  expect(screen.queryByText("账号恢复与退役")).toBeNull();
});

it.each([false, true])(
  "exposes account security to ordinary users (required password change: %s)",
  async (required) => {
    const { default: App } = await import("./App");
    const reads: string[] = [];
    window.history.replaceState(
      null,
      "",
      required ? "#subscriptions" : "#account-security",
    );
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url) => {
        reads.push(String(url));
        if (String(url).endsWith("/auth/me"))
          return json({
            user: {
              id: "ordinary",
              name: "Ordinary",
              role: "user",
              passwordChangeRequired: required,
            },
            csrfToken: "fixture",
          });
        return json([]);
      }),
    );
    client = new QueryClient();
    render(
      <QueryClientProvider client={client}>
        <UIProviders>
          <App />
        </UIProviders>
      </QueryClientProvider>,
    );
    await screen.findByRole("heading", { name: "账号安全" });
    if (!required) await openTab("登录与两步验证");
    expect(screen.getByRole("button", { name: "修改密码" })).toBeTruthy();
    expect(reads).not.toContain("/api/admin/accounts");
    if (required) {
      expect(screen.getByText("请先更换临时密码")).toBeTruthy();
      expect(reads).not.toContain("/api/me/profiles");
    }
  },
);

it("shows the exact target and consequence before an administrator disables an account using fresh authentication", async () => {
  const session = {
    user: { id: "admin", name: "Admin", role: "admin" },
    csrfToken: "old",
  };
  const writes: any[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      if (init?.method === "POST") {
        writes.push({ url, body: JSON.parse(init.body) });
        return json({
          id: "target",
          name: "Target · Personal",
          username: "target",
          role: "user",
          disabled: true,
        });
      }
      return adminReadFallback(url, session, [
        {
          id: "target",
          name: "Target · Personal",
          username: "target",
          role: "user",
          disabled: false,
          retired: false,
          mfaEnabled: false,
        },
      ]);
    }),
  );
  mountAdminUsers(session);
  fireEvent.click(await screen.findByRole("button", { name: "管理 Target · Personal" }));
  const dialog = screen.getByRole("dialog", { name: "管理 Target · Personal 的账号" });
  expect(within(dialog).getByText("登录名：target")).toBeTruthy();
  const warning = within(dialog).getByText(/立即阻止登录和订阅分发/).parentElement!;
  expect(warning.textContent).toContain("托管入口将拒绝新连接与续期");
  expect(warning.textContent).toContain("已有连接可能在续期被拒绝或租约到期时结束");
  expect(warning.textContent).toContain("非托管节点");
  expect(warning.textContent).not.toContain("立即断开");
  fireEvent.change(screen.getByLabelText("操作原因"), {
    target: { value: "Owner requested disable" },
  });
  fireEvent.change(screen.getByLabelText("管理员当前密码"), {
    target: { value: "synthetic-admin-password" },
  });
  fireEvent.click(screen.getByRole("button", { name: "停用账号" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    url: "/api/admin/accounts/target/security",
    body: {
      action: "disable",
      reason: "Owner requested disable",
      currentPassword: "synthetic-admin-password",
    },
  });
});

const person: Session = {
  user: { id: "person", name: "Person", role: "user", mfaEnabled: true },
  csrfToken: "old",
};
function mountSecurity(session = person) {
  const changed = vi.fn(),
    signedOut = vi.fn();
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const view = (value: typeof session) => (
    <QueryClientProvider client={client}>
      <UIProviders>
        <AccountSecurityPage
          session={value}
          onSessionChanged={changed}
          onSignedOut={signedOut}
        />
      </UIProviders>
    </QueryClientProvider>
  );
  const rendered = render(view(session));
  return {
    changed,
    signedOut,
    rerender: (value: typeof session) => rendered.rerender(view(value)),
  };
}
function fill(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}
async function openTab(name: "基本资料" | "登录与两步验证" | "活跃会话与隐私") {
  await userEvent.click(await screen.findByRole("tab", { name }));
}
it("keeps the password draft after failed reauthentication, then sends the enrolled MFA code without the confirmation field", async () => {
  const writes: any[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_url, init) => {
      if (init?.method === "POST") {
        writes.push(JSON.parse(init.body));
        return writes.length === 1
          ? json({ detail: "invalid credentials" }, 403)
          : json({ ...person, csrfToken: "next" });
      }
      return json([]);
    }),
  );
  const task = mountSecurity();
  await openTab("登录与两步验证");
  fill("当前密码", "wrong-current-password");
  fill("新密码", "new-password-example");
  fill("确认新密码", "new-password-example");
  fill("验证器验证码", "123456");
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await screen.findByText("当前密码或验证码不正确，请检查后重试。");
  expect((screen.getByLabelText("新密码") as HTMLInputElement).value).toBe(
    "new-password-example",
  );
  expect(task.changed).not.toHaveBeenCalled();
  fill("当前密码", "correct-current-password");
  fill("验证器验证码", "654321");
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await waitFor(() => expect(task.changed).toHaveBeenCalledTimes(1));
  expect(writes[1]).toEqual({
    currentPassword: "correct-current-password",
    newPassword: "new-password-example",
    totp: "654321",
  });
});
it("validates password byte length and matching confirmation before sending", async () => {
  const writes: unknown[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_url, init) => {
      if (init?.method === "POST") writes.push(init.body);
      return json([]);
    }),
  );
  mountSecurity();
  await openTab("登录与两步验证");
  fill("当前密码", "current-password");
  fill("新密码", "密".repeat(25));
  fill("确认新密码", "different");
  fill("验证器验证码", "123456");
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await screen.findByText("密码过长，请控制在 72 字符（字节）以内");
  await screen.findByText("两次输入的新密码不一致");
  expect(writes).toEqual([]);
});
it("revokes other sessions with fresh credentials while preserving the current login", async () => {
  const writes: any[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      if (init?.method === "POST")
        writes.push({ url, body: JSON.parse(init.body) });
      return json(init?.method === "POST" ? { ok: true } : []);
    }),
  );
  const task = mountSecurity();
  await openTab("活跃会话与隐私");
  fireEvent.click(screen.getByRole("button", { name: "退出其他所有会话" }));
  const dialog = await screen.findByRole("dialog", { name: "退出其他所有会话" });
  fill("验证当前密码", "current-password");
  fill("退出其他会话的验证码", "123456");
  fireEvent.click(within(dialog).getByRole("button", { name: "确认退出其他会话" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    url: "/api/auth/sessions/revoke-others",
    body: { currentPassword: "current-password", totp: "123456" },
  });
  expect(task.signedOut).not.toHaveBeenCalled();
});
it.each([true, false])(
  "individual session revocation identifies current=%s and reconciles logout correctly",
  async (current) => {
    const writes: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url, init) => {
        if (init?.method === "DELETE") {
          writes.push(String(url));
          return json({ ok: true, current });
        }
        return json([
          { id: "opaque-session", current, expiresAt: "2027-01-01T00:00:00Z" },
        ]);
      }),
    );
    const task = mountSecurity();
    await openTab("活跃会话与隐私");
    fireEvent.click(
      await screen.findByRole("button", {
        name: current ? "退出当前会话" : "退出此会话",
      }),
    );
    const confirmation = await screen.findByRole("alertdialog");
    expect(confirmation.textContent).toContain(
      current ? "未保存的输入将丢失" : "opaque-session",
    );
    fireEvent.click(
      within(confirmation).getByRole("button", { name: "退出会话" }),
    );
    await waitFor(() =>
      expect(writes).toEqual(["/api/auth/sessions/opaque-session"]),
    );
    await waitFor(() =>
      expect(task.signedOut).toHaveBeenCalledTimes(current ? 1 : 0),
    );
  },
);
it("ignores late password completion after the account changes and clears the old secret inputs", async () => {
  let release!: (value: Response) => void;
  const held = new Promise<Response>((resolve) => {
    release = resolve;
  });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_url, init) => (init?.method === "POST" ? held : json([]))),
  );
  const task = mountSecurity();
  await openTab("登录与两步验证");
  fill("当前密码", "current-password");
  fill("新密码", "new-password-example");
  fill("确认新密码", "new-password-example");
  fill("验证器验证码", "123456");
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await waitFor(() =>
    expect(
      (screen.getByRole("button", { name: "修改密码" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true),
  );
  task.rerender({ ...person, user: { ...person.user, id: "other" } });
  await act(async () => {
    release(json({ ...person, csrfToken: "late" }));
    await held;
  });
  expect(task.changed).not.toHaveBeenCalled();
  expect((screen.getByLabelText("新密码") as HTMLInputElement).value).toBe("");
});

it.each(["reset-password", "reset-mfa", "delete", "enable"] as const)(
  "submits the explicitly reviewed administrator action %s without unrelated fields",
  async (action) => {
    const writes: any[] = [];
    const adminSession = {
      ...person,
      user: { ...person.user, id: "admin", role: "admin" },
    };
    const target = {
      id: "target",
      name: "Target",
      username: "target-login",
      role: "user",
      disabled: action === "enable",
      retired: false,
      mfaEnabled: true,
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url, init) => {
        if (init?.method === "POST") {
          writes.push(JSON.parse(init.body));
          return json(action === "delete" ? { id: target.id, deleted: true } : target);
        }
        return adminReadFallback(url, adminSession, [target]);
      }),
    );
    mountAdminUsers(adminSession);
    fireEvent.click(await screen.findByRole("button", { name: "管理 Target" }));
    Object.defineProperty(window, "innerHeight", {
      configurable: true,
      value: 200,
    });
    fireEvent(window, new Event("resize"));
    await waitFor(() =>
      expect(screen.getByRole("dialog").getAttribute("data-task-scroll")).toBe(
        "task",
      ),
    );
    const labels = {
      "reset-password": "重置账号密码",
      "reset-mfa": "重置两步验证",
      delete: "删除账号",
      enable: "恢复账号",
    };
    if (action !== "enable") {
      fireEvent.click(screen.getByRole("combobox", { name: "账号操作" }));
      fireEvent.click(
        await screen.findByRole("option", { name: labels[action] }),
      );
      await screen.findByRole("button", { name: labels[action] });
    }
    if (action === "reset-password")
      fill("临时密码", "temporary-password-example");
    if (action === "delete") {
      const warning = within(screen.getByRole("dialog")).getByText(
        /彻底删除该账号及其用户配额/,
      ).parentElement!;
      expect(warning.textContent).toContain("不会保留任何“已退役”残留记录");
      expect(warning.textContent).toContain("登录用户名将立即释放");
      expect(warning.textContent).toContain("非托管节点");
      fill("输入登录名以确认删除账号", "target-login");
    }
    fill("操作原因", "Verified owner recovery");
    fill("管理员当前密码", "admin-current-password");
    fill("管理员验证器验证码", "123456");
    fireEvent.click(screen.getByRole("button", { name: labels[action] }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      action,
      reason: "Verified owner recovery",
      currentPassword: "admin-current-password",
      totp: "123456",
      ...(action === "reset-password"
        ? { newPassword: "temporary-password-example" }
        : {}),
    });
  },
);
it("preserves the reason but clears credentials after uncertain administrator recovery and requires confirmation before discarding it", async () => {
  const adminSession = {
    ...person,
    user: { ...person.user, id: "admin", role: "admin" },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) =>
      init?.method === "POST"
        ? json({ detail: "required audit unavailable" }, 500)
        : adminReadFallback(url, adminSession, [
            {
              id: "target",
              name: "Target",
              username: "target",
              role: "user",
              disabled: false,
              retired: false,
            },
          ]),
    ),
  );
  mountAdminUsers(adminSession);
  fireEvent.click(await screen.findByRole("button", { name: "管理 Target" }));
  fill("操作原因", "Keep this recovery reason");
  fill("管理员当前密码", "admin-current-password");
  fill("管理员验证器验证码", "123456");
  fireEvent.click(screen.getByRole("button", { name: "停用账号" }));
  await screen.findByText("安全操作结果尚未确认。请查看当前状态，不要直接重复提交。");
  expect((screen.getByLabelText("管理员当前密码") as HTMLInputElement).value).toBe("");
  expect((screen.getByLabelText("管理员验证器验证码") as HTMLInputElement).value).toBe("");
  expect((screen.getByLabelText("操作原因") as HTMLInputElement).value).toBe(
    "Keep this recovery reason",
  );
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  const confirmation = await screen.findByRole("alertdialog");
  fireEvent.click(
    within(confirmation).getByRole("button", { name: "继续编辑" }),
  );
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect((screen.getByLabelText("操作原因") as HTMLInputElement).value).toBe(
    "Keep this recovery reason",
  );
});

it("conceals the security draft on expired-session failure without retrying the password change", async () => {
  const { default: App } = await import("./App");
  let changes = 0;
  window.history.replaceState(null, "", "#account-security");
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      if (String(url).endsWith("/auth/password")) {
        changes++;
        return json({ detail: "session expired" }, 401);
      }
      if (String(url).endsWith("/auth/me"))
        return json({
          user: { id: "ordinary", name: "Ordinary", role: "user" },
          csrfToken: "fixture",
        });
      return json([]);
    }),
  );
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <App />
      </UIProviders>
    </QueryClientProvider>,
  );
  await screen.findByRole("heading", { name: "账号安全" });
  await openTab("登录与两步验证");
  fill("当前密码", "current-password");
  fill("新密码", "new-password-example");
  fill("确认新密码", "new-password-example");
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await screen.findByText("登录已过期，请重新登录");
  expect(screen.queryByRole("button", { name: "修改密码" })).toBeNull();
  expect(changes).toBe(1);
});


it("keeps account recovery Close focus after twice canceling a dirty reason", async () => {
  const adminSession = { ...person, user: { ...person.user, id: "admin", role: "admin" } };
  vi.stubGlobal("fetch", vi.fn(async (url) => adminReadFallback(url, adminSession, [{ id: "target", name: "Target", username: "target", role: "user", disabled: false, retired: false }])));
  mountAdminUsers(adminSession);
  await userEvent.click(await screen.findByRole("button", { name: "管理 Target" }));
  fill("操作原因", "Retained recovery reason");
  const dialog = screen.getByRole("dialog");
  const close = within(dialog).getByRole("button", { name: "关闭" });
  for (let attempt = 0; attempt < 2; attempt++) {
    await userEvent.click(close);
    const review = await screen.findByRole("alertdialog");
    await waitFor(() => expect(document.activeElement).toBe(within(review).getByRole("button", { name: "继续编辑" })));
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(close));
    expect((screen.getByLabelText("操作原因") as HTMLInputElement).value).toBe("Retained recovery reason");
  }
  expect(vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method && init.method !== "GET")).toEqual([]);
});

it("renders empty security records without empty list surfaces and refreshes real sessions", async () => {
  let sessions: unknown[] = [];
  const fetcher = vi.fn(async (url) =>
    json(String(url).includes("/auth/sessions") ? sessions : []),
  );
  vi.stubGlobal("fetch", fetcher);
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <AccountSecurityPage
          session={{
            user: { id: "admin", name: "Admin", role: "admin" },
            csrfToken: "csrf",
          }}
          onSessionChanged={() => {}}
          onSignedOut={() => {}}
        />
      </UIProviders>
    </QueryClientProvider>,
  );
  await openTab("活跃会话与隐私");
  await screen.findByText("没有有效会话。");
  expect(screen.queryByText("没有账号记录。")).toBeNull();
  const region = screen.getByRole("region", { name: "登录会话设置" });
  expect(within(region).queryByRole("list")).toBeNull();
  expect(
    within(region).getByRole("button", { name: "退出其他所有会话" }),
  ).toBeTruthy();
  sessions = [
    { id: "current", current: true, expiresAt: "2027-01-01T00:00:00Z" },
  ];
  await userEvent.click(
    within(region).getByRole("button", { name: "刷新会话" }),
  );
  await within(region).findByText("当前会话");
  expect(within(region).getByRole("list")).toBeTruthy();
  expect(
    within(region).getByRole("button", { name: "退出当前会话" }),
  ).toBeTruthy();
  expect(within(region).queryByText("没有有效会话。")).toBeNull();
});


// SOURCE-ONLY reconstruction: these new public UI cases have not been executed.
function fillPasswordAttempt() {
  fill("当前密码", "current-secret-example");
  fill("新密码", "new-secret-example");
  fill("确认新密码", "new-secret-example");
  fill("验证器验证码", "123456");
}
it.each([0, 409, 500, 200])("keeps an uncertain password outcome (%s) across remount, reads only and never silently unlocks resubmission", async (status) => {
  let writes = 0;
  let persistedAtDispatch = "";
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "POST") {
      writes++;
      persistedAtDispatch = sessionStorage.getItem("routeweaver.security-recovery.v1:person") || "";
      if (!status) throw new TypeError("response lost");
      return json({ detail: "response ownership changed" }, status);
    }
    return json([{ id: "current", current: true, expiresAt: "2027-01-01" }]);
  }));
  const first = mountSecurity();
  await openTab("登录与两步验证");
  fillPasswordAttempt();
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await screen.findByText("安全操作结果尚未确认。请查看当前状态，不要直接重复提交。");
  expect(first.changed).not.toHaveBeenCalled();
  expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("");
  expect((screen.getByLabelText("新密码") as HTMLInputElement).value).toBe("");
  expect((screen.getByLabelText("验证器验证码") as HTMLInputElement).value).toBe("");
  const metadata = JSON.parse(persistedAtDispatch);
  expect(Object.keys(metadata).sort()).toEqual(["action", "actor", "startedAt", "target"]);
  expect(metadata).toMatchObject({ action: "password", actor: "person", target: "person" });
  expect(persistedAtDispatch).not.toMatch(/current-secret|new-secret|123456|csrf|old/);
  cleanup(); client.clear();
  mountSecurity();
  await screen.findByText("安全操作结果尚未确认");
  fireEvent.click(screen.getByRole("button", { name: "查看当前状态" }));
  await screen.findByText("当前可见有效会话：1。");
  expect(writes).toBe(1);
  await openTab("登录与两步验证");
  expect((screen.getByRole("button", { name: "修改密码" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText(/关闭提醒不会取消原操作/)).toBeTruthy();
  expect(sessionStorage.getItem("routeweaver.security-recovery.v1:person")).toBe(persistedAtDispatch);
});
it("does not dispatch when recovery metadata cannot be saved", async () => {
  let writes = 0;
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "POST") writes++;
    return json([]);
  }));
  mountSecurity();
  await openTab("登录与两步验证");
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("storage denied"); });
  fillPasswordAttempt();
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await waitFor(() => expect(screen.getAllByText("无法保存安全操作记录，本次尚未提交。请检查浏览器会话存储。").length).toBeGreaterThan(0));
  expect(writes).toBe(0);
});
it("keeps an old actor's reminder private when switching accounts and ignores late success", async () => {
  let release!: (value: Response) => void;
  let writes = 0;
  const held = new Promise<Response>((resolve) => { release = resolve; });
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "POST") { writes++; return held; }
    return json([]);
  }));
  const task = mountSecurity();
  await openTab("登录与两步验证");
  fillPasswordAttempt();
  fireEvent.click(screen.getByRole("button", { name: "修改密码" }));
  await waitFor(() => expect(writes).toBe(1));
  task.rerender({ ...person, user: { ...person.user, id: "other-person" } });
  await act(async () => { release(json({ ...person, csrfToken: "rotated" })); await held; });
  expect(task.changed).not.toHaveBeenCalled();
  expect(screen.queryByText("安全操作结果尚未确认")).toBeNull();
  task.rerender(person);
  await screen.findByText("安全操作结果尚未确认");
  expect(writes).toBe(1);
});
it("treats a failed current-state read as inconclusive and keeps the write blocked", async () => {
  sessionStorage.setItem("routeweaver.security-recovery.v1:person", JSON.stringify({ actor: "person", target: "person", action: "password", startedAt: "2026-11-06T00:00:00Z" }));
  let writes = 0;
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "POST") writes++;
    return json({ detail: "not found" }, 404);
  }));
  mountSecurity();
  fireEvent.click(screen.getByRole("button", { name: "查看当前状态" }));
  await screen.findByText("无法读取当前状态。请确认登录和网络后再次查看；原操作仍未确认。");
  expect(screen.queryByRole("button", { name: "已查看状态，关闭提醒" })).toBeNull();
  await openTab("登录与两步验证");
  expect((screen.getByRole("button", { name: "修改密码" }) as HTMLButtonElement).disabled).toBe(true);
  expect(writes).toBe(0);
});

it("does not interpret incomplete account state as disabled or MFA being off", async () => {
  const adminSession = { ...person, user: { ...person.user, id: "admin", role: "admin" } };
  sessionStorage.setItem("routeweaver.security-recovery.v1:admin", JSON.stringify({ actor: "admin", target: "target", action: "reset-mfa", startedAt: "2026-11-06T00:00:00Z" }));
  vi.stubGlobal("fetch", vi.fn(async (url) => adminReadFallback(url, adminSession, [{ id: "target", name: "Target", username: "target" }])));
  mountAdminUsers(adminSession);
  fireEvent.click(await screen.findByRole("button", { name: "查看当前状态" }));
  await screen.findByText("无法读取当前状态。请确认登录和网络后再次查看；原操作仍未确认。");
  expect(screen.queryByText(/目标账号当前状态/)).toBeNull();
  expect(screen.queryByRole("button", { name: "已查看状态，关闭提醒" })).toBeNull();
});
it("requires explicit duplicate-action confirmation before dismissing a recovery reminder", async () => {
  sessionStorage.setItem("routeweaver.security-recovery.v1:person", JSON.stringify({ actor: "person", target: "person", action: "password", startedAt: "2026-11-06T00:00:00Z" }));
  vi.stubGlobal("fetch", vi.fn(async () => json([])));
  mountSecurity();
  fireEvent.click(screen.getByRole("button", { name: "查看当前状态" }));
  await screen.findByText("当前可见有效会话：0。");
  fireEvent.click(screen.getByRole("button", { name: "已查看状态，关闭提醒" }));
  const review = await screen.findByRole("alertdialog");
  expect(review.textContent).toContain("再次提交可能重复执行");
  fireEvent.click(within(review).getByRole("button", { name: "保留提醒" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  await openTab("登录与两步验证");
  expect((screen.getByRole("button", { name: "修改密码" }) as HTMLButtonElement).disabled).toBe(true);
});
it("blocks writes when persisted metadata belongs to another actor", async () => {
  sessionStorage.setItem("routeweaver.security-recovery.v1:person", JSON.stringify({ actor: "other", target: "other", action: "password", startedAt: "2026-11-06T00:00:00Z" }));
  vi.stubGlobal("fetch", vi.fn(async () => json([])));
  mountSecurity();
  await screen.findByText("无法读取安全操作记录。请恢复浏览器会话存储后重新检查操作记录；暂不提交新的安全操作。");
  await openTab("登录与两步验证");
  expect((screen.getByRole("button", { name: "修改密码" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByText(/目标标识：other/)).toBeNull();
});


it.each([
  ["password", "switch"], ["password", "unmount"],
  ["revoke-others", "switch"], ["revoke-others", "unmount"],
] as const)("does not dispatch %s when its form is removed during validation (%s)", async (operation, departure) => {
  const writes: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url, init) => {
    if (init?.method && init.method !== "GET") writes.push(String(url));
    return json([]);
  }));
  const task = mountSecurity();
  let button: HTMLElement;
  if (operation === "password") {
    await openTab("登录与两步验证");
    fillPasswordAttempt();
    button = screen.getByRole("button", { name: "修改密码" });
  } else {
    await openTab("活跃会话与隐私");
    fireEvent.click(screen.getByRole("button", { name: "退出其他所有会话" }));
    const dialog = await screen.findByRole("dialog", { name: "退出其他所有会话" });
    fill("验证当前密码", "current-secret-example");
    fill("退出其他会话的验证码", "123456");
    button = within(dialog).getByRole("button", { name: "确认退出其他会话" });
  }
  const formId = button.getAttribute("form");
  const form = button.closest("form") || (formId ? document.getElementById(formId) : null);
  expect(form).not.toBeNull();
  // Native form submit starts asynchronous validation. Remove the owning task
  // in the same event turn, before promise-based validation can finish.
  await act(async () => {
    fireEvent.submit(form!);
    if (departure === "switch") flushSync(() => task.rerender({ ...person, user: { ...person.user, id: "next-person" } }));
    else cleanup();
  });
  expect(writes).toEqual([]);
  expect(sessionStorage.getItem("routeweaver.security-recovery.v1:person")).toBeNull();
  expect(sessionStorage.getItem("routeweaver.security-recovery.v1:next-person")).toBeNull();
  if (departure === "switch") {
    expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("");
    expect(screen.queryByText("安全操作结果尚未确认")).toBeNull();
  }
});
it("keeps unknown revoke-other outcome across remount without repeating the write", async () => {
  let writes = 0;
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "POST") { writes++; throw new TypeError("lost response"); }
    return json([]);
  }));
  mountSecurity();
  await openTab("活跃会话与隐私");
  fireEvent.click(screen.getByRole("button", { name: "退出其他所有会话" }));
  const dialog = await screen.findByRole("dialog", { name: "退出其他所有会话" });
  fill("验证当前密码", "current-secret-example");
  fill("退出其他会话的验证码", "123456");
  fireEvent.click(within(dialog).getByRole("button", { name: "确认退出其他会话" }));
  await screen.findByText("安全操作结果尚未确认。请查看当前状态，不要直接重复提交。");
  expect((screen.getByLabelText("验证当前密码") as HTMLInputElement).value).toBe("");
  expect((screen.getByLabelText("退出其他会话的验证码") as HTMLInputElement).value).toBe("");
  cleanup(); client.clear();
  mountSecurity();
  await screen.findByText("安全操作结果尚未确认");
  fireEvent.click(screen.getByRole("button", { name: "查看当前状态" }));
  await screen.findByText("当前可见有效会话：0。");
  await openTab("活跃会话与隐私");
  expect((screen.getByRole("button", { name: "退出其他所有会话" }) as HTMLButtonElement).disabled).toBe(true);
  expect(writes).toBe(1);
});
it("retains an unknown administrator operation after closing its task and remounting without treating current state as completion", async () => {
  const admin = { ...person, user: { ...person.user, id: "admin", role: "admin" } };
  let writes = 0;
  const target = { id: "target", name: "Target", username: "target", role: "user", disabled: false, retired: false, mfaEnabled: false, passwordChangeRequired: false };
  vi.stubGlobal("fetch", vi.fn(async (url, init) => {
    if (init?.method === "POST") { writes++; target.disabled = true; throw new TypeError("lost response"); }
    return adminReadFallback(url, admin, [target]);
  }));
  mountAdminUsers(admin);
  fireEvent.click(await screen.findByRole("button", { name: "管理 Target" }));
  fill("操作原因", "Owner requested disable");
  fill("管理员当前密码", "admin-secret-example");
  fill("管理员验证器验证码", "123456");
  fireEvent.click(screen.getByRole("button", { name: "停用账号" }));
  await screen.findByText("安全操作结果尚未确认。请查看当前状态，不要直接重复提交。");
  expect((screen.getByLabelText("管理员当前密码") as HTMLInputElement).value).toBe("");
  cleanup(); client.clear();
  mountAdminUsers(admin);
  await screen.findByText("安全操作结果尚未确认");
  fireEvent.click(await screen.findByRole("button", { name: "查看当前状态" }));
  await screen.findByText("目标账号当前状态：已停用；未启用两步验证；未要求更换密码。");
  expect(screen.getByText(/当前状态不能证明上次操作是否完成/)).toBeTruthy();
  expect((screen.getByRole("button", { name: "管理 Target" }) as HTMLButtonElement).disabled).toBe(true);
  expect(writes).toBe(1);
});

it("names each account password reveal and toggles only the chosen field by keyboard", async () => {
  const writes: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url, init) => {
    if (init?.method && init.method !== "GET") writes.push(`${init.method} ${url}`);
    return json([]);
  }));
  mountSecurity();
  await openTab("登录与两步验证");
  const authControls = [
    ["当前密码", "当前密码"],
    ["新密码", "新密码"],
    ["确认新密码", "确认新密码"],
  ];
  const user = userEvent.setup();
  for (const [label, revealLabel] of authControls) {
    const field = screen.getByLabelText(label, { exact: true });
    fill(label, "synthetic-private-password");
    field.focus();
    await user.tab();
    const show = screen.getByRole("button", { name: `显示${revealLabel}` });
    expect(document.activeElement).toBe(show);
    await user.keyboard("{Enter}");
    expect(field.getAttribute("type")).toBe("text");
    expect(show.getAttribute("aria-label")).toBe(`隐藏${revealLabel}`);
    expect(show.getAttribute("aria-pressed")).toBe("true");
    for (const [other] of authControls.filter(([candidate]) => candidate !== label))
      expect(screen.getByLabelText(other, { exact: true }).getAttribute("type")).toBe("password");
    expect(document.activeElement).toBe(show);
    await user.keyboard(" ");
    expect(field.getAttribute("type")).toBe("password");
    expect(show.getAttribute("aria-pressed")).toBe("false");
    expect(field).toHaveProperty("value", "synthetic-private-password");
  }
  await openTab("活跃会话与隐私");
  fireEvent.click(screen.getByRole("button", { name: "退出其他所有会话" }));
  await screen.findByRole("dialog", { name: "退出其他所有会话" });
  const revokeField = screen.getByLabelText("验证当前密码", { exact: true });
  fill("验证当前密码", "synthetic-private-password");
  revokeField.focus();
  await user.tab();
  const revokeShow = screen.getByRole("button", { name: "显示退出其他会话的验证密码" });
  expect(document.activeElement).toBe(revokeShow);
  await user.keyboard("{Enter}");
  expect(revokeField.getAttribute("type")).toBe("text");
  expect(revokeShow.getAttribute("aria-label")).toBe("隐藏退出其他会话的验证密码");
  expect(revokeShow.getAttribute("aria-pressed")).toBe("true");
  await user.keyboard(" ");
  expect(revokeField.getAttribute("type")).toBe("password");
  expect(revokeShow.getAttribute("aria-pressed")).toBe("false");
  expect(writes).toEqual([]);
});

it("separates the target temporary password reveal from administrator authentication", async () => {
  const adminSession = { ...person, user: { ...person.user, id: "admin", role: "admin" } };
  const writes: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url, init) => {
    if (init?.method && init.method !== "GET") writes.push(`${init.method} ${url}`);
    return adminReadFallback(url, adminSession, [{ id: "target", name: "Target", username: "target", role: "user", disabled: false, retired: false, mfaEnabled: false }]);
  }));
  mountAdminUsers(adminSession);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "管理 Target" }));
  const dialog = within(screen.getByRole("dialog"));
  await user.click(dialog.getByRole("combobox", { name: "账号操作" }));
  await user.click(await screen.findByRole("option", { name: "重置账号密码" }));
  const temporary = dialog.getByLabelText("临时密码", { exact: true });
  const ownPassword = dialog.getByLabelText("管理员当前密码", { exact: true });
  temporary.focus();
  await user.tab();
  const revealTemporary = dialog.getByRole("button", { name: "显示临时密码" });
  expect(document.activeElement).toBe(revealTemporary);
  await user.keyboard("{Enter}");
  expect(temporary.getAttribute("type")).toBe("text");
  expect(ownPassword.getAttribute("type")).toBe("password");
  await user.keyboard(" ");
  expect(temporary.getAttribute("type")).toBe("password");
  ownPassword.focus();
  await user.tab();
  const revealOwn = dialog.getByRole("button", { name: "显示管理员当前密码" });
  expect(document.activeElement).toBe(revealOwn);
  await user.keyboard("{Enter}");
  expect(ownPassword.getAttribute("type")).toBe("text");
  expect(temporary.getAttribute("type")).toBe("password");
  expect(revealOwn.getAttribute("aria-label")).toBe("隐藏管理员当前密码");
  await user.keyboard(" ");
  expect(ownPassword.getAttribute("type")).toBe("password");
  expect(writes).toEqual([]);
});


it("lets a user update display name without password friction and requires step-up credentials when changing username", async () => {
  const initialSession = {
    user: { id: "person", name: "Person", username: "person_old", role: "user", mfaEnabled: true },
    csrfToken: "csrf-1",
  };
  const writes: Array<{ url: string; body: unknown }> = [];
  let attempt = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      if (init?.method === "POST" && String(url) === "/api/auth/profile") {
        const body = JSON.parse(String(init.body));
        writes.push({ url: String(url), body });
        attempt++;
        if (attempt === 2) return json({ detail: "username unavailable" }, 409);
        return json({
          user: { ...initialSession.user, name: body.name, username: body.username },
          csrfToken: `csrf-${attempt + 1}`,
        });
      }
      return json([]);
    }),
  );
  const task = mountSecurity(initialSession);
  fill("显示名称", "Person Renamed");
  expect(screen.queryByLabelText("验证当前密码（修改登录名）")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    url: "/api/auth/profile",
    body: { name: "Person Renamed", username: "person_old" },
  });
  expect(task.changed).toHaveBeenLastCalledWith({
    user: { ...initialSession.user, name: "Person Renamed", username: "person_old" },
    csrfToken: "csrf-2",
  });

  task.rerender({
    user: { ...initialSession.user, name: "Person Renamed", username: "person_old" },
    csrfToken: "csrf-2",
  });
  fill("登录用户名", "taken_handle");
  await screen.findByLabelText("验证当前密码（修改登录名）");
  fill("验证当前密码（修改登录名）", "current-secret-123");
  fill("两步验证码（修改登录名）", "123456");
  fireEvent.click(screen.getByRole("button", { name: "保存资料" }));
  await screen.findByText("该登录用户名已被占用，请更换后重试。");

  fill("登录用户名", "person_new");
  fill("验证当前密码（修改登录名）", "current-secret-123");
  fill("两步验证码（修改登录名）", "654321");
  fireEvent.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect(writes).toHaveLength(3));
  expect(writes[2]).toEqual({
    url: "/api/auth/profile",
    body: {
      name: "Person Renamed",
      username: "person_new",
      currentPassword: "current-secret-123",
      totp: "654321",
    },
  });
});

it("lets any enrolled user disable their own two-factor verification with password and fresh TOTP", async () => {
  const enrolledSession = {
    user: { id: "ordinary", name: "Ordinary", username: "ordinary", role: "user", mfaEnabled: true },
    csrfToken: "csrf-mfa-on",
  };
  const updatedSession = {
    user: { ...enrolledSession.user, mfaEnabled: false },
    csrfToken: "csrf-mfa-off",
  };
  let currentSession = enrolledSession;
  const writes: Array<{ url: string; body: unknown }> = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const s = String(url);
      if (init?.method === "POST" && s === "/api/auth/mfa/disable") {
        writes.push({ url: s, body: JSON.parse(String(init.body)) });
        currentSession = updatedSession;
        return json(updatedSession);
      }
      if (s.endsWith("/auth/me")) return json(currentSession);
      return json([]);
    }),
  );
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <SessionBoundary login={() => null}>
          <SecuritySettings />
        </SessionBoundary>
      </UIProviders>
    </QueryClientProvider>,
  );
  fireEvent.click(await screen.findByRole("button", { name: "关闭两步验证" }));
  fireEvent.change(await screen.findByLabelText("验证当前密码（关闭两步验证）"), {
    target: { value: "ordinary-password-123" },
  });
  fireEvent.change(screen.getByLabelText("验证器 6 位验证码"), {
    target: { value: "246810" },
  });
  fireEvent.click(screen.getByRole("button", { name: "确认关闭两步验证" }));
  await screen.findByRole("button", { name: "设置两步验证" });
  expect(writes).toEqual([
    {
      url: "/api/auth/mfa/disable",
      body: { currentPassword: "ordinary-password-123", totp: "246810" },
    },
  ]);
});

it("supports direct login account creation and complete quota-only user deletion on UsersPage", async () => {
  const adminSession = {
    user: { id: "admin", name: "Admin", username: "admin", role: "admin", mfaEnabled: false },
    csrfToken: "csrf-admin",
  };
  const writes: Array<{ url: string; body: unknown }> = [];
  let users = [{ id: "quota-u1", name: "Quota Subject", enabled: true, quotaBytes: 0, usedBytes: 0 }];
  let accounts: any[] = [{ id: "admin", name: "Admin", username: "admin", role: "admin", disabled: false, retired: false, mfaEnabled: false }];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const s = String(url);
      if (init?.method === "POST" && s === "/api/admin/accounts") {
        const body = JSON.parse(String(init.body));
        writes.push({ url: s, body });
        const created = { id: "new-acc", name: body.name, username: body.username, role: body.role, disabled: false, retired: false, mfaEnabled: false, passwordChangeRequired: body.passwordChangeRequired };
        accounts = [...accounts, created];
        users = [...users, { id: "new-acc", name: body.name, enabled: true, quotaBytes: 0, usedBytes: 0 }];
        return json(created, 201);
      }
      if (init?.method === "POST" && s === "/api/admin/users/quota-u1/purge") {
        writes.push({ url: s, body: JSON.parse(String(init.body)) });
        users = users.filter((u) => u.id !== "quota-u1");
        return json({ id: "quota-u1", deleted: true });
      }
      if (s.endsWith("/auth/me")) return json(adminSession);
      if (s.endsWith("/api/state")) return json({ users, nodes: [], routes: [], revisions: [], capabilities: [] });
      if (s.endsWith("/admin/accounts")) return json(accounts);
      return json([]);
    }),
  );
  mountAdminUsers(adminSession);
  await userEvent.click(await screen.findByRole("button", { name: "新建账号" }));
  const createDialog = within(await screen.findByRole("dialog", { name: "新建登录账号" }));
  fireEvent.change(createDialog.getByLabelText("显示名称"), { target: { value: "New Member" } });
  fireEvent.change(createDialog.getByLabelText("登录用户名"), { target: { value: "new_member" } });
  fireEvent.change(createDialog.getByLabelText("初始密码"), { target: { value: "initial-secret-123" } });
  await userEvent.click(createDialog.getByRole("button", { name: "创建账号" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toEqual({
    url: "/api/admin/accounts",
    body: {
      name: "New Member",
      username: "new_member",
      password: "initial-secret-123",
      role: "user",
      passwordChangeRequired: false,
    },
  });
  await screen.findByText("@new_member");

  await userEvent.click(screen.getByRole("button", { name: "更多操作 Quota Subject" }));
  await userEvent.click(await screen.findByRole("menuitem", { name: "删除用户 Quota Subject" }));
  const confirmDialog = within(await screen.findByRole("alertdialog", { name: "彻底删除用户「Quota Subject」？" }));
  await userEvent.click(confirmDialog.getByRole("button", { name: "彻底删除" }));
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]).toEqual({ url: "/api/admin/users/quota-u1/purge", body: {} });
  await waitFor(() => expect(screen.queryByText("Quota Subject")).toBeNull());
});
