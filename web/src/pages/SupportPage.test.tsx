/**
 * "Attend computers" (/support): unit tests against a stubbed supportApi plus one
 * integration test through the real router + MSW as a regular (non-admin) user.
 */
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { setupServer } from "msw/node";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";
import { supportApi, type SupportDevice, type SupportDevicePage, type SupportDeviceQuery } from "@/api/support";
import { initI18n } from "@/i18n";
import { createQueryClient } from "@/lib/query";
import { ThemeProvider } from "@/lib/theme-provider";
import * as db from "@/mocks/data";
import { handlers } from "@/mocks/handlers";
import { SUPPORT_PAGE_SIZE, SupportPage } from "@/pages/SupportPage";
import { takeConnectIntent } from "@/pages/webclient/connectIntent";
import { createAppRouter } from "@/router";

vi.setConfig({ testTimeout: 20_000 });

beforeAll(() => {
  localStorage.setItem("rdpanel-lang", "en");
  initI18n();
});

const GROUPS = [
  { id: 1, name: "Cibox", count: 2 },
  { id: 2, name: "MEDAL", count: 1 },
];

function device(id: string, extra: Partial<SupportDevice> = {}): SupportDevice {
  return { rustdesk_id: id, alias: "", hostname: "", device_group: null, online: true, ...extra } as SupportDevice;
}

function pageOf(items: SupportDevice[], extra: Partial<SupportDevicePage> = {}): SupportDevicePage {
  return { items, total: items.length, page: 1, page_size: SUPPORT_PAGE_SIZE, groups: GROUPS, ungrouped: 1, ...extra } as SupportDevicePage;
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 } } });
  render(
    <QueryClientProvider client={qc}>
      <SupportPage />
    </QueryClientProvider>,
  );
}

const lastQuery = (spy: { mock: { calls: unknown[][] } }) => spy.mock.calls.at(-1)?.[0] as SupportDeviceQuery;

