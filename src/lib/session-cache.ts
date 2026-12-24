"use client";

// Local drafts live in IndexedDB. Clear only authenticated read snapshots.
// The account is an optional guard so a late 401 from a background tab
// cannot evict the new account's freshly downloaded pages.
const key = "tabup:session-generation";
function invalidate(account?: string) {
  navigator.serviceWorker?.controller?.postMessage({
    type: "tabup-session-changed",
    account,
    expired: !!account,
  });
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
