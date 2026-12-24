import { divideCents } from "@/lib/balances";
import {
  afterDay,
  splitWeights,
  hNumber,
  type Group,
  type Item,
  type Mode,
  type Category,
  type Currency,
  type Ticket,
} from "./model";
import { numberText, type Lang, type Key } from "./words";
export type Draft = {
  text: string;
  original?: Item;
  titleChanged: boolean;
  note: string;
  noteChanged: boolean;
  cat: Category;
  amount: string;
  currency: Currency;
  who: string;
  day: string;
  ticket?: Ticket;
  mode: Mode;
  ids: string[];
  weights: Record<string, string>;
  dirty: boolean;
  autoExact: boolean;
};
export function draft(g: Group, who: string, lang: Lang, x?: Item): Draft {
  return {
    autoExact: !x || x.mode === "equal",
    text: x?.description ?? "",
    original: x,
    titleChanged: false,
    note: x?.note ?? "",
    noteChanged: false,
    cat: x?.cat ?? "food",
    amount: x ? numberText(lang, x.price) : "",
    currency: x?.currency ?? g.currency,
    who: x?.paid ?? who,
    day: x?.day ?? afterDay(),
    ticket: x?.ticket,
    mode: x?.mode ?? "equal",
    ids: x?.weights.map(([id]) => id) ?? g.people.map((y) => y.id),
    weights: Object.fromEntries(
      (x?.weights ?? []).map(([k, v]) => [k, numberText(lang, v, x?.mode !== "exact")]),
    ),
    dirty: false,
  };
}
export const methodTarget = (mode: Mode, price: number) =>
  mode === "percent" ? 10000 : mode === "exact" ? price : 0;
