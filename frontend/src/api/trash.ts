import { fetchURL, fetchJSON } from "./utils";

export interface TrashItem {
  id: string;
  userID: number;
  username: string;
  name: string;
  originalPath: string;
  scope: string;
  isDir: boolean;
  size: number;
  deletedAt: string;
  expiresAt: number;
}

export interface TrashList {
  items: TrashItem[];
  total: number;
  retentionDays: number;
}

export interface TrashResult {
  id: string;
  status: string;
  path?: string;
  error?: string;
}

export type RestoreConflict = "rename" | "overwrite" | "skip";

export function list(all = false, page = 1, pageSize = 200) {
  const params = new URLSearchParams({
    page: String(page),
    pageSize: String(pageSize),
  });
  if (all) params.set("all", "1");

  return fetchJSON<TrashList>(`/api/trash?${params.toString()}`, {});
}

export async function restore(
  ids: string[],
  onConflict: RestoreConflict = "rename"
) {
  const res = await fetchURL("/api/trash/restore", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ids, onConflict }),
  });
  return (await res.json()) as { results: TrashResult[] };
}

export async function purge(ids: string[]) {
  const res = await fetchURL("/api/trash/purge", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ids }),
  });
  return (await res.json()) as { results: TrashResult[] };
}

export function remove(id: string) {
  return fetchURL(`/api/trash/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export function empty(all = false, userID = 0) {
  return fetchURL("/api/trash/empty", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ all, userID }),
  });
}
