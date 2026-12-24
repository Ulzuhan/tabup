"use client";
import { expireSession } from "./session-cache";

/**
 * Writes that could not reach the server yet.
 *
 * A trip happens exactly where the network is worst, so an expense typed at a table
 * with no signal has to survive. It goes into IndexedDB, shows up in the list straight
 * away, and is sent when there is a connection again.
 *
 * IndexedDB rather than localStorage because this is the one thing in the app whose
 * loss is not recoverable: everything else can be fetched again from the server, but a
 * queued expense exists nowhere else until it is delivered. localStorage is also
 * synchronous and gets evicted more readily.
 *
 * Only new expenses and payments can be replayed. Corrections, deletions
 * and group closure require a live view. Once local, a row leaves this
 * store only after acknowledgement or an explicit discard by its author.
 *
 * Every queued write carries a client id, and the server treats a repeat as the same
 * write. Without that, a request that arrived but whose response was lost would be
 * duplicated by the retry — and duplicating a charge is worse than dropping one.
 */

const DB_NAME = "tabup";
const DB_VERSION = 1;
const STORE = "pending-writes";

export type PendingKind = "expense" | "payment";

export interface PendingWrite {
  /** Also the idempotency key sent to the server. */
  clientId: string;
  /**
   * The account that wrote it.
   *
   * IndexedDB belongs to the browser, not to whoever is signed in, and this used to hold
   * nothing about ownership. A phone handed over with an expense still queued replayed it
   * under the next person's session: the server answered 404 for a trip they had no
   * access to, 404 is not retryable, and the write — the one thing in this app that
   * exists nowhere else — was deleted. Watched happen end to end before this was written.
   *
   * Legacy rows with no owner stay in the local store. Assigning them to
   * the current browser session could debit somebody else’s account.
   */
  userId?: string;
  tripId: string;
  kind: PendingKind;
  /** The exact request body, ready to send. */
  body: Record<string, unknown>;
  createdAt: number;
  attempts: number;
  /** A payment may rely on other locally recorded entries in this trip. */
  after?: { kind: PendingKind; clientId: string }[];
  /** Last failure, kept so the UI can explain a write that is stuck. */
  lastError?: string;
  /** Retry scheduling and compare-and-swap tokens, also read by other tabs. */
  nextTry?: number;
  generation?: string;
  lease?: { token: string; until: number };
  /** No server-side group data is stored here. Only the entered fields. */
  review?: boolean;
}

function open(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, DB_VERSION);
    request.onupgradeneeded = () => {
      const db = request.result;
      if (!db.objectStoreNames.contains(STORE)) {
        const store = db.createObjectStore(STORE, { keyPath: "clientId" });
        store.createIndex("tripId", "tripId");
        store.createIndex("createdAt", "createdAt");
      }
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

async function withStore<T>(
  mode: IDBTransactionMode,
  fn: (store: IDBObjectStore) => IDBRequest<T>,
): Promise<T> {
  const db = await open();
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(STORE, mode);
      const request = fn(tx.objectStore(STORE));
      // A successful request can still roll back (quota, closing tab).
      tx.oncomplete = () => resolve(request.result);
      tx.onabort = () => reject(tx.error ?? new Error("IndexedDB transaction aborted"));
      request.onerror = () => reject(request.error);
    });
  } finally {
    db.close();
  }
}

/** Random enough that two devices offline at once cannot collide. */
export function newClientId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
}

// Keep pre-account records intact. Never guess an owner on a shared device.
const belongsTo = (write: PendingWrite, userId?: string) => !!userId && write.userId === userId;

export function writeHeaders(userId?: string | null): Record<string, string> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  if (userId) headers["X-TabUp-Account"] = userId;
  return headers;
}

export function hasReceipt(body: unknown): boolean {
  return (
    !!body &&
    typeof body === "object" &&
    "id" in body &&
    typeof body.id === "string" &&
    body.id.length > 0
  );
}

export async function allPending(userId?: string): Promise<PendingWrite[]> {
  if (!userId) return [];
  // An inaccessible store is different from an empty queue. The caller
  // keeps the last known entries and warns the user on a failed read.
  const all = await withStore<PendingWrite[]>("readonly", (store) => store.getAll());
  return all.filter((w) => belongsTo(w, userId)).sort((a, b) => a.createdAt - b.createdAt);
}

