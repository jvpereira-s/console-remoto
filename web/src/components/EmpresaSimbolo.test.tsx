import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { EmpresaSimbolo, GrupoComSimbolo, empresaDoGrupo } from "./EmpresaSimbolo";

describe("EmpresaSimbolo", () => {
  it("reconhece só as três empresas, sem diferenciar maiúsculas", () => {
    expect(empresaDoGrupo("Cibox")).toBe("cibox");
    expect(empresaDoGrupo("MEDAL")).toBe("medal");
    expect(empresaDoGrupo(" cross ")).toBe("cross");
    expect(empresaDoGrupo("Novos computadores")).toBeNull();
    expect(empresaDoGrupo("constructor")).toBeNull();
    expect(empresaDoGrupo(undefined)).toBeNull();
  });

  it("mostra o símbolo da empresa ao lado do nome do grupo", () => {
    const { container } = render(<GrupoComSimbolo nome="MEDAL" />);
    const img = container.querySelector("img");
    expect(img?.getAttribute("src")).toMatch(/\/empresas\/medal\.png$/);
    expect(img?.getAttribute("alt")).toBe("");
    expect(container.textContent).toBe("MEDAL");
  });

  it("não mostra nada para grupo sem empresa", () => {
    const { container } = render(<EmpresaSimbolo grupo="Novos computadores" />);
    expect(container.innerHTML).toBe("");
  });
});
