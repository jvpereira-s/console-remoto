import { markConnectIntent, openWebClient, takeConnectIntent, webClientHome, webClientUrl } from "./connectIntent";

describe("connect intent", () => {
  beforeEach(() => localStorage.clear());

  it("lets the panel's own link connect once", () => {
    markConnectIntent("123456789", 1000);
    expect(takeConnectIntent("123456789", 2000)).toBe(true);
    expect(takeConnectIntent("123456789", 2000)).toBe(false); // used up
  });

  it("refuses an outside link: no intent, another id or an old one", () => {
    expect(takeConnectIntent("123456789")).toBe(false);
    markConnectIntent("111", 1000);
    expect(takeConnectIntent("222", 2000)).toBe(false);
    markConnectIntent("111", 1000);
    expect(takeConnectIntent("111", 1000 + 61_000)).toBe(false);
  });
});

describe("web client links", () => {
  afterEach(() => {
    document.querySelector("base")?.remove();
    vi.restoreAllMocks();
    localStorage.clear();
  });

  it("builds root links for desktop, files and terminal", () => {
    expect(webClientUrl("123 456")).toBe("/connect?id=123%20456");
    expect(webClientUrl("1", "files")).toBe("/connect?id=1&mode=files");
    expect(webClientUrl("1", "terminal")).toBe("/connect?id=1&mode=terminal");
    expect(webClientHome()).toBe("/connect");
  });

  it("keeps the deployment prefix", () => {
    document.head.insertAdjacentHTML("afterbegin", '<base href="/acesso-remoto/">');
    expect(webClientUrl("1")).toBe("/acesso-remoto/connect?id=1");
    expect(webClientUrl("1", "files")).toBe("/acesso-remoto/connect?id=1&mode=files");
    expect(webClientUrl("1", "terminal")).toBe("/acesso-remoto/connect?id=1&mode=terminal");
    expect(webClientHome()).toBe("/acesso-remoto/connect");
  });

  it("opens a new tab under the prefix and records the intent", () => {
    document.head.insertAdjacentHTML("afterbegin", '<base href="/acesso-remoto/">');
    const open = vi.spyOn(window, "open").mockReturnValue({} as Window);
    expect(openWebClient("42", "terminal")).toBe("/acesso-remoto/connect?id=42&mode=terminal");
    expect(open).toHaveBeenCalledWith("/acesso-remoto/connect?id=42&mode=terminal", "_blank");
    expect(takeConnectIntent("42")).toBe(true);
  });
});
