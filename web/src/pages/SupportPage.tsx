import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Cast, ChevronLeft, ChevronRight, Keyboard, MonitorOff, Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { supportApi, supportKeys, type SupportDeviceQuery } from "@/api/support";
import { EmptyState, ErrorState, Mono, OnlineDot, PageHeader } from "@/components";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/misc";
import { useDebounced } from "@/lib/hooks";
import { cn } from "@/lib/utils";
import { EmpresaSimbolo } from "@/components/EmpresaSimbolo";
import { openWebClient, webClientHome } from "@/pages/webclient/connectIntent";

export const SUPPORT_PAGE_SIZE = 25;

type OnlineFilter = "all" | "true" | "false";

const selectClass =
  "h-9 rounded-md border border-input bg-background px-3 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring";

/** "Attend computers": read-only list of the devices the caller may connect to. */
export function SupportPage() {
  const { t } = useTranslation();
  const [q, setQ] = useState("");
  const [group, setGroup] = useState("");
  const [online, setOnline] = useState<OnlineFilter>("all");
  const [page, setPage] = useState(1);
  const search = useDebounced(q.trim());

  const query: SupportDeviceQuery = { page, page_size: SUPPORT_PAGE_SIZE };
  if (search) query.q = search;
  if (group) query.device_group = group;
  if (online !== "all") query.online = online === "true";

  const list = useQuery({
    queryKey: supportKeys.devices(query),
    queryFn: ({ signal }) => supportApi.devices(query, signal),
    placeholderData: keepPreviousData,
  });
  const data = list.data;
  // keepPreviousData keeps the old page on screen while a new filter/page loads (no
  // skeleton flash); it is only shown dimmed and inert so nobody connects or pages
  // from a list that no longer matches the filters.
  const stale = list.isPlaceholderData;
  const pages = data ? Math.max(1, Math.ceil(data.total / data.page_size)) : 1;
  const filtered = search !== "" || group !== "" || online !== "all";
  const typeId = (
    <Button variant="outline" size="sm" asChild>
      <a href={webClientHome()} target="_blank" rel="noopener">
        <Keyboard />
        {t("support.typeId")}
      </a>
    </Button>
  );

  return (
    <div className="max-w-5xl space-y-4">
      <PageHeader title={t("nav.support")} description={t("support.description")} actions={typeId} />
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[14rem] flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
          <Input
            className="pl-8"
            type="search"
            aria-label={t("support.searchLabel")}
            placeholder={t("support.searchPlaceholder")}
            value={q}
            onChange={(e) => {
              setQ(e.target.value);
              setPage(1);
            }}
          />
        </div>
        <select
          className={selectClass}
          aria-label={t("support.company")}
          value={group}
          onChange={(e) => {
            setGroup(e.target.value);
            setPage(1);
          }}
        >
          <option value="">{t("support.allCompanies")}</option>
          {data?.groups.map((g) => (
            <option key={g.id} value={String(g.id)}>
              {g.name} ({g.count})
            </option>
          ))}
          {!!data?.ungrouped && <option value="none">{t("support.noCompany")} ({data.ungrouped})</option>}
        </select>
        <select
          className={selectClass}
          aria-label={t("support.status")}
          value={online}
          onChange={(e) => {
            setOnline(e.target.value as OnlineFilter);
            setPage(1);
          }}
        >
          <option value="all">{t("support.statusAll")}</option>
          <option value="true">{t("devices.online")}</option>
          <option value="false">{t("devices.offline")}</option>
        </select>
      </div>
      <Card>
        <CardContent className="p-0">
          {list.isError ? (
            <ErrorState error={list.error} onRetry={() => void list.refetch()} />
          ) : list.isLoading || !data ? (
            <div className="space-y-2 p-4">
              <Skeleton className="h-10" />
              <Skeleton className="h-10" />
              <Skeleton className="h-10" />
            </div>
          ) : data.items.length === 0 ? (
            <EmptyState
              icon={MonitorOff}
              title={filtered ? t("support.emptyFiltered") : t("support.empty")}
              description={t("support.emptyHint")}
              action={typeId}
            />
          ) : (
            <ul
              className={cn("divide-y transition-opacity", stale && "opacity-60")}
              aria-label={t("nav.support")}
              aria-busy={stale}
            >
              {data.items.map((d) => {
                const name = d.alias || d.hostname || d.rustdesk_id;
                return (
                  <li key={d.rustdesk_id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3">
                    <OnlineDot online={d.online} />
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-medium">{name}</p>
                      <p className="flex flex-wrap gap-x-2 text-xs text-muted-foreground">
                        <Mono>{d.rustdesk_id}</Mono>
                        {d.alias && d.hostname && d.hostname !== d.alias && <span>{d.hostname}</span>}
                        <span className="inline-flex items-center gap-1">· <EmpresaSimbolo grupo={d.device_group?.name} className="h-3.5 w-3.5" />{d.device_group?.name ?? t("support.noCompany")}</span>
                      </p>
                    </div>
                    <Button
                      size="sm"
                      variant={d.online ? "default" : "outline"}
                      aria-label={t("support.connectTo", { name })}
                      disabled={stale}
                      onClick={() => openWebClient(d.rustdesk_id)}
                    >
                      <Cast />
                      {t("support.connect")}
                    </Button>
                  </li>
                );
              })}
            </ul>
          )}
        </CardContent>
      </Card>
      {data && data.total > 0 && (
        <div className="flex items-center justify-between gap-2 text-sm text-muted-foreground">
          <span>{t("support.pageInfo", { page: data.page, pages, total: data.total })}</span>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" disabled={stale || page <= 1} onClick={() => setPage((p) => Math.max(1, p - 1))}>
              <ChevronLeft />
              {t("support.prev")}
            </Button>
            <Button variant="outline" size="sm" disabled={stale || page >= pages} onClick={() => setPage((p) => p + 1)}>
              {t("support.next")}
              <ChevronRight />
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
