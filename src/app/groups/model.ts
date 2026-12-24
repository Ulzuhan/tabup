import type { TripKind } from "@/lib/types";
import { toCents } from "@/lib/balances";
import { intl, type Translator, type Lang } from "./i18n";

export const covers = [
  "tram",
  "pagoda",
  "loft",
  "york",
  "peaks",
  "cove",
  "tower",
  "forest",
  "aurora",
  "coast",
] as const;
export type Cover = (typeof covers)[number];

const images = import.meta.glob<string>("./art/*.svg", {
  eager: true,
  query: "?url",
  import: "default",
});
export function art(name: Cover) {
  return images["./art/" + name + ".svg"];
}

export type Tab = "groups" | "archive" | "fixed";
export type Layout = "grid" | "list";

export type Preferences = {
  cover: Cover | "";
  pinned: boolean;
  archived: boolean;
};
export type Summary = Preferences & {
  closedAt?:number;
  id: string;
  name: string;
  currency: string;
  kind: TripKind;
  owned: boolean;
  people: string[];
  balance: number | null;
  expenseCount: number;
  paymentCount: number;
  lastAt: number;
  groupOpen: boolean;
  estimated: boolean;
};
export type Group = Omit<Summary, "cover"> & { cover: Cover };
export type Movement = {
  key: string;
  groupId: string;
  category: string;
  label: string;
  currency: string;
  amount: number;
  date: number;
  payment: boolean;
};
export type Activity = { items: Movement[]; next?: string };
export type Overview = {
  tripLimit: number | null;
  groups: Summary[];
  activity: Activity;
};
export type Entry = Movement & {
  payer?: string;
  amountBase?: number;
  awaitingRate?: boolean;
  estimated?: boolean;
};
export type State =
  "incoming" | "outgoing" | "even" | "emptyBalance" | "unclaimed";
export type Filter = {
  state: State | "all" | "open";
  code: string;
  kind: TripKind | "all";
  sort: "recent" | "nameSort";
  include: boolean;
};
export const none: Filter = {
  state: "all",
  code: "all",
  kind: "all",
  sort: "recent",
  include: false,
};
export const norm = (x: string) =>
  x
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .toLowerCase()
    .replace(/ß/g, "ss")
    .trim();
export const personCount = (n: number, t: Translator) =>
  n === 1 ? t("onePerson") : t("headCount", { n });
export const countLabel = (n: number, t: Translator) =>
  n === 1 ? t("oneGroup") : t("count", { n });
export const expenseLabel = (n: number, t: Translator) =>
  n === 0 ? t("noExpenses") : n === 1 ? t("oneExpense") : t("expenses", { n });

// Keep the server-provided amounts in the ledger's two decimal places,
// including converted yen. Only suppress trailing zeros when appropriate.
const formatters = new Map<string, Intl.NumberFormat>();
export function formatMoney(
  cents: number,
  code: string,
  lang: Lang,
  showCurrency = true,
) {
  const frac =
    cents % 100 === 0 && ["JPY", "KRW", "ISK"].includes(code) ? 0 : 2;
  const key = [lang, code, showCurrency, frac].join(":");
  let f = formatters.get(key);
  if (!f) {
    f = new Intl.NumberFormat(intl[lang], {
      ...(showCurrency
        ? {
            style: "currency",
            currency: code,
            currencyDisplay: ["USD", "EUR", "GBP", "JPY"].includes(code)
              ? "narrowSymbol"
              : "code",
          }
        : {}),
      useGrouping: "always",
      minimumFractionDigits: frac,
      maximumFractionDigits: frac,
    });
    formatters.set(key, f);
  }
  return f.format(cents / 100);
}

