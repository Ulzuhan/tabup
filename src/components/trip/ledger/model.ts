import { createContext } from "react";
import type { CATEGORIES, Expense, Payment, TripKind } from "@/lib/types";
import type { TripData, MaybePendingExpense } from "../types";
import type { Cover } from "@/app/groups/model";
import { fallbackCover } from "@/app/groups/model";
import { divideCents, toCents } from "@/lib/balances";
import { parseMoney } from "@/lib/money-input";
import type { Key } from "./words";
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
export type Group = {
  id: string;
  name: string;
  kind: TripKind;
  cover: Cover;
  currency: string;
  people: Member[];
  items: Item[];
  payments: Payment[];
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
export const shares = (item: Item) => divideCents(item.base, splitWeights(item.raw), "ledger");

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
  return {
    id: trip.id,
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
    items: (view ?? trip).expenses.map((e) => asItem(trip.id, e)),
    payments: (view ?? trip).payments,
  };
}

// Each allocation is computed once per expense, in its saved order.
// The same rule is used for previews, statements and the offline queue.
export function bookValue(g: Group) {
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
  return { total, info, pendingRate, rateOnly, byId: (id: string) => index.get(id) };
}