export function switchMode(d: Draft, lang: Lang, mode: Mode, ids = d.ids) {
  const price = hNumber(d.amount);
  const target = methodTarget(mode, price);
  const weights: Record<string, string> = {};
  const prev = d.ids.map(
    (k) => [k, d.mode === "equal" ? 1 : hNumber(d.weights[k] ?? "")] as [string, number],
  );
  const source = ids.map(
    (k) => [k, ids !== d.ids ? 1 : prev.find(([id]) => id === k)?.[1] || 1] as [string, number],
  );
  const parts = target ? divideCents(target, source) : {};
  for (const id of ids)
    weights[id] =
      mode === "shares"
        ? d.mode === mode
          ? (d.weights[id] ?? "1")
          : "1"
        : numberText(lang, parts[id] ?? 0, mode === "percent");
  return {
    ...d,
    mode,
    ids,
    weights,
    dirty: true,
    autoExact:
      mode === "equal" ||
      (mode === "exact" && (d.mode === "equal" || (d.mode === "exact" && d.autoExact))),
  };
}
export function amountChanged(d: Draft, amount: string, lang: Lang): Draft {
  const next = { ...d, amount, dirty: true };
  if (d.mode === "exact" && d.autoExact) {
    // Recompute from scratch as digits are entered, with no compounding rounding.
    return switchMode({ ...next, mode: "equal" }, lang, "exact");
  }
  return next;
}
export function selected(d: Draft, id: string, lang: Lang, g: Group) {
  if (d.ids.length === 1 && d.ids[0] === id) return d;
  const ids = g.people
    .map((m) => m.id)
    .filter((k) => (k === id ? !d.ids.includes(id) : d.ids.includes(k)));
  return withPeople(d, lang, ids);
}
export function withPeople(d: Draft, lang: Lang, ids: string[]) {
  // Leave deliberate non-uniform amounts intact until the person opts
  // to allocate a remainder. An automatic equal split stays automatic.
  if (d.mode === "equal") return switchMode(d, lang, d.mode, ids);
  const target = methodTarget(d.mode, hNumber(d.amount));
  const even = divideCents(
    target,
    d.ids.map((k) => [k, 1]),
  );
  if (d.mode !== "shares" && d.ids.every((k) => hNumber(d.weights[k] ?? "") === (even[k] ?? 0)))
    return switchMode(d, lang, d.mode, ids);
  const weights = { ...d.weights };
  for (const k of ids) weights[k] ??= d.mode === "shares" ? "1" : "";
  return { ...d, ids, weights, dirty: true };
}
// Keep any historical proportions exactly as stored until the split is
// edited. Display percentages can be rounded without changing the ledger.
export function unchangedSplit(d: Draft) {
  const x = d.original;
  return (
    !!x &&
    d.mode === x.mode &&
    d.ids.length === x.weights.length &&
    x.weights.every(
      ([id, v], i) => id === d.ids[i] && (d.mode === "equal" || hNumber(d.weights[id] ?? "") === v),
    )
  );
}
export function evaluate(d: Draft, converted?: number) {
  const price = hNumber(d.amount);
  const base = converted ?? price;
  const weights: [string, number][] = d.ids.map((id) => [
    id,
    d.mode === "equal" ? 1 : hNumber(d.weights[id] ?? ""),
  ]);
  const preserved = unchangedSplit(d) && !d.original?.raw.splitMode ? d.original : undefined;
  const ledgerWeights = preserved ? splitWeights(preserved.raw) : weights;
  const target = methodTarget(d.mode, price);
  const sum = weights.reduce((n, [, v]) => n + v, 0);
  const off = target ? target - sum : 0;
  let issue: Key | undefined;
  if (!d.ids.length) issue = "noPeople";
  else if (off) issue = off > 0 ? "missing" : "excess";
  else if (!preserved && !weights.every(([, v]) => v > 0)) issue = "inputError";
  const validPrice = price > 0 && base > 0;
  const allocations = issue || !validPrice ? {} : divideCents(base, ledgerWeights, "ledger");
  const validDay =
    !!d.day &&
    d.day >= "1900-01-01" &&
    d.day <= "2100-12-31" &&
    Number.isFinite(new Date(d.day).valueOf());
  const valid = price > 0 && validDay && !issue && !!d.who;
  return {
    price,
    ledgerWeights,
    base,
    weights,
    allocations,
    off,
    issue,
    valid,
    validPrice,
    validDay,
  };
}
export function fillRemainder(d: Draft, lang: Lang) {
  const { off, weights } = evaluate(d);
  const changed = [...weights].reverse().find(([, v]) => v + off > 0);
  if (!changed) {
    // If one adjustment cannot cover the excess, keep the first entries
    // unchanged as far as possible, taking at most the surplus from each.
    const next = { ...d.weights };
    let remaining = -off;
    for (const [id, v] of [...weights].reverse()) {
      const deduction = Math.min(remaining, Math.max(v - 1, 0));
      next[id] = numberText(lang, v - deduction, d.mode !== "exact");
      remaining -= deduction;
    }
    return { ...d, dirty: true, weights: next, autoExact: false };
  }
  const [id, n] = changed;
  return {
    ...d,
    dirty: true,
    autoExact: false,
    weights: {
      ...d.weights,
      [id]: numberText(lang, n + off, d.mode !== "exact"),
    },
  };
}
export function expenseBody(
  d: Draft,
  editing: boolean,
  expectedBase: number | undefined,
  version: number,
  title: string,
) {
  const { valid, price, ledgerWeights } = evaluate(d);
  if (!valid) throw new Error("Invalid expense");
  const old = editing ? d.original?.raw : undefined;
  const preserve = unchangedSplit(d) && !d.original?.raw.splitMode;
  const keepDate = old && new Date(old.date).toISOString().slice(0, 10) === d.day;
  return {
    expenseId: old?.id,
    expectedVersion: editing ? version : undefined,
    description: d.text.trim() || title,
    amount: price / 100,
    expectedBase,
    currency: d.currency,
    paidBy: d.who,
    category: d.cat,
    note: d.note.trim() || (editing ? "" : undefined),
    receipt: d.ticket?.file ?? (old?.receipt ? null : undefined),
    splitAmong: d.ids,
    splitMode: preserve ? undefined : d.mode,
    splitShares:
      d.mode === "equal" ? (editing ? {} : undefined) : Object.fromEntries(ledgerWeights),
    date: keepDate ? old.date : new Date(d.day).getTime(),
  };
}
