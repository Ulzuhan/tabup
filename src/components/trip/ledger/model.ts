import { createContext } from "react";
import type { CATEGORIES, Expense, Payment, TripKind } from "@/lib/types";
import type { TripData, MaybePendingExpense } from "../types";
import type { Cover } from "@/app/groups/model";
import { fallbackCover } from "@/app/groups/model";
import { divideCents, toCents, transfers } from "@/lib/balances";
import { parseMoney } from "@/lib/money-input";
import type { Key, Translator } from "./words";
export const CurrencyContext = createContext("EUR");
export type Currency = string;
export type Category = (typeof CATEGORIES)[number]["id"];
export type Mode = "equal" | "shares" | "percent" | "exact";
export const modes: Mode[] = ["equal", "shares", "percent", "exact"];
export const modeLong: Record<Mode, Key> = {
  equal: "equalLong",
  shares: "sharesLong",
  percent: "percentLong",
  exact: "exactLong",
};

export type Member = { id: string; name: string; linked: boolean; removed: boolean };
export type Ticket = { file?: string; url: string; photo?: File };
export type Item = {
  id: string;
  description: string;
  note?: string;
  raw: Expense;
  pending: boolean;
  cat: Category;
  paid: string;
  day: string;
  price: number;
  currency: string;
  quote: number;
  base: number;
  mode: Mode;
  // Form units in hundredths, previous arbitrary weights stay in raw.
  weights: [string, number][];
  ticket?: Ticket;
};
export const methods = ["bank", "cash", "otherMethod"] as const;
export type Method = (typeof methods)[number] | "unspecified";
export type Recorded = Omit<Payment, "method"> & {
  method: Method;
  quote?: number;
  sender?: string;
  recipient?: string;
};
export type Source = { key: Key } | { text: string };
export function label(src: Source | string | undefined, t: Translator) {
  if (!src || typeof src === "string") return src ?? "";
  return "key" in src ? t(src.key) : src.text;
}
type Stamp = { by: string; at: number; reason?: Source };
export type PaymentEvent = Stamp & {
  action: "register" | "correct" | "void";
  value: Recorded;
  legacy?: boolean;
};
export type GroupEvent = Stamp & { action: "closeGroup" | "reopen" };
export type Group = {
  version: number;
  owner: boolean;
  closedAt?: number;
  pendingInvites: number;
  log: (PaymentEvent | GroupEvent)[];
  syncing: boolean;
  id: string;
  name: string;
  kind: TripKind;
  cover: Cover;
  currency: string;
  people: Member[];
  items: Item[];
  payments: Recorded[];
};
export const afterDay = (offset = 0, now = new Date()) =>
  new Date(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate() + offset))
    .toISOString()
    .slice(0, 10);
export const person = (g: Group, id: string) => g.people.find((p) => p.id === id)!;
export function memberName(g: Group, idx: string) {
  return person(g, idx)?.name ?? "—";
}
export const normalize = (s: string) =>
  s
    .trim()
    .normalize("NFKD")
    .replace(/\p{Mark}/gu, "")
    .toLowerCase()
    .replace(/\s+/g, " ");
export function hNumber(raw: string): number {
  const n = parseMoney(raw);
  return Number.isFinite(n) ? toCents(n) : 0;
}

export const receiptFor = (tripId: string, file: string): Ticket => ({
  file,
  url: `/api/trips/${tripId}/receipt?file=${encodeURIComponent(file)}&private=1`,
});
export const splitWeights = (e: Expense): [string, number][] =>
  e.splitAmong.map((id) => [id, e.splitShares?.[id] ?? 1]);
// Item and group snapshots are immutable. Reuse the exact integer split while
// editing a payment instead of dividing every expense again on each keystroke.
const shareCache = new WeakMap<Item, Record<string, number>>();
export function shares(item: Item) {
  const loaded = shareCache.get(item);
  if (loaded) return loaded;
  const parts = divideCents(item.base, splitWeights(item.raw), "ledger");
  shareCache.set(item, parts);
  return parts;
}

