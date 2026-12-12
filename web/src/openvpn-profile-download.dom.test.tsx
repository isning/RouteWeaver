// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { SubscriptionsPage } from "./Subscriptions";
import { UIProviders } from "./ui-patterns/providers";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

it("offers a user-owned imported OpenVPN profile as a downloadable .ovpn file", async () => {
  const profile = {
    id: "saved-profile",
    name: "Travel",
    ir: {
      endpoints: [{
        id: "openvpn-node",
        name: "Office VPN",
        origin: "imported",
        connection: { protocol: "openvpn", host: "vpn.example", port: 1194 },
      }],
    },
  };
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    const path = url.replace(/^.*\/api/, "");
    const value = path === "/me/profiles" ? [profile]
      : path === "/me/overview" ? { status: "active", routes: [] }
        : path === "/me/outputs/independent" ? { items: [] }
          : [];
    return Response.json(value);
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  try {
    render(<QueryClientProvider client={client}><UIProviders><SubscriptionsPage view="profiles" /></UIProviders></QueryClientProvider>);
    const link = await screen.findByRole("link", { name: "下载 .ovpn" });
    expect(link.getAttribute("href")).toBe("/api/me/profiles/saved-profile/openvpn-endpoints/openvpn-node/download");
    expect(link.hasAttribute("download")).toBe(true);
  } finally {
    client.clear();
  }
});
