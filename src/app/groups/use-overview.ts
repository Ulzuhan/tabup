import { useCallback, useRef, useState, useMemo } from "react";
import { useSnapshot } from "@/lib/use-snapshot";
import { usePendingWrites } from "@/lib/use-pending";
import { needsReview, writeHeaders, announce } from "@/lib/write-queue";
import type { Activity, Overview, Preferences } from "./model";

const endpoint = "/api/groups";

// Reject a cached answer belonging to a different browser session.
function wrongSession(res: Response, account: string) {
  return (
    res.status === 401 ||
    res.status === 403 ||
    (res.ok && res.headers.get("X-TabUp-Account") !== account)
  );
}

const decode = (response: Response): Promise<Overview> => response.json();

export function useOverview(account: string) {
  const { data, status, setData, expire, checkedAt, checking, reload } = useSnapshot(
    endpoint,
    account,
    decode,
  );
  const [saving, setSaving] = useState<string[]>([]);
  const [more, setMore] = useState<"idle" | "busy" | "error">("idle");
  const mutating = useRef(new Set<string>());
  const {
    pending: entries,
    flush,
    storageError,
  } = usePendingWrites(status === "expired" ? undefined : account);
  const pending = useMemo(
    () => [...new Set(entries.filter((w) => !needsReview(w)).map((w) => w.tripId))],
    [entries],
  );
  const retry = useCallback(async () => {
    await flush();
    await reload();
  }, [flush, reload]);
  const sync = { status, checkedAt, checking, retry, storageError };

  async function loadMore() {
    const cursor = data?.activity.next;
    if (!cursor || more === "busy") return;
    setMore("busy");
    try {
      const res = await fetch(endpoint + "?before=" + encodeURIComponent(cursor), {
        headers: { "X-TabUp-Account": account },
      });
      if (wrongSession(res, account)) {
        expire();
        return;
      }
      if (!res.ok) throw new Error();
      const page: Activity = await res.json();
      setData((old) =>
        old && old.activity.next === cursor
          ? {
              ...old,
              activity: {
                ...page,
                items: [...old.activity.items, ...page.items],
              },
            }
          : old,
      );
      setMore("idle");
    } catch {
      setMore("error");
    }
  }

  async function save(id: string, patch: Partial<Preferences>) {
    if (mutating.current.has(id)) return false;
    mutating.current.add(id);
    setSaving(Array.from(mutating.current));
    try {
      const res = await fetch("/api/trips/" + id + "/preferences", {
        method: "PATCH",
        headers: writeHeaders(account),
        body: JSON.stringify(patch),
      });
      if (res.status === 401 || res.status === 403) {
        expire();
        return false;
      }
      if (!res.ok) {
        if (res.status === 404) void reload();
        return false;
      }
      const updated: Preferences = await res.json();
      setData(
        (old) =>
          old && {
            ...old,
            groups: old.groups.map((g) => (g.id === id ? { ...g, ...updated } : g)),
          },
      );
      // Refresh the service worker's offline snapshot as well. Other users
      // may have recorded a payment while this request was in flight.
      announce(account, id);
      void reload();
      return true;
    } catch {
      return false;
    } finally {
      mutating.current.delete(id);
      setSaving([...mutating.current]);
    }
  }
  return { data, status, saving, pending, entries, sync, reload, more, loadMore, save };
}