// A single read/write transaction prevents a slow error in one tab from
// resurrecting a discarded draft or overwriting another tab's correction.
type Decision = PendingWrite | null | undefined;
async function change(id: string, decide: (old?: PendingWrite) => Decision) {
  const db = await open();
  try {
    return await new Promise<Decision>((resolve, reject) => {
      const tx = db.transaction(STORE, "readwrite");
      const store = tx.objectStore(STORE);
      const request = store.get(id);
      let result: Decision;
      tx.onabort = () => reject(tx.error ?? new Error("Queue transaction interrupted"));
      tx.oncomplete = () => resolve(result);
      request.onsuccess = () => {
        result = decide(request.result);
        if (result === null) store.delete(id);
        else if (result) store.put(result);
      };
    });
  } finally {
    db.close();
  }
}

type NewEntry = Omit<PendingWrite, "attempts" | "generation" | "lease">;
const same = (a: PendingWrite, b: PendingWrite) =>
  !!a.userId &&
  a.userId === b.userId &&
  a.tripId === b.tripId &&
  a.kind === b.kind &&
  a.generation === b.generation;
export const sendingNow = (w: PendingWrite) => !!w.lease && w.lease.until > Date.now();
const lease = () => ({ token: newClientId(), until: Date.now() + 48000 });
export async function enqueue(entry: NewEntry): Promise<void> {
  if (!entry.userId) throw new Error("Account required");
  const row = await change(entry.clientId, (old) =>
    old ? undefined : { ...entry, attempts: 0, generation: newClientId() },
  );
  if (!row) throw new Error("Duplicate local key");
  notify();
}
export async function remove(write: PendingWrite): Promise<void> {
  const result = await change(write.clientId, (old) =>
    old && same(old, write) && !sendingNow(old) ? null : undefined,
  );
  if (result !== null) throw new Error("Draft changed");
  notify();
}

type Delivery = { userId: string; trips: ReadonlySet<string> };
type Listener = (delivery?: Delivery) => void;
const listeners = new Set<Listener>();
let channel: BroadcastChannel | undefined;
function tell(delivery?: Delivery) {
  for (const fn of listeners) fn(delivery);
}
export function subscribeToQueue(listener: Listener): () => void {
  listeners.add(listener);
  if (!channel && typeof BroadcastChannel !== "undefined") {
    try {
      channel = new BroadcastChannel("tabup-queue");
      channel.onmessage = (e) => tell(e.data?.trips instanceof Set ? e.data : undefined);
    } catch {
      /* Other tabs refresh on focus and when the connection returns. */
    }
  }
  return () => {
    listeners.delete(listener);
  };
}
function notifyPeers(delivery?: Delivery) {
  try {
    channel?.postMessage(delivery ?? null);
  } catch {
    /* A closed tab can no longer listen. */
  }
}
function notify(delivery?: Delivery) {
  tell(delivery);
  notifyPeers(delivery);
}
export function announce(userId: string, tripId: string) {
  notify({ userId, trips: new Set([tripId]) });
}

export function needsReview(w: PendingWrite): boolean {
  return (
    !!w.review ||
    [
      "group_closed",
      "payment_limit",
      "entry_changed",
      "conversion_too_small",
      "invalid_currency",
      "missing_access",
      "access_restored",
      "retired",
      "invalid_member",
      "rejected",
    ].includes(w.lastError ?? "")
  );
}
export const mayReview = (w: PendingWrite) =>
  needsReview(w) && w.lastError !== "retired" && w.lastError !== "missing_access";
const syncOnly = (entry: PendingWrite) => {
  const headers: Record<string, string> = { ...writeHeaders(entry.userId), "X-TabUp-Fresh": "1" };
  if (/^[A-Za-z0-9_-]{1,64}$/.test(entry.clientId))
    headers["X-TabUp-Pending"] = entry.kind + ":" + entry.clientId;
  return headers;
};
async function withTimeout(url: string, init: RequestInit, delay = 11500) {
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), delay);
  try {
    // Keep the deadline active until the response body is read. A proxy
    // can send the headers and then drop the connection.
    const res = await fetch(url, { ...init, signal: abort.signal });
    const result = await res.json().catch(() => null);
    return { res, result };
  } finally {
    clearTimeout(timer);
  }
}
function retryDelay(attempts: number) {
  return Math.min(120000, 5000 * 2 ** Math.min(attempts, 5));
}
async function finish(w: PendingWrite, reason?: string, review = false) {
  const result = await change(w.clientId, (old) => {
    if (!old || !same(old, w) || old.lease?.token !== w.lease?.token) return;
    if (!reason) return null;
    return {
      ...old,
      lease: undefined,
      attempts: old.attempts + 1,
      lastError: reason,
      review,
      nextTry: review ? undefined : Date.now() + retryDelay(old.attempts),
    };
  });
  return result !== undefined;
}

