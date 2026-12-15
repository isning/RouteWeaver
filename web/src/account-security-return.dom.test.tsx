// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { act, cleanup, render, screen, within, waitFor, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import { AccountSecurityPage } from "./AccountSecurity";
import { SessionBoundary } from "./SessionBoundary";
import { UsersPage } from "./UsersManagement";
import { setCSRF, setToken } from "./api";

const json = (body: unknown) =>
  new Response(JSON.stringify(body), {
    headers: { "Content-Type": "application/json" },
  });
let client: QueryClient;
afterEach(() => {
  cleanup();
  client?.clear();
  sessionStorage.clear();
  setCSRF("");
  setToken("");
  vi.unstubAllGlobals();
});

function mountPersonal() {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <AccountSecurityPage
          session={{
            user: { id: "owner", name: "Owner", username: "owner", role: "user" },
            csrfToken: "fixture",
          }}
          onSessionChanged={() => {}}
          onSignedOut={() => {}}
        />
      </UIProviders>
    </QueryClientProvider>,
  );
}

function mountAdminUsers() {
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

it("returns a revoked non-current session to a surviving non-destructive control", async () => {
  let removed = false;
  const writes: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url === "/api/auth/sessions/other" && init?.method === "DELETE") {
        writes.push(url);
        removed = true;
        return json({ current: false });
      }
      if (init?.method && init.method !== "GET")
        throw new Error("Unexpected write");
      if (url === "/api/auth/sessions")
        return json(
          removed
            ? []
            : [{ id: "other", current: false, expiresAt: "2027-01-01T00:00:00Z" }],
        );
      return json([]);
    }),
  );
  mountPersonal();
  await userEvent.click(await screen.findByRole("tab", { name: "活跃会话与隐私" }));
  await userEvent.click(await screen.findByRole("button", { name: "退出此会话" }));
  await userEvent.click(
    within(screen.getByRole("alertdialog")).getByRole("button", {
      name: "退出会话",
    }),
  );
  await screen.findByText("没有有效会话。");
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  await waitFor(() =>
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "刷新会话" }),
    ),
  );
  expect(writes).toEqual(["/api/auth/sessions/other"]);
});

it.each(["surviving-control", "new-control", "navigation"] as const)(
  "preserves the %s focus owner across delayed account deletion refresh without leaving retired tombstones",
  async (mode) => {
    let deleted = false;
    let deliver!: () => void;
    const target = {
      id: "target",
      username: "target-login",
      name: "Target",
      role: "user",
      retired: false,
      disabled: false,
      mfaEnabled: false,
    };
    const writes: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        if (
          url === "/api/admin/accounts/target/security" &&
          init?.method === "POST"
        ) {
          writes.push(url);
          deleted = true;
          return json({ id: "target", deleted: true });
        }
        if (init?.method && init.method !== "GET")
          throw new Error("Unexpected write");
        if (url === "/api/auth/me")
          return json({
            user: { id: "owner", name: "Owner", role: "admin" },
            csrfToken: "fixture",
          });
        if (url === "/api/state")
          return json({
            users: [],
            nodes: [],
            routes: [],
            revisions: [],
            capabilities: [],
          });
        if (url === "/api/admin/accounts")
          return deleted
            ? new Promise<Response>((resolve) => {
                deliver = () => resolve(json([]));
              })
            : json([target]);
        return json([]);
      }),
    );
    const rendered = mountAdminUsers();
    const opener = await screen.findByRole("button", { name: "管理 Target" });
    await userEvent.click(opener);
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "取消" }),
    );
    await waitFor(() => expect(document.activeElement).toBe(opener));
    await userEvent.click(opener);
    const dialog = within(
      screen.getByRole("dialog", { name: "管理 Target 的账号" }),
    );
    await userEvent.click(dialog.getByRole("combobox", { name: "账号操作" }));
    await userEvent.click(screen.getByRole("option", { name: "删除账号" }));
    fireEvent.change(dialog.getByLabelText("输入登录名以确认删除账号"), {
      target: { value: "target-login" },
    });
    fireEvent.change(dialog.getByLabelText("操作原因"), {
      target: { value: "User requested complete account deletion" },
    });
    fireEvent.change(dialog.getByLabelText("管理员当前密码"), {
      target: { value: "synthetic-password" },
    });
    await userEvent.click(dialog.getByRole("button", { name: "删除账号" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(deliver).toBeTypeOf("function"));
    expect(screen.queryByText("Target")).toBeNull();
    expect(screen.queryByText("已永久退役")).toBeNull();
    const fallbackButton = screen.getByRole("button", { name: "刷新用户" });
    await waitFor(() => expect(document.activeElement).toBe(fallbackButton));
    let next: HTMLElement | undefined;
    if (mode === "new-control") {
      next = within(screen.getByRole("banner")).getByRole("button", { name: "新建账号" });
      next.focus();
    } else if (mode === "navigation") {
      rendered.unmount();
      render(<button>下一页操作</button>);
      next = screen.getByRole("button", { name: "下一页操作" });
      next.focus();
    }
    await act(async () => deliver());
    if (mode !== "navigation") await screen.findByRole("heading", { name: "暂无用户" });
    await waitFor(() =>
      expect(document.activeElement).toBe(next || fallbackButton),
    );
    expect(writes).toEqual(["/api/admin/accounts/target/security"]);
  },
);
