"use client";

// Local drafts live in IndexedDB. Clear only authenticated read snapshots.
// The account is an optional guard so a late 401 from a background tab
// cannot evict the new account's freshly downloaded pages.
const key = "tabup:session-generation";
// A navigation started by a retiring worker may still report it as
// controller after activation. Only send metadata to its replacement.
// The new worker checks the session and reads the data from the server.
export function notifyReplacement(controller: ServiceWorker | null, message: object) {
  if (!controller) return;
  void navigator.serviceWorker.ready
    .then(({ active }) => {
      if (active && active !== controller) active.postMessage(message);
    })
    .catch(() => {});
}

function invalidate(account?: string) {
  const controller = navigator.serviceWorker?.controller ?? null;
  const message = { type: "tabup-session-changed", account, expired: !!account };
  notifyReplacement(controller, message);
  controller?.postMessage(message);
}
function marker() {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
export function clearSessionCache() {
  try {
    invalidate();
  } catch {
    /* Storage disabled */
  }
  try {
    localStorage.setItem(key, crypto.randomUUID());
  } catch {
    /* The worker also handles navigation. */
  }
}
export function expireSession(account: string) {
  try {
    invalidate(account);
  } catch {
    /* The signed-in view is still hidden. */
  }
  window.dispatchEvent(new CustomEvent("tabup:expired", { detail: account }));
}
export function guardSession(account: string, hide: () => void) {
  const atOpen = marker();
  function check() {
    if (marker() !== atOpen) hide();
  }
  function expired(event: Event) {
    if ((event as CustomEvent).detail === account) hide();
  }
  function identity(event: MessageEvent) {
    if (event.data?.type === "tabup-identity" && event.data.account !== account) hide();
    if (event.data?.type === "tabup-expired" && event.data.account === account) hide();
  }
  window.addEventListener("tabup:expired", expired);
  window.addEventListener("storage", check);
  window.addEventListener("pageshow", check);
  navigator.serviceWorker?.addEventListener("message", identity);
  return () => {
    window.removeEventListener("tabup:expired", expired);
    window.removeEventListener("storage", check);
    window.removeEventListener("pageshow", check);
    navigator.serviceWorker?.removeEventListener("message", identity);
  };
}
