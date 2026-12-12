// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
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
  const fetched: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    const path = url.replace(/^.*\/api/, "");
    fetched.push(path);
    if (path.endsWith("/download")) {
      return new Response("client\n", { status: 200, headers: { "Content-Type": "application/x-openvpn-profile" } });
    }
    const value = path === "/me/profiles" ? [profile]
      : path === "/me/overview" ? { status: "active", routes: [] }
        : path === "/me/outputs/independent" ? { items: [] }
          : [];
    return Response.json(value);
  }));
  const createObjectURL = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:ovpn");
  const revokeObjectURL = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  try {
    render(<QueryClientProvider client={client}><UIProviders><SubscriptionsPage view="profiles" /></UIProviders></QueryClientProvider>);
    const button = await screen.findByRole("button", { name: "下载 .ovpn" });
    fireEvent.click(button);
    await waitFor(() => expect(fetched).toContain("/me/profiles/saved-profile/openvpn-endpoints/openvpn-node/download"));
    expect(createObjectURL).toHaveBeenCalled();
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:ovpn");
  } finally {
    createObjectURL.mockRestore();
    revokeObjectURL.mockRestore();
    client.clear();
  }
});