describe("SupportPage", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    document.querySelector("base")?.remove();
  });

  it("lists devices with company options and connects under /acesso-remoto", async () => {
    document.head.insertAdjacentHTML("afterbegin", '<base href="/acesso-remoto/">');
    const spy = vi.spyOn(supportApi, "devices").mockResolvedValue(
      pageOf([
        device("111", { alias: "Recepção", hostname: "PC-REC", device_group: { id: 1, name: "Cibox" } }),
        device("222", { hostname: "SRV-01", online: false, device_group: { id: 2, name: "MEDAL" } }),
        device("333"),
      ]),
    );
    const open = vi.spyOn(window, "open").mockReturnValue({} as Window);
    renderPage();

    const list = await screen.findByRole("list", { name: "Attend computers" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    // Name falls back alias → hostname → id; company falls back to "No company".
    expect(within(list).getByText("Recepção")).toBeInTheDocument();
    expect(within(list).getByText("PC-REC")).toBeInTheDocument();
    expect(within(list).getByText("SRV-01")).toBeInTheDocument();
    expect(within(list).getAllByText("333").length).toBeGreaterThan(0);
    expect(within(list).getByText("· No company")).toBeInTheDocument();
    expect(lastQuery(spy)).toEqual({ page: 1, page_size: SUPPORT_PAGE_SIZE });

    const company = screen.getByRole("combobox", { name: "Company" });
    expect(within(company).getAllByRole("option").map((o) => o.textContent)).toEqual([
      "All companies",
      "Cibox (2)",
      "MEDAL (1)",
      "No company (1)",
    ]);

    expect(screen.getAllByRole("link", { name: "Type an ID" })[0]).toHaveAttribute("href", "/acesso-remoto/connect");
    await userEvent.click(screen.getByRole("button", { name: "Connect to Recepção" }));
    expect(open).toHaveBeenCalledWith("/acesso-remoto/connect?id=111", "_blank");
    expect(takeConnectIntent("111")).toBe(true);
  });

  it("sends company, status and debounced search filters and resets to page 1", async () => {
    const spy = vi.spyOn(supportApi, "devices").mockImplementation(async (q) =>
      pageOf([device("111", { alias: "A" })], { total: 60, page: q.page ?? 1 }),
    );
    renderPage();
    await screen.findByText("Page 1 of 3 · 60 computers");

    await userEvent.click(screen.getByRole("button", { name: "Next" }));
    await screen.findByText("Page 2 of 3 · 60 computers");
    expect(lastQuery(spy)).toEqual({ page: 2, page_size: SUPPORT_PAGE_SIZE });

    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Company" }), "1");
    await waitFor(() => expect(lastQuery(spy)).toEqual({ page: 1, page_size: SUPPORT_PAGE_SIZE, device_group: "1" }));

    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Company" }), "none");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Status" }), "false");
    await waitFor(() =>
      expect(lastQuery(spy)).toEqual({ page: 1, page_size: SUPPORT_PAGE_SIZE, device_group: "none", online: false }),
    );

    await userEvent.type(screen.getByRole("searchbox", { name: "Search computers" }), "  rec ");
    await waitFor(() =>
      expect(lastQuery(spy)).toEqual({ page: 1, page_size: SUPPORT_PAGE_SIZE, device_group: "none", online: false, q: "rec" }),
    );
  });

  it("disables Previous on the first page and Next on the last page", async () => {
    vi.spyOn(supportApi, "devices").mockImplementation(async (q) =>
      pageOf([device(`p${q.page}`)], { total: 30, page: q.page ?? 1 }),
    );
    renderPage();
    await screen.findByText("Page 1 of 2 · 30 computers");
    expect(screen.getByRole("button", { name: "Previous" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();

    await userEvent.click(screen.getByRole("button", { name: "Next" }));
    await screen.findByText("Page 2 of 2 · 30 computers");
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Previous" })).toBeEnabled();
  });

  it("keeps the previous list visible but inert while a new filter loads", async () => {
    const pending = deferred<SupportDevicePage>();
    vi.spyOn(supportApi, "devices").mockImplementation((q) =>
      q.device_group ? pending.promise : Promise.resolve(pageOf([device("old", { alias: "Old PC" })], { total: 60 })),
    );
    const open = vi.spyOn(window, "open").mockReturnValue({} as Window);
    renderPage();
    await screen.findByText("Page 1 of 3 · 60 computers");

    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Company" }), "2");
    const list = screen.getByRole("list", { name: "Attend computers" });
    await waitFor(() => expect(list).toHaveAttribute("aria-busy", "true"));
    // Old rows stay on screen (no skeleton flash) but cannot be acted on.
    expect(within(list).getByText("Old PC")).toBeInTheDocument();
    const connect = screen.getByRole("button", { name: "Connect to Old PC" });
    expect(connect).toBeDisabled();
    await userEvent.click(connect);
    expect(open).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Previous" })).toBeDisabled();

    pending.resolve(pageOf([device("new", { alias: "New PC", device_group: { id: 2, name: "MEDAL" } })]));
    await screen.findByText("New PC");
    expect(screen.queryByText("Old PC")).not.toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Attend computers" })).toHaveAttribute("aria-busy", "false");
    expect(screen.getByRole("button", { name: "Connect to New PC" })).toBeEnabled();
  });

  it("shows the empty state, with a different title when filters are active", async () => {
    vi.spyOn(supportApi, "devices").mockResolvedValue(pageOf([], { groups: [], ungrouped: 0 }));
    renderPage();
    expect(await screen.findByText("No computers available to you yet")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Type an ID" })).toHaveLength(2);
    expect(screen.queryByText(/Page \d+ of/)).not.toBeInTheDocument();

    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Status" }), "true");
    expect(await screen.findByText("No computers match these filters")).toBeInTheDocument();
  });

  it("shows an error with Retry and recovers", async () => {
    const spy = vi
      .spyOn(supportApi, "devices")
      .mockRejectedValueOnce(new ApiError(500, "internal", "database is locked"))
      .mockResolvedValue(pageOf([device("111", { alias: "Back online" })]));
    renderPage();

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("Could not load data")).toBeInTheDocument();
    await userEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("Back online")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(spy).toHaveBeenCalledTimes(2);
  });
});

describe("SupportPage as a regular user (router + MSW)", () => {
  const server = setupServer(...handlers);

  beforeAll(() => {
    document.cookie = "rdpanel_csrf=mock-csrf; path=/";
    server.listen({ onUnhandledRequest: "error" });
    // Node's fetch rejects relative URLs; resolve them against the jsdom origin.
    const patched = globalThis.fetch;
    vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" && input.startsWith("/") ? new URL(input, window.location.origin) : input;
      if (init && "signal" in init) {
        const { signal: _s, ...rest } = init;
        return patched(url, rest);
      }
      return patched(url, init);
    });
  });
  beforeEach(() => localStorage.setItem("rdpanel-mock-user", "2"));
  afterEach(() => server.resetHandlers());
  afterAll(() => {
    server.close();
    vi.unstubAllGlobals();
  });

  it("opens /support and lists only the devices the user may reach", async () => {
    const qc = createQueryClient();
    qc.setDefaultOptions({ queries: { retry: false, staleTime: 0 } });
    const router = createAppRouter(qc, createMemoryHistory({ initialEntries: ["/support"] }));
    render(
      <ThemeProvider>
        <QueryClientProvider client={qc}>
          <RouterProvider router={router} />
        </QueryClientProvider>
      </ThemeProvider>,
    );

    const own = db.devices.filter((d) => d.owner_user_id === 2);
    expect(own.length).toBeGreaterThan(0);
    const list = await screen.findByRole("list", { name: "Attend computers" }, { timeout: 10_000 });
    expect(router.state.location.pathname).toBe("/support");
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(Math.min(own.length, SUPPORT_PAGE_SIZE));
    const ownIds = new Set(own.map((d) => d.rustdesk_id));
    for (const row of rows) {
      expect([...ownIds].some((id) => row.textContent?.includes(id))).toBe(true);
    }
  });
});
