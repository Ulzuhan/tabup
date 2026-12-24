import {
  bookValue,
  afterDay,
  methods,
  shares,
  type Group,
  type GroupEvent,
  type PaymentEvent,
  type Recorded,
  type Currency,
  type Method,
  type Source,
  type Item,
} from "./model";
import { toAmount, toCents, convertCents } from "@/lib/balances";
import { newClientId } from "@/lib/write-queue";
import { CURRENCIES } from "@/lib/types";
import { parseMoney } from "@/lib/money-input";
import { numberText, type Key, type Lang } from "./words";

export type Suggestion = ReturnType<typeof bookValue>["due"][number];
export const toDay = (date: number) => new Date(date).toISOString().slice(0, 10);
export const payChanges = (g: Group) =>
  g.log.filter((item): item is PaymentEvent => "value" in item);
export const groupChanges = (g: Group) =>
  g.log.filter((item): item is GroupEvent => !("value" in item));
export const revisions = (g: Group, id: string) => payChanges(g).filter((e) => e.value.id === id);
export function latest(g: Group) {
  const list = new Map<string, PaymentEvent>();
  for (const row of payChanges(g)) list.set(row.value.id, row);
  return [...list.values()].reverse().sort((a, b) => b.value.date - a.value.date || b.at - a.at);
}
export function overview(g: Group) {
  const value = bookValue(g);
  const pending = value.due.reduce((a, x) => a + x.cents, 0);
  const start = value.info.reduce((a, p) => a + Math.max(0, p.paid - p.share), 0);
  const totals = new Map(value.info.map((p) => [p.id, { ...p, sent: 0, received: 0 }]));
  let paid = 0;
  for (const row of g.payments) {
    if (row.awaitingRate) continue;
    const amount = toCents(row.amountBase);
    paid += amount;
    const sender = totals.get(row.from),
      recipient = totals.get(row.to);
    if (sender) sender.sent += amount;
    if (recipient) recipient.received += amount;
  }
  const people = Array.from(totals.values());
  const balanced = !value.pendingRate && people.every((p) => p.balance === 0);
  return { ...value, pending, start, paid, people, balanced };
}
export type Impact = {
  item?: Item;
  payment?: Recorded;
  day: string;
  id: string;
  effect: number;
  share: number;
  paid: number;
};
export function impacts(g: Group, id: string): Impact[] {
  const rows: Impact[] = [];
  for (const x of g.items) {
    if (x.raw.awaitingRate) continue;
    const share = shares(x)[id] ?? 0,
      paid = x.paid === id ? x.base : 0;
    if (share || paid)
      rows.push({
        item: x,
        id: x.id,
        day: x.day,
        effect: paid - share,
        paid,
        share,
      });
  }
  for (const p of g.payments) {
    if (p.awaitingRate) continue;
    if (p.from === id || p.to === id)
      rows.push({
        payment: p,
        id: p.id,
        day: toDay(p.date),
        effect: toCents(p.amountBase) * (p.from === id ? 1 : -1),
        share: 0,
        paid: 0,
      });
  }
  return rows.sort((a, b) => b.day.localeCompare(a.day));
}
export function consistent(g: Group) {
  const { total, people, paid, due } = overview(g);
  const sum = (key: "paid" | "share" | "sent" | "received" | "balance") =>
    people.reduce((n, p) => n + p[key], 0);
  if (
    sum("balance") !== 0 ||
    sum("paid") !== total ||
    sum("share") !== total ||
    sum("sent") !== paid ||
    sum("received") !== paid
  )
    return false;
  const active = new Map(g.payments.map((p) => [p.id, p]));
  const records = latest(g).filter((e) => e.action !== "void");
  if (
    records.length !== active.size ||
    records.some((e) => {
      const p = active.get(e.value.id);
      return !p || !same(p, e.value);
    })
  )
    return false;
  const remaining = new Map(people.map((p) => [p.id, p.balance]));
  for (const row of due) {
    remaining.set(row.from, (remaining.get(row.from) ?? 0) + row.cents);
    remaining.set(row.to, (remaining.get(row.to) ?? 0) - row.cents);
  }
  return people.every(
    (p) => p.balance === p.paid - p.share + p.sent - p.received && remaining.get(p.id) === 0,
  );
}
export function suggested(g: Group, me: string) {
  // Keep the real routes, put the viewer's transfers first.
  const mine = (r: Suggestion) => Number([r.from, r.to].includes(me));
  return bookValue(g)
    .due.slice()
    .sort((a, b) => mine(b) - mine(a));
}
export const reasons = [
  "amountMistake",
  "personMistake",
  "detailsMistake",
  "duplicatePayment",
  "notPaid",
  "otherReason",
] as const;
export type Draft = {
  id: string;
  from: string;
  to: string;
  value: string;
  preset?: number;
  currency: Currency;
  method: Method;
  day: string;
  note: string;
  reason: (typeof reasons)[number];
  other: string;
};
export function newDraft(
  lang: Lang,
  base: string,
  s: Suggestion | undefined,
  entry?: Recorded,
): Draft {
  return {
    id: entry?.id ?? newClientId(),
    from: entry?.from ?? s?.from ?? "",
    to: entry?.to ?? s?.to ?? "",
    value: entry ? numberText(lang, toCents(entry.amount)) : s ? numberText(lang, s.cents) : "",
    currency: entry?.currency ?? base,
    method: entry ? entry.method : "bank",
    day: entry ? toDay(entry.date) : afterDay(),
    note: entry?.note ?? "",
    reason: "amountMistake",
    other: "",
  };
}
export const canManage = (g: Group, p: Recorded, me: string) =>
  !g.closedAt && !p.pending && Boolean(me && (g.owner || p.mine));