export function asItem(tripId: string, e: MaybePendingExpense): Item {
  const original = splitWeights(e);
  const sum = original.reduce((n, [, v]) => n + v, 0);
  let mode: Mode = e.splitMode ?? (e.splitShares ? "shares" : "equal");
  let weights = original;
  if (!e.splitMode && e.splitShares) {
    // Prior clients saved arbitrary proportions. Never round-trip the
    // display approximation unless a person explicitly edits the split.
    if (sum === 10000 && original.every(([, v]) => Number.isInteger(v))) mode = "percent";
    else if (sum === toCents(e.amount) && original.every(([, v]) => Number.isInteger(v)))
      mode = "exact";
    else if (original.every(([, v]) => v <= 1e9 && toCents(v) / 100 === v)) {
      weights = original.map(([id, n]) => [id, toCents(n)]);
    } else {
      const portions = divideCents(10000, original);
      mode = "percent";
      weights = original.map(([id]) => [id, portions[id]]);
    }
  }
  return {
    id: e.id,
    description: e.description,
    note: e.note,
    raw: e,
    pending: "pending" in e && !!e.pending,
    cat: e.category as Category,
    paid: e.paidBy,
    day: new Date(e.date).toISOString().slice(0, 10),
    price: toCents(e.amount),
    currency: e.currency,
    quote: e.exchangeRate ?? e.amount / e.amountBase,
    base: toCents(e.amountBase),
    mode,
    weights,
    ticket: e.receipt ? receiptFor(tripId, e.receipt) : undefined,
  };
}
export function asGroup(
  trip: TripData,
  view?: { expenses: MaybePendingExpense[]; payments: Payment[] } | null,
): Group {
  const active = (view ?? trip).payments;
  const permissions = new Map(active.map((p) => [p.id, p.mine]));
  const record = (p: Payment, sender?: string, recipient?: string): Recorded => ({
    ...p,
    method: p.method ?? "unspecified",
    sender,
    recipient,
    quote: p.currency === trip.currency ? 1 : p.exchangeRate,
    mine: permissions.get(p.id) === true,
  });
  const payments = active.map((p) => record(p));
  const log: Group["log"] = [];
  const known = new Set<string>();
  const legacy = (value: Recorded): PaymentEvent => ({
    value,
    action: "register",
    at: 0,
    by: "",
    legacy: true,
  });
  for (const e of trip.settlementHistory ?? []) {
    const stamp = { at: e.at, by: e.actor };
    if ("value" in e) {
      if (e.original) log.push(legacy(record(e.original, e.originalSender, e.originalRecipient)));
      known.add(e.value.id);
      log.push({
        ...stamp,
        action: e.action,
        value: record(e.value, e.sender, e.recipient),
        reason: e.detail ? { text: e.detail } : e.reason ? { key: e.reason } : undefined,
      });
    } else log.push({ ...stamp, action: e.action });
  }
  // Do not invent a creation timestamp, method or author for pre-history records.
  const unlogged = payments.filter((p) => !known.has(p.id)).map(legacy);
  const items = (view ?? trip).expenses.map((e) => asItem(trip.id, e));
  return {
    id: trip.id,
    version: trip.version,
    owner: trip.access === "owner",
    closedAt: trip.closedAt,
    pendingInvites: trip.pendingInvites ?? 0,
    log: [...unlogged, ...log],
    syncing: items.some((x) => x.pending) || payments.some((p) => p.pending),
    name: trip.name,
    kind: trip.kind,
    cover: trip.cover || fallbackCover(trip),
    currency: trip.currency,
    people: trip.members.map((m) => ({
      id: m.id,
      name: m.name,
      linked: !!m.userId,
      removed: !!m.userId && m.inTrip === false,
    })),
    items,
    payments,
  };
}

// Each allocation is computed once per expense, in its saved order.
// The same rule is used for previews, statements and the offline queue.
const books = new WeakMap<Group, ReturnType<typeof computeBook>>();
export function bookValue(g: Group) {
  const previous = books.get(g);
  if (previous) return previous;
  const value = computeBook(g);
  books.set(g, value);
  return value;
}
function computeBook(g: Group) {
  const info = g.people.map((m) => ({ ...m, paid: 0, share: 0, cashflow: 0, balance: 0 }));
  const index = new Map(info.map((row) => [row.id, row]));
  let total = 0;
  for (const x of g.items) {
    if (x.raw.awaitingRate) continue;
    total += x.base;
    const payer = index.get(x.paid);
    if (payer) payer.paid += x.base;
    for (const [id, n] of Object.entries(shares(x))) {
      const row = index.get(id);
      if (row) row.share += n;
    }
  }
  for (const p of g.payments) {
    if (p.awaitingRate) continue;
    const from = index.get(p.from),
      to = index.get(p.to);
    if (from) from.cashflow += toCents(p.amountBase);
    if (to) to.cashflow -= toCents(p.amountBase);
  }
  for (const p of info) p.balance = p.paid - p.share + p.cashflow;
  const pendingRate =
    g.items.some((x) => x.raw.awaitingRate) || g.payments.some((x) => x.awaitingRate);
  const rateOnly =
    pendingRate &&
    !g.items.some((x) => !x.raw.awaitingRate) &&
    !g.payments.some((x) => !x.awaitingRate);
  return {
    total,
    info,
    due: transfers(info),
    pendingRate,
    rateOnly,
    byId: (id: string) => index.get(id),
  };
}
