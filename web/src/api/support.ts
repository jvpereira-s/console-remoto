import { api, type QueryOf, type Schemas } from "@/api/client";

export type SupportDevice = Schemas["SupportDevice"];
export type SupportDevicePage = Schemas["SupportDevicePage"];
export type SupportDeviceQuery = QueryOf<"listSupportDevices">;

/** Read-only "Attend computers" list: only devices the caller may connect to. */
export const supportApi = {
  devices: (query: SupportDeviceQuery, signal?: AbortSignal) =>
    api.request<SupportDevicePage>("/support/devices", { query, signal }),
};

export const supportKeys = {
  devices: (q: SupportDeviceQuery) => ["support", "devices", q] as const,
};