// A deterministic fallback is purely visual. Opening an old group writes nothing.
export function fallbackCover(g: Pick<Summary, "kind" | "id">): Cover {
  if (g.kind === "home") return "loft";
  if (g.kind === "couple") return "cove";
  const pool: Cover[] = [
    "tram",
    "pagoda",
    "york",
    "peaks",
    "tower",
    "forest",
    "aurora",
    "coast",
  ];
  return pool[parseInt(g.id.slice(-6), 16) % pool.length] ?? "peaks";
}
export function describe(summary: Summary) {
  const g: Group = {
    ...summary,
    cover: summary.cover || fallbackCover(summary),
  };
  const left = g.balance === null ? 0 : toCents(g.balance);
  const state: State =
    g.balance === null
      ? "unclaimed"
      : !g.expenseCount && !g.paymentCount
        ? "emptyBalance"
        : left > 0
          ? "incoming"
          : left < 0
            ? "outgoing"
            : "even";
  const index = norm([g.name, ...g.people, g.currency].join(" "));
  return { g, name: g.name, index, state, left, recent: g.lastAt };
}
export type Row = ReturnType<typeof describe>;
export type CurrencyRow = {
  code: string;
  incoming: number;
  outgoing: number;
  rows: Row[];
};
const preferred = ["EUR", "JPY", "USD", "GBP"];
export function byMoney(items: Row[]) {
  const sums = new Map<string, CurrencyRow>();
  for (const row of items) {
    const { g, left } = row;
    if (!left) continue;
    const totals = sums.get(g.currency) ?? {
      code: g.currency,
      incoming: 0,
      outgoing: 0,
      rows: [] as Row[],
    };
    if (left > 0) totals.incoming += left;
    else totals.outgoing -= left;
    totals.rows.push(row);
    sums.set(g.currency, totals);
  }
  const order = (s: string) =>
    preferred.includes(s) ? preferred.indexOf(s) : 99;
  return Array.from(sums.values()).sort(
    (x, y) => order(x.code) - order(y.code) || x.code.localeCompare(y.code),
  );
}
export function match(
  rows: Row[],
  tab: Tab,
  filter: Filter,
  q: string,
  lang: Lang,
) {
  const terms = norm(q).split(/\s+/);
  return rows
    .filter(
      ({ g, index, state, left }) =>
        (tab === "archive" ? g.archived : !g.archived || filter.include) &&
        (filter.code === "all" || g.currency === filter.code) &&
        (filter.kind === "all" || g.kind === filter.kind) &&
        (filter.state === "all" ||
          (filter.state === "open" ? !!left : filter.state === state)) &&
        terms.every((part) => index.includes(part)),
    )
    .sort(
      (a, b) =>
        Number(!!b.g.pinned) - Number(!!a.g.pinned) ||
        (filter.sort === "nameSort"
          ? a.name.localeCompare(b.name, intl[lang])
          : b.recent - a.recent || a.name.localeCompare(b.name, intl[lang])),
    );
}

export type Recent = { row: Row; entry: Movement };
export function recentFor(rows: Row[], activity: Activity): Recent[] {
  const byID = new Map(rows.map((r) => [r.g.id, r]));
  return activity.items.flatMap((entry) => {
    const row = byID.get(entry.groupId);
    return row ? [{ row, entry }] : [];
  });
}
export const initials = (name: string) =>
  name
    .trim()
    .split(/\s+/)
    .slice(0, 2)
    .map((x) => Array.from(x)[0])
    .join("")
    .toUpperCase();
export function ages(date: number, now: number, lang: Lang, t: Translator) {
  const ago = Math.floor((now - date) / 60000);
  if (ago < -1)
    return new Intl.DateTimeFormat(intl[lang], { dateStyle: "medium" }).format(
      new Date(date),
    );
  if (ago <= 0) return t("now");
  if (ago > 1440 && ago < 2880) return t("yesterday");
  return new Intl.RelativeTimeFormat(intl[lang], {
    numeric: "always",
    style: "short",
  }).format(
    -Math.floor(ago >= 1440 ? ago / 1440 : ago >= 60 ? ago / 60 : ago),
    ago >= 1440 ? "day" : ago >= 60 ? "hour" : "minute",
  );
}
