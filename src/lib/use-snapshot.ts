import { useCallback, useEffect, useRef, useState } from "react";
import { useOnline } from "@/components/offline";
import { subscribeToQueue } from "./write-queue";
import { expireSession, notifyReplacement } from "./session-cache";

type State = "loading" | "ready" | "offline" | "failed" | "denied" | "expired";
export type SyncInfo = {
  status: State;
  checkedAt?: number;
  checking: boolean;
  storageError: boolean;
  retry: () => Promise<void>;
};
type Read<T> = (response: Response, account: string) => Promise<T>;

/**
 * Revision belongs to an account AND a resource. Never accept a 204
 * without the corresponding in-memory snapshot. Only an explicit denial
 * can clear the last visible data on a failed read.
 */
export function useSnapshot<T>(path: string, account: string, decode: Read<T>, tripId?: string) {
  const [data, setData] = useState<T>();
  const [state, setState] = useState<State>("loading");
  const [checkedAt, checked] = useState<number>();
  const [checking, busy] = useState(false);
  const online = useOnline();
  const key = account + "@" + path;
  const bound = useRef(key);
  const stamp = useRef<string>("");
  const active = useRef<AbortController | null>(null);
  const seq = useRef(0);
  const expire = useCallback(() => {
    seq.current++;
    active.current?.abort();
    stamp.current = "";
    setData(undefined);
    checked(undefined);
    setState("expired");
    busy(false);
    expireSession(account);
  }, [account]);
  const request = useCallback(
    async (quiet: boolean) => {
      if (!account) {
        setState("expired");
        return;
      }
      if (bound.current !== key) {
        bound.current = key;
        stamp.current = "";
        setData(undefined);
        checked(undefined);
        setState("loading");
      }
      if (quiet && active.current) return;
      const seqNo = ++seq.current;
      active.current?.abort();
      const controller = new AbortController();
      active.current = controller;
      const timer = window.setTimeout(() => controller.abort(), 12000);
      const token = stamp.current;
      if (!quiet) busy(true);
      try {
        // Firefox can reject a no-store request before it reaches the
        // service worker in offline mode. Allow the worker to read the
        // authenticated snapshot directly, without going to the network.
        const worker = navigator.serviceWorker?.controller ?? null;
        const local = !navigator.onLine && !!worker;
        const headers: Record<string, string> = {
          "X-TabUp-Account": account,
          "X-TabUp-Revision": "*",
        };
        // v5 caches any 2xx, including empty 204 responses. Only a worker
        // that understands conditional reads may forward our saved revision.
        if (token && !local) {
          headers[worker ? "X-TabUp-If-Saved" : "X-TabUp-Revision"] = token;
        }
        if (local) headers["X-TabUp-Cached-Only"] = "1";
        const response = await fetch(path, {
          cache: local ? "default" : "no-store",
          signal: controller.signal,
          headers,
        });
        if (seqNo !== seq.current) return;
        if (
          response.status === 401 ||
          (response.ok && response.headers.get("X-TabUp-Account") !== account)
        ) {
          expire();
          return;
        }
        if (response.status === 403 || response.status === 404) {
          notifyReplacement(worker, { type: "tabup-check-copy", account, revision: "" });
          stamp.current = "";
          checked(undefined);
          setData(undefined);
          setState("denied");
          return;
        }
        if (!response.ok) throw Error("Unavailable");
        const saved = response.headers.get("X-TabUp-Offline") === "1";
        const rev = response.headers.get("X-TabUp-Revision") || "";
        if (response.status === 204) {
          if (!token || rev !== token || saved) {
            stamp.current = "";
            throw Error("Unexpected revision");
          }
        } else if (!saved || !token) {
          const next = await decode(response, account);
          if (seqNo !== seq.current) return;
          setData(next);
          stamp.current = rev;
          // The replacement may have warmed its copy before this tab
          // delivered a queued write through the previous controller.
          if (!saved && rev && rev !== token)
            notifyReplacement(worker, { type: "tabup-check-copy", account, revision: rev });
        }
        if (!saved) checked(Date.now());
        else if (!token) checked(Number(response.headers.get("X-TabUp-Saved-At")) || undefined);
        setState(saved || !navigator.onLine ? "offline" : "ready");
      } catch {
        if (seq.current === seqNo)
          setState((prev) => (prev === "denied" || prev === "expired" ? prev : "failed"));
      } finally {
        window.clearTimeout(timer);
        if (active.current === controller) {
          active.current = null;
          busy(false);
        }
      }
    },
    [account, key, path, decode, expire],
  );
  const cancel = useCallback(() => {
    seq.current++;
    active.current?.abort();
    active.current = null;
  }, []);
  const reload = useCallback(() => request(false), [request]);
  useEffect(() => {
    let mounted = true;
    let soon = 0;
    const refresh = () => {
      if (!document.hidden && navigator.onLine) void request(true);
    };
    const offline = () => setState((prev) => (prev === "ready" ? "offline" : prev));
    // The browser's online event says nothing about server reachability.
    // Keep the stale indicator until a new, authorised read succeeds.
    const reconnect = () => {
      if (!document.hidden) void reload();
    };
    const back = (event: PageTransitionEvent) => {
      if (event.persisted && navigator.onLine) reconnect();
    };
    // Updates sent from the other tab contain only routing information.
    const unsubscribe = subscribeToQueue((delivery) => {
      if (delivery?.userId === account && (!tripId || delivery.trips.has(tripId))) {
        window.clearTimeout(soon);
        // A read started before delivery cannot confirm this write.
        soon = window.setTimeout(reconnect, 90);
      }
    });
    void Promise.resolve().then(() => {
      if (mounted) void reload();
    });
    window.addEventListener("focus", refresh);
    window.addEventListener("pageshow", back);
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("online", reconnect);
    window.addEventListener("offline", offline);
    const timer = window.setInterval(refresh, tripId ? 10000 : 18000);
    return () => {
      mounted = false;
      cancel();
      unsubscribe();
      window.clearTimeout(soon);
      window.clearInterval(timer);
      window.removeEventListener("online", reconnect);
      window.removeEventListener("offline", offline);
      window.removeEventListener("focus", refresh);
      window.removeEventListener("pageshow", back);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [account, tripId, request, reload, cancel]);
  const status = !online && state === "ready" ? "offline" : state;
  return { data, status, setData, expire, checkedAt, checking, reload };
}
