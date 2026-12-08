import { panelPath } from "@/lib/base-path";

// 08/12/2026: o console segue com a identidade da Central; a empresa de onde o computador veio
// (o app é o PCRemoto, genérico) aparece só como um símbolo pequeno ao lado do grupo. O grupo de dispositivos tem o nome
// da empresa (Cibox, MEDAL, Cross); "Novos computadores" e outros grupos ficam sem símbolo.
const EMPRESAS: Record<string, string> = { cibox: "cibox", medal: "medal", cross: "cross" };

export function empresaDoGrupo(nome?: string | null): string | null {
  return (nome && EMPRESAS[nome.trim().toLowerCase()]) || null;
}

export function EmpresaSimbolo({ grupo, className = "h-4 w-4" }: { grupo?: string | null; className?: string }) {
  const empresa = empresaDoGrupo(grupo);
  if (!empresa) return null;
  return (
    <img
      src={panelPath(`/empresas/${empresa}.png`)}
      alt=""
      aria-hidden="true"
      className={`${className} inline-block shrink-0 rounded-[3px] align-[-2px]`}
      loading="lazy"
    />
  );
}

export function GrupoComSimbolo({ nome }: { nome: string }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <EmpresaSimbolo grupo={nome} />
      <span>{nome}</span>
    </span>
  );
}