// Stage a new submission before a request so closing a tab while it is
// in flight cannot lose it. The lease also protects other open tabs.
// Existing review drafts remain intact on a definite rejection.
export async function submitCreation(entry: NewEntry, reviewing?: PendingWrite) {
  if (!entry.userId) throw new Error("Account required");
  let stored: PendingWrite | undefined;
  let unavailable = false;
  try {
    const row = await change(entry.clientId, (old) => {
      if (reviewing ? !old || !same(old, reviewing) || sendingNow(old) || !mayReview(old) : !!old)
        return;
      return { ...entry, attempts: 0, generation: newClientId(), lease: lease() };
    });
    stored = row || undefined;
  } catch {
    unavailable = true;
  }
  if (!stored && (!unavailable || reviewing)) throw new Error("Draft unavailable");
  // Other tabs schedule a recovery even if this tab disappears mid-POST.
  // Keep this tab’s editor stable until the request returns.
  if (stored) notifyPeers();
  const post = async () => {
    return withTimeout(
      `/api/trips/${entry.tripId}/${entry.kind}`,
      {
        method: "POST",
        headers: writeHeaders(entry.userId),
        body: JSON.stringify({ ...entry.body, clientId: entry.clientId }),
      },
      18000,
    );
  };
  let reply: Awaited<ReturnType<typeof post>> | undefined;
  if (navigator.onLine) reply = await post().catch(() => undefined);
  if (reply?.res.ok && hasReceipt(reply.result)) {
    if (stored) await finish(stored).catch(() => false);
    announce(entry.userId, entry.tripId);
    return { id: String(reply.result.id) };
  }
  // Keep the form available for a definitive validation error. No new
  // retries may be made with a different user's active session.
  if (
    reply &&
    !reply.res.ok &&
    reply.res.status < 500 &&
    ![401, 403, 404, 408, 429].includes(reply.res.status)
  ) {
    if (stored) {
      await change(stored.clientId, (old) =>
        old && same(old, stored!) && old.lease?.token === stored!.lease?.token
          ? (reviewing ?? null)
          : undefined,
      );
      notify();
    }
    return { error: true, reply: reply.result, status: reply.res.status };
  }
  if (!stored) throw new Error("Cannot store this entry on the device");
  const status = reply?.res.status;
  if (status === 401) expireSession(entry.userId);
  const blocked = status === 403 || status === 404;
  const error = blocked
    ? "missing_access"
    : status === 401
      ? "session"
      : status === 429
        ? "slow_down"
        : undefined;
  const done = await change(stored.clientId, (old) =>
    old && same(old, stored!) && old.lease?.token === stored!.lease?.token
      ? {
          ...old,
          lease: undefined,
          review: blocked,
          lastError: error,
          attempts: status ? 1 : 0,
          nextTry: status === 429 ? Date.now() + 30000 : undefined,
        }
      : undefined,
  );
  if (!done) throw new Error("Draft changed while submitting");
  notify();
  return { queued: true };
}

type Snapshot = import("@/components/trip/types").TripData;
type Outcome = { reason?: string; hold?: boolean; stop?: boolean };
const active = new Map<string, Promise<{ sent: number; failed: number }>>();
const transient = (reason: string): Outcome => ({ reason, stop: true });
const hold = (reason: string): Outcome => ({ reason, hold: true });
function refused(status: number, body?: { retired?: boolean; code?: string } | null): Outcome {
  if (status === 401) return transient("session");
  if (status === 403 || status === 404) return hold("missing_access");
  if (status === 429) return transient("slow_down");
  if (status >= 500 || status === 408) return transient("network");
  if (body?.retired === true) return hold("retired");
  switch (body?.code) {
    case "entry_changed":
    case "payment_limit":
    case "group_closed":
    case "invalid_member":
    case "conversion_too_small":
    case "invalid_currency":
      return hold(body.code);
    default:
      return hold("rejected");
  }
}
function contains(group: Snapshot, { kind, clientId }: Pick<PendingWrite, "kind" | "clientId">) {
  // Only the author gets the client ID for a row in GET /api/trips/:id.
  return (kind === "expense" ? group.expenses : group.payments).some(
    (row) => row.clientId === clientId,
  );
}