export function without(g: Group, target?: Recorded): Group {
  return target ? { ...g, payments: g.payments.filter((p) => p.id !== target.id) } : g;
}
export function allowed(g: Group, from: string, to: string, old?: Recorded) {
  const base = bookValue(without(g, old));
  const owing = base.info.find((r) => r.id === from),
    receiving = base.info.find((r) => r.id === to);
  if (!owing || !receiving || from === to) return 0;
  const current = old && from === old.from && to === old.to ? toCents(old.amountBase) : 0;
  // Correcting metadata must be possible even after the underlying expenses changed.
  return Math.max(current, Math.min(-owing.balance, receiving.balance), 0);
}
// Use both rates rather than a rounded ratio for the first conversion.
export type Quote = { source: number; base: number; exact?: boolean; saved?: boolean };
export function quoteUsed(
  currency: Currency,
  base: string,
  old?: Recorded,
  table?: { rates: Record<string, number>; exact: boolean },
): Quote | undefined {
  if (currency === base) return { source: 1, base: 1, exact: true };
  if (old?.currency === currency && old.exchangeRate)
    return { source: old.exchangeRate, base: 1, saved: true, exact: old.rateAvailable };
  const unit = (s: string) => (s === "EUR" ? 1 : (table?.rates?.[s] ?? 0));
  const f = unit(currency),
    b = unit(base);
  if (f > 0 && b > 0) return { source: f, base: b, exact: table?.exact };
}
export function asTender(n: number, q?: Quote) {
  if (!q) return 0;
  let v = convertCents(n, q.base, q.source) ?? 0;
  // Don't round up past the balance when a single tender cent costs several base cents.
  if ((convertCents(v, q.source, q.base) ?? 0) > n) v--;
  return Math.max(v, 0);
}
function same(a: Recorded, b: Recorded) {
  return (
    a.from === b.from &&
    a.to === b.to &&
    a.currency === b.currency &&
    a.method === b.method &&
    a.date === b.date &&
    a.amount === b.amount &&
    a.amountBase === b.amountBase &&
    a.quote === b.quote &&
    (a.note ?? "") === (b.note ?? "")
  );
}
export function delta(g: Group, next: Group) {
  const before = bookValue(g),
    after = bookValue(next);
  return before.info
    .map((p) => ({ id: p.id, old: p.balance, next: after.byId(p.id)!.balance }))
    .filter((r) => r.old !== r.next);
}
export function reasonFor(d: Pick<Draft, "reason" | "other">): Source | undefined {
  if (d.reason === "otherReason")
    return d.other.trim() && d.other.trim().length <= 160 ? { text: d.other.trim() } : undefined;
  return reasons.includes(d.reason) ? { key: d.reason } : undefined;
}
type Evaluation = { error: Key; next?: never } | { error?: never; next: Group; record: Recorded };
function error(key: Key): Evaluation {
  return { error: key };
}
function finish(g: Group, event: PaymentEvent): Evaluation {
  const record = event.value;
  const next = {
    ...g,
    payments: [
      ...(event.action === "void" ? [] : [record]),
      ...g.payments.filter((x) => x.id !== record.id),
    ],
    log: [...g.log, event],
  };
  if (!consistent(next)) return error("reviewMismatch");
  return { next, record };
}
export function evaluatePayment(
  g: Group,
  me: string,
  d: Draft,
  original?: Recorded,
  rate?: Quote,
  at = Date.now(),
): Evaluation {
  if (g.closedAt || !g.people.some((m) => m.id === me && m.linked)) return error("paymentAccess");
  if (original) {
    const found = g.payments.find((x) => x.id === d.id);
    if (!found || original.id !== found.id || !same(found, original)) return error("conflict");
    if (!canManage(g, found, me)) return error("paymentAccess");
  } else if (!d.id || revisions(g, d.id).length) return error("conflict");
  if (
    !d.from ||
    !d.to ||
    d.from === d.to ||
    ![d.from, d.to].every((k) => g.people.some((p) => p.id === k))
  )
    return error("differentPeople");
  if (
    (d.method === "unspecified"
      ? original?.method !== "unspecified"
      : !methods.includes(d.method)) ||
    !CURRENCIES.some((x) => x.code === d.currency)
  )
    return error("invalidPayment");
  const n = parseMoney(d.value);
  if (!Number.isFinite(n) || n <= 0) return error("invalidPayment");
  const amount = toCents(n);
  const unchanged = original?.currency === d.currency && original.amount === n;
  const quote = unchanged ? original.quote : rate ? rate.source / rate.base : undefined;
  const base = unchanged
    ? toCents(original.amountBase)
    : rate
      ? convertCents(amount, rate.source, rate.base)
      : null;
  if (base === null) return error("rateNeeded");
  if (!base) return error("tinyPayment");
  const max = allowed(g, d.from, d.to, original);
  if (max <= 0) return error("wrongFlow");
  if (base > max) return error("excessPayment");
  const unchangedDate = original && d.day === toDay(original.date);
  const date = unchangedDate ? original.date : Date.parse(d.day + "T12:00:00Z");
  if (
    !/^\d{4}-\d{2}-\d{2}$/.test(d.day) ||
    !Number.isFinite(date) ||
    toDay(date) !== d.day ||
    (!unchangedDate && (d.day < "1900-01-01" || d.day > afterDay(0, new Date(at))))
  )
    return error("invalidDay");
  if (d.note.trim().length > 240) return error("longNote");
  const value: Recorded = {
    id: d.id,
    from: d.from,
    to: d.to,
    date,
    method: d.method,
    note: d.note.trim(),
    currency: d.currency,
    amount: toAmount(amount),
    amountBase: toAmount(base),
    mine: true,
    quote,
  };
  if (original && same(original, value)) return error("samePayment");
  const reason = original ? reasonFor(d) : undefined;
  if (original && !reason) return error("reasonRequired");
  return finish(g, {
    action: original ? "correct" : "register",
    value,
    at,
    by: me,
    reason,
  });
}
export function annul(
  g: Group,
  me: string,
  p: Recorded,
  d: Pick<Draft, "reason" | "other">,
  at = Date.now(),
): Evaluation {
  const current = g.payments.find((x) => x.id === p.id);
  if (!current || !same(current, p)) return error("conflict");
  if (!canManage(g, current, me) || !g.people.some((m) => m.id === me && m.linked))
    return error("paymentAccess");
  const reason = reasonFor(d);
  if (!reason) return error("reasonRequired");
  return finish(g, { action: "void", by: me, at, value: current, reason });
}
