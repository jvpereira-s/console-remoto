import { useTranslation } from "react-i18next";

/** Links da Central, fora do roteador do console que vive em /acesso-remoto/. */
export function CentralNavigation() {
  const { t } = useTranslation();
  return (
    <nav aria-label={t("central.navigation")} className="mb-4 flex flex-wrap items-center gap-x-5 gap-y-2 rounded-lg border bg-background px-4 py-3 text-sm">
      <a className="font-medium underline-offset-4 hover:underline" href="/atendimento/#chamados">{t("central.tickets")}</a>
      <a className="font-medium underline-offset-4 hover:underline" href="/atendimento/#acesso-remoto">{t("central.application")}</a>
      <span className="text-muted-foreground" aria-current="page">{t("central.management")}</span>
    </nav>
  );
}
