import { label, memberName, afterDay, type Group } from "./model";
import { dictionary, numberText, type Key, type Lang } from "./words";
import { toCents } from "@/lib/balances";
import { overview, latest, toDay, impacts, consistent } from "./settlement";

// Distinct sections let a reader sum active payments without counting their edits twice.
// Monetary cells are integer cents until the final localized serialization.
const fields = [
  "sectionColumn",
  "group",
  "stateColumn",
  "referenceColumn",
  "typeColumn",
  "date",
  "concept",
  "payMember",
  "paidFrom",
  "paidTo",
  "currencyColumn",
  "originalColumn",
  "baseColumn",
  "expensePaid",
  "share",
  "transfersOut",
  "transfersIn",
  "netMovement",
  "fullBalance",
  "paymentMethod",
  "notes",
  "changeReason",
  "byColumn",
  "eventDate",
] as const satisfies readonly Key[];
type Cell = (typeof fields)[number];
type Line = Partial<Record<Cell, string | number>>;
export function reportRows(group: Group, lang: Lang) {
  const t = dictionary(lang),
    name = (id: string) => memberName(group, id);
  const g = overview(group);
  if (group.syncing || g.pendingRate || !consistent(group)) throw Error("Invalid report");
  const rows: Line[] = [];
  const push = (section: Key, item: Line) =>
    rows.push({ sectionColumn: t(section), group: group.name, ...item });
  const stateColumn = t(group.closedAt ? "isClosed" : g.balanced ? "alreadySettled" : "groupOpen");
  const ids = new Map<string, string>();
  const expenses = new Map(group.items.map((x, i) => [x.id, "G-" + (i + 1)]));
  for (const e of group.log)
    if ("value" in e && !ids.has(e.value.id)) ids.set(e.value.id, "T-" + (ids.size + 1));
  const ref = (id: string) => ids.get(id);
  const expense = (id: string) => expenses.get(id);
  const known = latest(group);
  for (const [key, n] of [
    ["totalGroup", g.total],
    ["paidSum", g.paid],
    ["outstandingGroup", g.pending],
  ] as const) {
    push("printedSummary", { stateColumn, typeColumn: t(key), baseColumn: n });
  }
  for (const p of g.people)
    push("dueBreakdown", {
      payMember: p.name,
      expensePaid: p.paid,
      share: p.share,
      transfersOut: p.sent,
      transfersIn: p.received,
      fullBalance: p.balance,
    });
  for (const d of g.due)
    push("paymentsHeader", {
      paidFrom: name(d.from),
      paidTo: name(d.to),
      baseColumn: d.cents,
      stateColumn: t("pendingShort"),
    });
  for (const x of group.items)
    push("expenses", {
      date: x.day,
      referenceColumn: expense(x.id),
      concept: label(x.description, t),
      typeColumn: t(x.cat),
      paidFrom: name(x.paid),
      currencyColumn: x.currency,
      originalColumn: x.price,
      baseColumn: x.base,
      notes: label(x.note, t),
    });
  for (const { value: p, action } of known)
    if (action !== "void")
      push("payments", {
        date: toDay(p.date),
        referenceColumn: ref(p.id),
        stateColumn: t(action),
        paidFrom: name(p.from),
        paidTo: name(p.to),
        paymentMethod: t(p.method),
        currencyColumn: p.currency,
        originalColumn: toCents(p.amount),
        baseColumn: toCents(p.amountBase),
        notes: p.note,
      });
  for (const m of g.people)
    for (const row of impacts(group, m.id)) {
      const { item: x, payment: p } = row;
      push("movements", {
        payMember: m.name,
        referenceColumn: x ? expense(row.id) : ref(row.id),
        typeColumn: t(x ? "data" : "payment"),
        date: row.day,
        concept: x
          ? label(x.description, t)
          : t("payFromTo", { sender: name(p!.from), recipient: name(p!.to) }),
        expensePaid: x ? row.paid : undefined,
        share: x ? row.share : undefined,
        transfersOut: p?.from === m.id ? toCents(p.amountBase) : undefined,
        transfersIn: p?.to === m.id ? toCents(p.amountBase) : undefined,
        netMovement: row.effect,
      });
    }
  for (const e of group.log) {
    const audit = {
      typeColumn: t(e.at ? e.action : "legacyPayment"),
      byColumn: e.by,
      eventDate: e.at ? new Date(e.at).toISOString() : "",
      changeReason: label(e.reason, t),
    };
    if ("value" in e) {
      const p = e.value;
      push("changeLog", {
        ...audit,
        referenceColumn: ref(p.id),
        date: toDay(p.date),
        paidFrom: p.sender || name(p.from),
        paidTo: p.recipient || name(p.to),
        currencyColumn: p.currency,
        originalColumn: toCents(p.amount),
        baseColumn: toCents(p.amountBase),
        paymentMethod: t(p.method),
        notes: p.note,
      });
    } else push("activityLog", audit);
  }
  return rows;
}
export function csv(g: Group, lang: Lang) {
  const t = dictionary(lang),
    separator = lang === "en" ? "," : ";";
  function cell(content: string | number | undefined) {
    if (content === undefined) return "";
    if (typeof content === "number") return numberText(lang, content);
    const text = content.replace(/(?![\t\n\r])\p{Cc}/gu, "");
    const unsafe = /^[\s\p{Cf}]*[=+\-@\t\r\n＝＋－＠]/u.test(text);
    return '"' + (unsafe ? "'" : "") + text.replaceAll('"', '""') + '"';
  }
  const head = fields.map((k) => cell(t(k, { currency: g.currency }))).join(separator);
  return (
    "\uFEFF" +
    [
      head,
      ...reportRows(g, lang).map((line) => fields.map((k) => cell(line[k])).join(separator)),
    ].join("\r\n") +
    "\r\n"
  );
}
export function download(g: Group, lang: Lang) {
  const blob = new Blob([csv(g, lang)], { type: "text/csv;charset=utf-8" });
  const link = document.createElement("a"),
    url = URL.createObjectURL(blob);
  link.href = url;
  link.download =
    "TabUp-" +
    g.name
      .normalize("NFKC")
      .replace(/[^\p{L}\p{N}_-]+/gu, "-")
      .slice(0, 80) +
    "-" +
    afterDay() +
    ".csv";
  link.hidden = true;
  document.body.appendChild(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 30000);
}
