import { useEffect, useCallback, useRef, useState } from "react";
import { toast } from "sonner";
import { useT as useMessages } from "@/i18n/provider";
import {
  allPending,
  flushQueue,
  subscribeToQueue,
  writeHeaders,
} from "@/lib/write-queue";
import type { Activity, Overview, Preferences } from "./model";

type Status = "loading" | "ready" | "offline" | "failed" | "expired";
const endpoint = "/api/groups";

// Reject a cached answer belonging to a different browser session.
function wrongSession(res: Response, account: string) {
  return (
    res.status === 401 ||
    res.status === 403 ||
    (res.ok && res.headers.get("X-TabUp-Account") !== account)
  );
}

export function useOverview(account: string) {
  const [data, setData] = useState<Overview>();
  const [status, setStatus] = useState<Status>("loading");
  const [saving, setSaving] = useState<string[]>([]);
  const [pending, setPending] = useState<string[]>([]);
  const [more, setMore] = useState<"idle" | "busy" | "error">("idle");
  const t = useMessages();
  const sequence = useRef(0),
    mutating = useRef(new Set<string>());
  const request = useRef<AbortController | null>(null);
  const invalidate = useCallback(() => {
    sequence.current += 1;
    request.current?.abort();
  }, []);
  const expire = useCallback(() => {
    setData(undefined);
    setStatus("expired");
  }, []);

  const reload = useCallback(async () => {
    const id = ++sequence.current;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setMore("idle");
    try {
      const res = await fetch(endpoint, {
        signal: controller.signal,
        headers: { "X-TabUp-Account": account },
      });
      if (id !== sequence.current) return;
      if (wrongSession(res, account)) {
        expire();
        return;
      }
      if (!res.ok) throw new Error();
      const next: Overview = await res.json();
      if (id !== sequence.current) return;
      setData(next);
      setStatus(
        res.headers.get("X-TabUp-Offline") === "1" ? "offline" : "ready",
      );
    } catch {
      if (id === sequence.current) setStatus("failed");
    }
  }, [account, expire]);

  useEffect(() => {
    let active = true,
      refreshCount = 0;
    const readQueue = async () => {
      const n = ++refreshCount;
      const entries = await allPending(account);
      if (active && n === refreshCount)
        setPending([...new Set(entries.map((w) => w.tripId))]);
      return entries.length;
    };
    const sync = async () => {
      if (!(await readQueue()) || !active) return;
      const { dropped } = await flushQueue(account);
      if (!active) return;
      if (dropped > 0) toast.error(t("offline.dropped", { count: dropped }));
      await readQueue();
    };
    const unsubscribe = subscribeToQueue((delivery) => {
      void readQueue();
      if (delivery?.userId === account) void reload();
    });
    const refresh = () => {
      if (!document.hidden) {
        void reload();
        void sync();
      }
    };
    const restored = (event: PageTransitionEvent) => {
      if (event.persisted) refresh();
    };
    // Mount even in a background tab, but skip visibility refreshes while hidden.
    void Promise.resolve().then(() => {
      if (active) {
        void reload();
        void sync();
      }
    });
    window.addEventListener("online", refresh);
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("pageshow", restored);
    return () => {
      active = false;
      invalidate();
      unsubscribe();
      window.removeEventListener("online", refresh);
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("pageshow", restored);
    };
  }, [account, reload, t, invalidate]);

  async function loadMore() {
    const cursor = data?.activity.next,
      gen = sequence.current;
    if (!cursor || more === "busy") return;
    setMore("busy");
    try {
      const res = await fetch(
        endpoint + "?before=" + encodeURIComponent(cursor),
        { headers: { "X-TabUp-Account": account } },
      );
      if (gen !== sequence.current) return;
      if (wrongSession(res, account)) {
        expire();
        return;
      }
      if (!res.ok) throw new Error();
      const page: Activity = await res.json();
      if (gen !== sequence.current) return;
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
      if (gen === sequence.current) setMore("error");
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
            groups: old.groups.map((g) =>
              g.id === id ? { ...g, ...updated } : g,
            ),
          },
      );
      // Refresh the service worker's offline snapshot as well. Other users
      // may have recorded a payment while this request was in flight.
      void reload();
      return true;
    } catch {
      return false;
    } finally {
      mutating.current.delete(id);
      setSaving([...mutating.current]);
    }
  }
  return { data, status, saving, pending, reload, more, loadMore, save };
}
