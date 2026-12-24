"use client";

import { useEffect, useSyncExternalStore } from "react";
import { CloudOff } from "lucide-react";
import { useT } from "@/i18n/provider";

/**
 * Registers the service worker and reports connection state.
 *
 * Registration is deliberately not done in a layout effect on every page: it only has
 * to happen once, and doing it after load keeps it off the critical path.
 */
export function ServiceWorkerRegistrar({ account }: { account?: string }) {
  useEffect(() => {
    if (!("serviceWorker" in navigator)) return;
    // updateViaCache: none so a new worker is picked up on the next visit rather than
    // being served from the HTTP cache for a day.
    let mounted = true;
    const service = navigator.serviceWorker;
    // Activation can win the race with React. The controller at mount
    // might never have seen the navigation or the initial scripts.
    // Firefox can finish a navigation with the old controller even
    // though the registration already points at its replacement.
    const sent = new WeakSet<ServiceWorker>();
    const prepare = (worker: ServiceWorker | null) => {
      if (
        !mounted ||
        !worker ||
        !account ||
        !navigator.onLine ||
        worker.state === "redundant" ||
        sent.has(worker)
      )
        return;
      const paths = [
        ...performance.getEntriesByType("resource").map((e) => e.name),
        ...Array.from(document.scripts, (script) => script.src),
        ...Array.from(
          document.querySelectorAll<HTMLLinkElement>("link[href]"),
          (link) => link.href,
        ),
      ]
        .map((path) => new URL(path, location.href))
        .filter((u) => u.origin === location.origin && u.pathname.startsWith("/assets/"))
        .map((u) => u.pathname);
      try {
        worker.postMessage({
          type: "tabup-first-visit",
          account,
          paths,
          reclaim: worker !== service.controller,
        });
        sent.add(worker);
      } catch {
        // A retiring controller must not prevent registration or recovery.
      }
    };
    const active = (registration: ServiceWorkerRegistration) => prepare(registration.active);
    const warm = () => {
      prepare(service.controller);
      if (account && navigator.onLine) void service.ready.then(active).catch(() => {});
    };
    service.addEventListener("controllerchange", warm);
    window.addEventListener("online", warm);
    warm();
    void service
      .register("/sw.js", { scope: "/", updateViaCache: "none" })
      .then(active)
      .catch(() => {});
    return () => {
      mounted = false;
      service.removeEventListener("controllerchange", warm);
      window.removeEventListener("online", warm);
    };
  }, [account]);

  return null;
}

function subscribeToConnection(callback: () => void) {
  window.addEventListener("online", callback);
  window.addEventListener("offline", callback);
  return () => {
    window.removeEventListener("online", callback);
    window.removeEventListener("offline", callback);
  };
}

/**
 * True when the browser reports a connection.
 *
 * `useSyncExternalStore` rather than state plus an effect: connection status is
 * external browser state, and reading it into state on mount is the pattern React now
 * flags, because it renders once with a guessed value and then immediately again.
 * The server snapshot is `true` so the offline banner never flashes during hydration.
 */
export function useOnline(): boolean {
  return useSyncExternalStore(
    subscribeToConnection,
    () => navigator.onLine,
    () => true,
  );
}

/**
 * Says plainly that the figures on screen are the last ones seen with signal.
 *
 * This app is about money: a balance that is quietly out of date is worse than no
 * balance at all, because it looks exactly like a current one.
 */
export function OfflineBanner({ stale }: { stale?: boolean }) {
  const online = useOnline();
  const t = useT();
  if (online && !stale) return null;

  return (
    <div
      role="status"
      className="mb-4 flex items-center gap-2.5 rounded-xl border border-warning/25 bg-warning/10 px-4 py-2.5 text-sm text-warning"
    >
      <CloudOff className="size-4 shrink-0" />
      <span>{online ? t("offline.stale") : t("offline.offline")}</span>
    </div>
  );
}