async function deliver(w: PendingWrite, snapshots: Map<string, Snapshot>): Promise<Outcome> {
  const path = `/api/trips/${encodeURIComponent(w.tripId)}`;
  // Independent expense creations may reuse the permission check within
  // this pass. A payment must see every preceding receipt. The server
  // repeats account and access checks under its write lock on every POST.
  let group = snapshots.get(w.tripId);
  if (!group || w.kind === "payment" || w.lastError === "missing_access") {
    const { res: read, result } = await withTimeout(path, {
      cache: "no-store",
      headers: syncOnly(w),
    });
    if (!read.ok) return refused(read.status);
    if (read.headers.get("X-TabUp-Offline") === "1" || read.status !== 200)
      return transient("network");
    if (!result) return transient("network");
    const view: Snapshot = result;
    if (view.youAccount !== w.userId || view.id !== w.tripId) return transient("session");
    if (view.access !== "owner" && view.access !== "member") return hold("missing_access");
    if (read.headers.get("X-TabUp-Retired") === "1") return hold("retired");
    snapshots.set(w.tripId, (group = view));
  }
  if (contains(group, w)) return {};
  // Reinstatement is not consent to publish a previously blocked draft.
  if (w.lastError === "missing_access") return hold("access_restored");
  if (group.closedAt) return hold("group_closed");
  if (w.kind === "payment") {
    if (w.body.expectedVersion !== group.version || w.after?.some((prev) => !contains(group, prev)))
      return hold("entry_changed");
  }
  const members = new Set<unknown>(group.members.map((m) => m.id));
  const included = w.body.splitAmong;
  const people =
    w.kind === "payment"
      ? [w.body.from, w.body.to]
      : [w.body.paidBy, ...(Array.isArray(included) ? included : [])];
  if (people.some((id) => !members.has(id))) return hold("invalid_member");
  if (!navigator.onLine) return transient("network");
  const { res: reply, result } = await withTimeout(
    path + "/" + w.kind,
    {
      method: "POST",
      headers: writeHeaders(w.userId),
      body: JSON.stringify({ ...w.body, clientId: w.clientId }),
    },
    18000,
  );
  if (!reply.ok) return refused(reply.status, result);
  return hasReceipt(result) ? {} : transient("network");
}

async function drain(userId: string, manual: boolean) {
  const trips = new Set<string>();
  const snapshots = new Map<string, Snapshot>();
  let sent = 0,
    failed = 0;
  try {
    const entries = await allPending(userId);
    // Another tab may own a lease on a preceding expense, or it may be
    // waiting for its retry window. Defer dependent payments until it
    // settles. A different group is always free to proceed.
    const waiting = new Set(entries.filter((w) => !needsReview(w)).map((w) => w.clientId));
    for (const next of entries) {
      if (!navigator.onLine) break;
      if (next.after?.some((prev) => waiting.has(prev.clientId))) continue;
      const claimable = (row: PendingWrite) =>
        !sendingNow(row) &&
        (manual || !row.nextTry || row.nextTry <= Date.now()) &&
        (!needsReview(row) || (manual && row.lastError === "missing_access"));
      if (!claimable(next)) continue;
      const w = await change(next.clientId, (old) =>
        old && same(old, next) && claimable(old) ? { ...old, lease: lease() } : undefined,
      );
      if (!w) continue;
      notify();
      const outcome = await deliver(w, snapshots).catch(() => transient("network"));
      // Losing connectivity while checking a revoked group must not turn
      // its draft back into one that is eligible for automatic replay.
      const preserve = w.lastError === "missing_access" && !!outcome.reason && !outcome.hold;
      if (!(await finish(w, preserve ? w.lastError : outcome.reason, preserve || outcome.hold)))
        continue;
      waiting.delete(w.clientId);
      if (outcome.reason) {
        if (outcome.reason === "session") expireSession(userId);
        failed++;
        snapshots.delete(w.tripId);
        if (outcome.stop) break;
      } else {
        sent++;
        trips.add(w.tripId);
      }
    }
  } catch {
    // IDB can become unavailable with a tab in flight. The lease expires
    // and the next pass checks for the original receipt before retrying.
    failed++;
  } finally {
    if (failed || sent) notify(trips.size ? { userId, trips } : undefined);
  }
  return { sent, failed };
}

/** One drain per signed-in account per tab. IDB leases cover other tabs. */
export function flushQueue(userId?: string, manual = false) {
  if (!userId || typeof navigator === "undefined" || !navigator.onLine)
    return Promise.resolve({ sent: 0, failed: 0 });
  const running = active.get(userId);
  if (running) return running;
  const task = drain(userId, manual).finally(() => active.delete(userId));
  active.set(userId, task);
  return task;
}
