import { render, screen } from "@testing-library/react";
import { vi } from "vitest";
import { CentralNavigation } from "./CentralNavigation";

vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: (key: string) => key }) }));

it("returns to tickets and the installed application outside the console base path", () => {
  document.head.insertAdjacentHTML("afterbegin", '<base href="/acesso-remoto/">');
  try {
    render(<CentralNavigation />);
    expect(screen.getByRole("link", { name: "central.tickets" })).toHaveAttribute("href", "/atendimento/#chamados");
    expect(screen.getByRole("link", { name: "central.application" })).toHaveAttribute("href", "/atendimento/#acesso-remoto");
    expect(screen.getByText("central.management")).toHaveAttribute("aria-current", "page");
  } finally {
    document.querySelector("base")?.remove();
  }
});
