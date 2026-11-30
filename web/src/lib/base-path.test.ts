import { basePath, panelPath } from "./base-path";

afterEach(() => document.querySelector("base")?.remove());

describe("runtime deployment path", () => {
  it("keeps root deployments unchanged", () => {
    expect(basePath()).toBe("");
    expect(panelPath("/api/v1/admin")).toBe("/api/v1/admin");
  });
  it("scopes API, assets, full page redirects and websockets once", () => {
    document.head.insertAdjacentHTML("afterbegin", '<base href="/acesso-remoto/">');
    expect(basePath()).toBe("/acesso-remoto");
    for (const path of ["/api/v1/admin", "/api/v1/events", "/ws/id", "/ws/relay", "/central-logo.png", "/login"]) {
      expect(panelPath(path)).toBe("/acesso-remoto" + path);
      expect(panelPath(panelPath(path))).toBe("/acesso-remoto" + path);
    }
    expect(panelPath("https://id.example/login")).toBe("https://id.example/login");
    expect(panelPath("//id.example/login")).toBe("//id.example/login");
  });
});
