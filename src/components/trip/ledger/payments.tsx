import {
  useState,
  useRef,
  useEffect,
  useLayoutEffect,
  type FormEvent,
  type ReactNode,
} from "react";
import {
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  ArrowDownLeft,
  ArrowRightLeft,
  Banknote,
  Landmark,
  Wallet,
  Pencil,
  Check,
  CheckCheck,
  FileText,
  History,
  CircleCheck,
  CircleHelp,
  CircleDashed,
  ChevronRight,
  ChevronDown,
  LockKeyhole,
  CircleX,
  Info,
  CalendarDays,
  Equal,
  WalletCards,
  Copy,
} from "lucide-react";
import { useLocale, Avatar, Badge, Next, color, Converted, Picker, Prompt } from "./ui";
import { toast } from "sonner";
import { useT } from "@/i18n/provider";
import { useDayRates } from "../conversion";
import { usePanel, type Page } from "./panel";
import {
  memberName,
  methods,
  afterDay,
  label,
  type Group,
  type Method,
  type Recorded,
  type Currency,
  type PaymentEvent,
} from "./model";
import { CURRENCIES } from "@/lib/types";
import { toCents } from "@/lib/balances";
import { parseMoney } from "@/lib/money-input";
import { dateText, locale, numberText, type Key } from "./words";
import {
  suggested,
  overview,
  latest,
  impacts,
  newDraft,
  asTender,
  quoteUsed,
  allowed,
  evaluatePayment,
  annul,
  delta,
  canManage,
  reasons,
  revisions,
  toDay,
  type Draft,
  type Suggestion,
} from "./settlement";

const payMethods = {
  bank: Landmark,
  cash: Banknote,
  otherMethod: Wallet,
  unspecified: WalletCards,
};
const idFor = (s: Suggestion) => s.from + "~" + s.to;
const chooseDue = (s: Suggestion): Partial<Page> => ({
  tab: "payments",
  step: "pay",
  from: s.from,
  to: s.to,
});
const see = (payment: string): Partial<Page> => ({
  tab: "payments",
  step: "detail",
  payment,
});
const balances = (member?: string): Partial<Page> => ({
  tab: "payments",
  step: "math",
  member,
});
export const payHome = {
  tab: "payments",
  step: undefined,
  payment: undefined,
  from: undefined,
  to: undefined,
  member: undefined,
} as const;
export const reportRoute = { tab: "payments", step: "report" } as const;
function Name({ id, you = true }: { id: string; you?: boolean }) {
  const { me, g } = usePanel(),
    { t } = useLocale();
  return (
    <span className="pay-name">
      <strong>{memberName(g, id)}</strong>
      {you && me === id && <span className="self-label">{t("you")}</span>}
    </span>
  );
}
function Status({ value }: { value: number }) {
  const { money, t } = useLocale();
  const Icon = value < 0 ? ArrowUpRight : value > 0 ? ArrowDownLeft : Check;
  return (
    <span className={"pay-amount num " + color(value)}>
      <Icon size={18} />
      {value ? money(Math.abs(value)) : t("alreadySettled")}
    </span>
  );
}

export function DueList({
  items,
  selected,
  report = false,
}: {
  items: Suggestion[];
  selected?: string;
  report?: boolean;
}) {
  const { g, go } = usePanel(),
    { t, money } = useLocale();
  return (
    <div className="pay-routes">
      {items.map((s) => {
        const key = idFor(s);
        return (
          <button
            type="button"
            className="pay-route"
            data-for={s.from}
            key={key}
            data-to={s.to}
            aria-current={key === selected ? "true" : undefined}
            onClick={() => go(chooseDue(s))}
          >
            <span className="route-party">
              <Avatar g={g} id={s.from} size={35} />
              <Name id={s.from} />
            </span>
            <span className="route-link">
              <span aria-hidden="true" />
              <ArrowRight size={17} />
            </span>
            <span className="route-party">
              <Avatar g={g} id={s.to} size={35} />
              <Name id={s.to} />
            </span>
            <span className="sr-only">
              {t("payFromTo", {
                sender: memberName(g, s.from),
                recipient: memberName(g, s.to),
              })}
            </span>
            <b className="num">{money(s.cents)}</b>
            <ChevronRight className="route-next" size={18} />
            {report && <span className="sr-only">{t("registerPayment")}</span>}
          </button>
        );
      })}
    </div>
  );
}

function DebtRing({ start, pending }: { start: number; pending: number }) {
  const { money, t } = useLocale();
  const resolved = Math.max(0, start - pending);
  const percent = Math.round(start ? (100 * resolved) / start : pending ? 0 : 100);
  const hint =
    start >= pending
      ? t("progressLabel", { amount: money(resolved), total: money(start) })
      : t("outstandingGroup");
  return (
    <span className="debt-ring" title={hint} role="img" aria-label={hint}>
      <svg viewBox="0 0 48 48" aria-hidden="true">
        <circle cx="24" cy="24" r="20" fill="none" strokeWidth="4" />
        <circle
          className="ring-fill"
          cx="24"
          cy="24"
          r="20"
          fill="none"
          strokeWidth="4"
          strokeLinecap="round"
          pathLength="100"
          strokeDasharray={(start ? (100 * resolved) / start : percent) + " 100"}
          transform="rotate(-90 24 24)"
        />
      </svg>
      {pending === 0 ? (
        <Check size={19} aria-hidden="true" />
      ) : (
        <span>{percent === 100 ? "99" : percent}%</span>
      )}
    </span>
  );
}
function Outstanding({ items, selected }: { items: Suggestion[]; selected?: string }) {
  const { g, go, me } = usePanel(),
    { t, money } = useLocale();
  const { pending, start, byId } = overview(g);
  const self = byId(me);
  const [help, explain] = useState(false);
  const [ratio, showRatio] = useState(false);
  return (
    <section className="card pay-open">
      <div className="pay-totals">
        <button
          type="button"
          className="out-total"
          aria-expanded={ratio}
          onClick={() => showRatio(!ratio)}
          data-action="progress"
        >
          <DebtRing start={start} pending={pending} />
          <div>
            <small>{t("outstandingGroup")}</small>
            <strong className="num" data-value="pending">
              {money(pending)}
            </strong>
          </div>
        </button>
        {self && (
          <button className="my-total" onClick={() => go(balances(me))} data-action="my-balance">
            <span>
              <small>
                {t(self.balance < 0 ? "debit" : self.balance > 0 ? "credit" : "balance")}
              </small>
              <Status value={self.balance} />
            </span>
            <ChevronRight size={18} />
          </button>
        )}
      </div>
      {ratio && (
        <div className="paid-ratio">
          <CircleCheck size={16} />
          <span>
            {start >= pending
              ? t("progressLabel", {
                  amount: money(start - pending),
                  total: money(start),
                })
              : t("startBalance") + " · " + money(start)}
          </span>
        </div>
      )}
      <div className="pay-list-head">
        <h2>{t("paymentsHeader")}</h2>
        <button
          className="question-dot"
          type="button"
          aria-expanded={help}
          onClick={() => explain(!help)}
          title={t("whoOwes")}
          aria-label={t("whoOwes")}
        >
          <CircleHelp size={17} />
        </button>
      </div>
      {help && <p className="pay-helper">{t("howSettled")}</p>}
      <DueList items={items} selected={selected} />
      <button className="pay-math" onClick={() => go(balances())} data-action="explain">
        <WalletCards size={17} />
        <span>{t("dueBreakdown")}</span>
        <ChevronRight size={16} />
      </button>
    </section>
  );
}
export function PayHistory({ active, all = false }: { active?: string; all?: boolean }) {
  const { g, go } = usePanel(),
    { t, day, money } = useLocale();
  const entries = latest(g);
  const [more, expand] = useState(false);
  return (
    <section className="card pay-history">
      <div className="pay-list-head">
        <h2>{t("paymentLog")}</h2>
        <History size={17} />
      </div>
      {!entries.length && <p className="pay-helper">{t("noneYet")}</p>}
      {(all || more ? entries : entries.slice(0, 4)).map(({ value: p, action }) => {
        const Icon = action === "void" ? CircleX : payMethods[p.method];
        return (
          <button
            className={"pay-history-row " + action}
            type="button"
            key={p.id}
            data-payment={p.id}
            onClick={() => go(see(p.id))}
            aria-current={active === p.id ? "true" : undefined}
          >
            <span className="method-badge">
              <Icon size={18} />
            </span>
            <span className="grow">
              <span className="pay-trail">
                <b>{g.people.find((m) => m.id === p.from)?.name || p.sender || "—"}</b>{" "}
                <ArrowRight size={14} />{" "}
                <b>{g.people.find((m) => m.id === p.to)?.name || p.recipient || "—"}</b>
              </span>
              <small>
                {day(toDay(p.date))} · {t(p.method)}
              </small>
            </span>
            <span className="pay-history-value">
              <b className="num">
                {p.awaitingRate
                  ? money(toCents(p.amount), p.currency)
                  : money(toCents(p.amountBase))}
              </b>
              {p.pending ? (
                <small>{t("paymentQueued")}</small>
              ) : action !== "register" ? (
                <small>{t(action)}</small>
              ) : p.currency !== g.currency ? (
                <small>{money(toCents(p.amount), p.currency)}</small>
              ) : null}
            </span>
            <ChevronRight size={17} />
          </button>
        );
      })}
      {!all && entries.length > 4 && (
        <button className="pay-math" onClick={() => expand(!more)} aria-expanded={more}>
          {more ? t("showLess") : t("showMoreHistory", { count: entries.length })}
          <ChevronDown size={15} />
        </button>
      )}
    </section>
  );
}
function Settled({ show }: { show: () => void }) {
  const { g, owner } = usePanel(),
    { t, lang } = useLocale();
  if (g.syncing && !g.closedAt)
    return (
      <section className="card done-ledger" role="status">
        <span className="done-seal">
          <CircleDashed size={28} />
        </span>
        <h2>{t("pendingShort")}</h2>
        <p>{t("syncFirst")}</p>
      </section>
    );
  const Icon = g.closedAt ? LockKeyhole : CheckCheck;
  return (
    <section className="card done-ledger">
      <div className="done-seal">
        <Icon size={32} />
      </div>
      <h2>{t(g.closedAt ? "closedGroup" : "settledAll")}</h2>
      <p>
        {g.closedAt
          ? t("lastClosed", {
              date: dateText(lang, afterDay(0, new Date(g.closedAt)), true),
            })
          : t("noPending")}
      </p>
      <button className="btn" data-action="finish" onClick={show}>
        <FileText />
        {t(g.closedAt || !owner ? "seeReport" : "closeReview")}
      </button>
    </section>
  );
}
export function MathPanel() {
  const { g, go, page, me, inspect } = usePanel();
  const { t, money, day } = useLocale();
  const v = overview(g);
  const who =
    v.people.find((p) => p.id === page.member) ?? v.people.find((p) => p.id === me) ?? v.people[0];
  if (!who) return null;
  const rows = impacts(g, who.id);
  return (
    <section className="card math-panel">
      <div className="pay-list-head">
        <h2>{t("dueBreakdown")}</h2>
        <Equal size={19} />
      </div>
      <div className="person-choices">
        {v.people.map((p) => (
          <button
            key={p.id}
            aria-pressed={p.id === who.id}
            data-calc={p.id}
            onClick={() => go(balances(p.id), true)}
          >
            <span>
              <Avatar g={g} id={p.id} size={24} />
              <b>{p.name}</b>
            </span>
            <strong className={"num " + color(p.balance)}>
              {money(p.balance, g.currency, true)}
            </strong>
          </button>
        ))}
      </div>
      <div className="ledger-equation">
        {(
          [
            [t("expensePaid"), who.paid],
            [t("share"), -who.share],
            [t("transfersOut"), who.sent],
            [t("transfersIn"), -who.received],
            [t("fullBalance"), who.balance],
          ] as const
        ).map(([k, n]) => (
          <div key={k}>
            <span>{k}</span>
            <b className={"num " + (k === t("fullBalance") ? color(n) : "")}>
              {money(n, g.currency, true)}
            </b>
          </div>
        ))}
      </div>
      <h3>{t("movements")}</h3>
      {rows.map((row) => {
        const p = row.payment;
        return (
          <button
            className="pay-history-row math-row"
            data-movement={row.id}
            key={row.id}
            onClick={() => (row.item ? inspect(row.item) : go(see(row.id)))}
          >
            {row.item ? (
              <Badge cat={row.item.cat} />
            ) : (
              <span className="method-badge">
                <ArrowRightLeft size={18} />
              </span>
            )}
            <span className="grow">
              <b>
                {row.item
                  ? label(row.item.description, t)
                  : p && memberName(g, p.from) + " → " + memberName(g, p.to)}
              </b>
              <small>
                {day(row.day)} ·{" "}
                {p
                  ? t("payment")
                  : (row.paid ? t("payerMark") + " " + money(row.paid) + " · " : "") +
                    t("share") +
                    " " +
                    money(row.share)}
              </small>
            </span>
            <strong className={"num " + color(row.effect)}>
              {money(row.effect, g.currency, true)}
            </strong>
            <Next />
          </button>
        );
      })}
      {!rows.length && <p className="pay-helper">{t("emptyForPerson")}</p>}
    </section>
  );
}

// The form shows the exact balances it will commit. There is no external payment action.
function Journey({
  from,
  to,
  change,
  snapshot,
}: {
  snapshot?: Recorded;
  from: string;
  to: string;
  change?: (k: "from" | "to", v: string) => void;
}) {
  const { g } = usePanel(),
    { t } = useLocale();
  const end = (side: "from" | "to", id: string) => {
    const name = (side === "from" ? snapshot?.sender : snapshot?.recipient) || memberName(g, id);
    const visible = (
      <>
        <Avatar g={g} id={id} size={38} />
        <span>
          <small>{t(side === "from" ? "paidFrom" : "paidTo")}</small>
          <b>
            {name}
            {change && <ChevronDown size={13} />}
          </b>
        </span>
      </>
    );
    if (!change) return <span className={"pay-stop " + side}>{visible}</span>;
    return (
      <label className={"pay-stop can-pick " + side}>
        {visible}
        <select
          aria-label={t(side === "from" ? "fromLabel" : "toLabel")}
          value={id}
          name={side}
          onChange={(e) => change(side, e.target.value)}
        >
          {g.people.map((p) => (
            <option value={p.id} key={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      </label>
    );
  };
  return (
    <div className="journey">
      {end("from", from)}
      <span className="journey-line" aria-hidden="true">
        <i />
        <span>
          <ArrowRight size={17} />
        </span>
        <i />
      </span>
      {end("to", to)}
    </div>
  );
}
function Changes({ next, title }: { next: Group; title: Key }) {
  const { g } = usePanel(),
    { t, money } = useLocale();
  const rows = delta(g, next);
  return (
    <div className="pay-changes" data-ui="effects">
      <span className="strip-caption">{t(title)}</span>
      {rows.map((r) => (
        <div key={r.id} className="change-line" data-person={r.id}>
          <span className="grow">
            <Avatar g={g} id={r.id} size={22} />
            {memberName(g, r.id)}
          </span>
          <span className="sr-only">
            {t("changeFor", {
              name: memberName(g, r.id),
              before: money(r.old, g.currency, true),
              after: money(r.next, g.currency, true),
            })}
          </span>
          <span className="before num" aria-hidden="true">
            {money(r.old, g.currency, true)}
          </span>
          <ArrowRight size={15} aria-hidden="true" />
          <b className={"num " + (r.next < 0 ? "minus" : "plus")} aria-hidden="true">
            {!r.next && <Check size={14} />} {money(r.next, g.currency, true)}
          </b>
        </div>
      ))}
      {!rows.length && <small>{t("noBalanceChange")}</small>}
    </div>
  );
}
export function LineHead({ children, accessory }: { children: ReactNode; accessory?: ReactNode }) {
  return (
    <div className="pay-list-head">
      <h2>{children}</h2>
      {accessory}
    </div>
  );
}
function Reason({ draft: d, set }: { draft: Draft; set: (patch: Partial<Draft>) => void }) {
  const { t } = useLocale();
  return (
    <div className="pay-reason">
      <label>
        <span>{t("changeReason")}</span>
        <div className="pay-select">
          <select
            value={d.reason}
            name="reason"
            onChange={(e) => set({ reason: e.target.value as Draft["reason"] })}
          >
            {reasons.map((k) => (
              <option key={k} value={k}>
                {t(k)}
              </option>
            ))}
          </select>
          <ChevronDown size={16} />
        </div>
      </label>
      {d.reason === "otherReason" && (
        <label>
          <span>{t("reasonNote")}</span>
          <input
            name="other"
            type="text"
            maxLength={160}
            value={d.other}
            onChange={(e) => set({ other: e.target.value })}
          />
        </label>
      )}
    </div>
  );
}
function More({
  draft: d,
  set,
  startOpen,
}: {
  draft: Draft;
  set: (patch: Partial<Draft>) => void;
  startOpen: boolean;
}) {
  const { t, day, lang } = useLocale();
  const Tag = payMethods[d.method];
  const [show, open] = useState(startOpen);
  const valid = d.day && d.day >= "1900-01-01" && d.day <= afterDay();
  return (
    <div className="pay-options">
      <button
        type="button"
        className="show-options"
        data-action="options"
        aria-expanded={show}
        title={t("addDetails")}
        onClick={() => open(!show)}
      >
        <span>
          <CalendarDays size={16} />
          {valid ? day(d.day) : t("paymentDate")}
        </span>
        <span>
          <Tag size={16} />
          {t(d.method)}
        </span>
        <span className="option-note">
          <Pencil size={14} />
          {d.note ? t("notes") : t("addNote")}
        </span>
        <ChevronDown size={16} />
        <span className="sr-only">{t("addDetails")}</span>
      </button>
      {show && (
        <div className="pay-fields">
          <label>
            <span>{t("paymentDate")}</span>
            <input
              type="date"
              name="date"
              value={d.day}
              lang={lang}
              min="1900-01-01"
              max={afterDay()}
              onChange={(e) => set({ day: e.target.value })}
            />
          </label>
          <label>
            <span>{t("paymentMethod")}</span>
            <div className="pay-select">
              <select
                name="method"
                value={d.method}
                onChange={(e) => set({ method: e.target.value as Method })}
              >
                {d.method === "unspecified" && (
                  <option value="unspecified">{t("unspecified")}</option>
                )}
                {methods.map((k) => (
                  <option key={k} value={k}>
                    {t(k)}
                  </option>
                ))}
              </select>
              <ChevronDown size={16} />
            </div>
          </label>
          <label className="long-field">
            <span>
              {t("payNote")} <small>· {t("optional")}</small>
            </span>
            <input
              type="text"
              name="note"
              placeholder={t("payExample")}
              value={d.note}
              maxLength={240}
              onChange={(e) => set({ note: e.target.value })}
            />
          </label>
        </div>
      )}
    </div>
  );
}
// Instructions are separate from the financial record. Never put a pay-to
// address in a draft, history event, exported CSV or printed statement.
function CollectionDetails({ recipient }: { recipient: string }) {
  const { g } = usePanel();
  const t = useT();
  const [instructions, set] = useState("");
  const path = `/api/trips/${g.id}/pay-to?member=${encodeURIComponent(recipient)}`;
  useEffect(() => {
    const ac = new AbortController();
    void fetch(path, { cache: "no-store", signal: ac.signal })
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (!ac.signal.aborted && typeof data?.payTo === "string") set(data.payTo);
      })
      .catch(() => {
        /* Optional directions never block a payment. */
      });
    return () => ac.abort();
  }, [path]);
  if (!instructions) return null;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(instructions);
      toast.success(t("common.copied"));
    } catch {
      toast.error(t("common.somethingWrong"));
    }
  };
  return (
    <details className="pay-destination">
      <summary>{t("settle.payTo", { name: memberName(g, recipient) })}</summary>
      <div>
        <span>{instructions}</span>
        <button type="button" className="link" onClick={copy}>
          <Copy size={14} />
          {t("common.copy")}
        </button>
      </div>
    </details>
  );
}

function PaymentEditor({
  suggestion,
  old,
  voiding = false,
  onDraft,
}: {
  onDraft: (d: Draft) => void;
  suggestion?: Suggestion;
  old?: Recorded;
  voiding?: boolean;
}) {
  const { g, me, go, commit, notify, dirty, review, page, discardLocal } = usePanel();
  const queued = page.step === "review" ? review : undefined;
  const [discard, askDiscard] = useState(false);
  const { lang, t, money } = useLocale();
  const initial = (): Draft => ({
    ...newDraft(lang, g.currency, suggestion, old),
    reason: voiding ? "notPaid" : "amountMistake",
    ...(queued
      ? {
          id: queued.clientId,
          from: String(queued.body.from),
          to: String(queued.body.to),
          value: numberText(lang, toCents(Number(queued.body.amount))),
          currency: String(queued.body.currency || g.currency),
          note: String(queued.body.note || ""),
          day: toDay(Number(queued.body.date ?? queued.createdAt)),
          method: (queued.body.method || "otherMethod") as Method,
        }
      : {}),
  });
  const [draft, change] = useState<Draft>(initial);
  const sameCurrency = old?.currency === draft.currency;
  const keepBase = sameCurrency && old.amount === parseMoney(draft.value);
  const needsTable =
    !voiding &&
    draft.currency !== g.currency &&
    !(sameCurrency && old.exchangeRate) &&
    !keepBase &&
    draft.day >= "1900-01-01" &&
    draft.day <= afterDay();
  const { result, request, reload } = useDayRates(draft.day, needsTable);
  const quote = quoteUsed(draft.currency, g.currency, old, result?.table);
  const cap = allowed(g, draft.from, draft.to, old);
  const preset = (amount: number) => numberText(lang, asTender(amount, quote));
  // On a currency switch a quote can arrive after the user starts typing.
  // Until the user supplies a value, keep the intended base amount.
  const d = draft.preset !== undefined && quote ? { ...draft, value: preset(draft.preset) } : draft;
  const [saving, busy] = useState(false);
  const manualReason = useRef(false),
    previousLanguage = useRef(lang);
  useLayoutEffect(() => {
    if (previousLanguage.current !== lang) {
      change((d) => {
        const n = parseMoney(d.value);
        return Number.isFinite(n) ? { ...d, value: numberText(lang, toCents(n)) } : d;
      });
    }
    previousLanguage.current = lang;
  }, [lang]);
  const editing = !!old;
  const set = (patch: Partial<Draft>) => {
    if (saving) return;
    if (patch.reason) manualReason.current = true;
    dirty(true);
    const next = { ...d, preset: patch.value === undefined ? d.preset : undefined, ...patch };
    if (old && !voiding && !manualReason.current) {
      next.reason =
        next.from !== old.from || next.to !== old.to
          ? "personMistake"
          : next.currency !== old.currency || parseMoney(next.value) !== old.amount
            ? "amountMistake"
            : "detailsMistake";
    }
    change(next);
    onDraft(
      next.preset !== undefined && quote && next.currency === d.currency
        ? { ...next, value: preset(next.preset) }
        : next,
    );
  };
  const valid = voiding && old ? annul(g, me, old, d) : evaluatePayment(g, me, d, old, quote);
  const issue =
    (g.syncing && editing) || (review && !queued)
      ? "syncFirst"
      : request && !result
        ? "loading"
        : needsTable && !quote
          ? "rateNeeded"
          : valid.error;
  const titleKey = queued
    ? "checkDraft"
    : voiding
      ? "voidTitle"
      : editing
        ? "correctPayment"
        : "registerPayment";
  const submitLabel = voiding
    ? t("voidPayment")
    : editing
      ? t("saveCorrection")
      : t("registerPayment");
  const base = valid.next ? toCents(valid.record.amountBase) : 0;
  const partial = !!valid.next && base < cap;
  const close = () => go(old ? see(old.id) : payHome, true);
  const setPerson = (side: "from" | "to", id: string) => {
    const alt = side === "from" ? "to" : "from";
    set({ [side]: id, ...(d[alt] === id ? { [alt]: d[side] } : {}) });
  };
  const setUnit = (unit: Currency) => {
    if (unit === d.currency) return;
    if (old?.currency === unit)
      set({ currency: unit, value: numberText(lang, toCents(old.amount)) });
    else set({ currency: unit, value: "", preset: base || cap });
  };
  const apply = async (e: FormEvent) => {
    e.preventDefault();
    if (saving || !valid.next || issue) return;
    busy(true);
    try {
      const result = await commit({
        action: voiding ? "void" : old ? "correct" : "register",
        value: valid.record,
        reason: d.reason,
        detail: d.other.trim(),
      });
      if (result) {
        dirty(false);
        go(result.id ? see(result.id) : payHome, true, true);
        notify(
          result.queued
            ? "paymentQueued"
            : voiding
              ? "paymentRemoved"
              : old
                ? "paymentFixed"
                : "paymentSaved",
        );
      }
    } finally {
      busy(false);
    }
  };
  const beforeAndAfter = valid.next ? (
    <Changes next={valid.next} title={editing ? "afterChange" : "afterPay"} />
  ) : null;
  return (
    <form
      className={"card pay-editor" + (editing ? " editing-payment" : "")}
      data-form={voiding ? "void" : editing ? "correct" : "pay"}
      onSubmit={apply}
      noValidate
    >
      <LineHead
        accessory={
          editing ? (
            <button type="button" className="link muted" onClick={close}>
              {t("cancel")}
            </button>
          ) : (
            <span className="top-money">
              <ArrowRightLeft size={19} />
            </span>
          )
        }
      >
        {t(titleKey)}
      </LineHead>
      {queued && (
        <p className="pay-helper" role="status">
          {t("reviewDraft")}
        </p>
      )}
      <Journey
        from={d.from}
        to={d.to}
        change={(editing || queued) && !voiding ? setPerson : undefined}
      />
      {!old && d.to !== me && g.people.some((m) => m.id === d.to && m.linked && !m.removed) && (
        <CollectionDetails key={g.id + d.to} recipient={d.to} />
      )}
      {old && (
        <div className="pay-was">
          <small>{t("previousEntry")}</small>
          <b>
            {memberName(g, old.from)} → {memberName(g, old.to)}
          </b>
          <b className="num">{money(toCents(old.amount), old.currency)}</b>
        </div>
      )}
      {voiding ? (
        <p className="pay-helper void-hint">{t("voidExplain")}</p>
      ) : (
        <>
          <div className="pay-input">
            <div className="pay-label">
              <label htmlFor="amount-paid">{t("actualAmount")}</label>
              {cap > 0 && quote && asTender(cap, quote) > 0 && (
                <span className="shortcuts">
                  {cap > 1 && asTender(Math.floor(cap / 2), quote) > 0 && (
                    <button
                      type="button"
                      data-action="half"
                      onClick={() => set({ value: preset(Math.floor(cap / 2)) })}
                    >
                      {t("half")}
                    </button>
                  )}
                  <button
                    type="button"
                    data-action="full"
                    onClick={() => set({ value: preset(cap) })}
                  >
                    {t("fullDue")}
                  </button>
                </span>
              )}
            </div>
            <div
              className={
                "currency-field" +
                (issue &&
                issue !== "samePayment" &&
                issue !== "reasonRequired" &&
                issue !== "invalidDay"
                  ? " incorrect"
                  : "")
              }
            >
              <input
                id="amount-paid"
                name="amount"
                inputMode="decimal"
                autoComplete="off"
                type="text"
                maxLength={16}
                value={d.value}
                aria-invalid={
                  !!issue && ["invalidPayment", "excessPayment", "tinyPayment"].includes(issue)
                }
                aria-describedby={issue ? "payment-issue" : "settlement-status"}
                onFocus={(e) => e.currentTarget.select()}
                onChange={(e) => set({ value: e.target.value })}
                style={d.value.length > 9 ? { fontSize: "22px" } : undefined}
              />
              <Picker
                title={t("currencyLabel")}
                value={d.currency}
                items={CURRENCIES.map(({ code }) => ({
                  key: code,
                  text: code,
                }))}
                set={setUnit}
              />
            </div>
            <div className="pay-field-hint" id="settlement-status">
              {d.currency !== g.currency && (
                <small>
                  {keepBase || quote?.saved
                    ? t("retainedRate")
                    : quote
                      ? t(quote.exact ? "marketRate" : "estimatedRate")
                      : null}
                  {quote && (
                    <>
                      {" "}
                      · <Converted quote={quote.source / quote.base} currency={d.currency} />
                    </>
                  )}
                  {result && !quote && (
                    <button type="button" className="link" onClick={reload}>
                      {t("tryAgain")}
                    </button>
                  )}
                  {base > 0 && (
                    <>
                      {" "}
                      · <b>{money(base)}</b>
                    </>
                  )}
                </small>
              )}
              {valid.next && !editing && (
                <span className={partial ? "" : "plus"} role="status">
                  {partial ? <CircleDashed size={15} /> : <CircleCheck size={15} />}
                  {partial
                    ? t("partial") + " · " + t("remaining", { amount: money(cap - base) })
                    : t("doneFull")}
                </span>
              )}
              {issue && issue !== "reasonRequired" && (
                <span
                  id="payment-issue"
                  className={issue === "samePayment" ? "muted" : "minus"}
                  role="status"
                >
                  {t(issue)} {issue === "excessPayment" && t("maxAllowed", { amount: money(cap) })}
                </span>
              )}
            </div>
          </div>
        </>
      )}
      {!voiding && <More draft={d} set={set} startOpen={false} />}
      {old && <Reason draft={d} set={set} />}
      {queued && (
        <button
          type="button"
          className="link muted"
          data-action="discard-pending"
          onClick={() => askDiscard(true)}
        >
          {t("discardLocal")}
        </button>
      )}
      {discard && (
        <Prompt
          title="leave"
          body={t("keepLocal")}
          onCancel={() => askDiscard(false)}
          onConfirm={() => {
            askDiscard(false);
            void discardLocal();
          }}
        />
      )}
      {voiding && issue && issue !== "reasonRequired" && (
        <p className="minus" role="alert">
          {t(issue)}
        </p>
      )}
      {issue === "reasonRequired" && (
        <small role="status" className="minus reason-hint" id="payment-issue">
          {t(issue)}
        </small>
      )}
      <div aria-live="polite" className="preview-effect">
        {beforeAndAfter}
      </div>
      <div className="pay-submit">
        <button
          data-action={voiding ? "confirm-void" : editing ? "save-correction" : "record"}
          className={"btn wide" + (voiding ? " destructive" : "")}
          disabled={!valid.next || !!issue || saving}
          type="submit"
        >
          {voiding ? <CircleX /> : <Check />}
          {saving ? t("saving") : submitLabel}
        </button>
        {!voiding && (
          <small>
            <Info size={14} />
            {t(old ? "correctionHelp" : "recordInfo")}
          </small>
        )}
      </div>
    </form>
  );
}

export function PaymentLog({ id }: { id: string }) {
  const { g } = usePanel(),
    { t, lang, money } = useLocale();
  const events = revisions(g, id).reverse();
  const datetime = new Intl.DateTimeFormat(locale[lang], {
    day: "numeric",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
  return (
    <details className="pay-audit" open={events.length > 1}>
      <summary>
        <History size={16} />
        {t("changeLog")} <span>{events.length}</span>
        <ChevronDown size={15} />
      </summary>
      <ol>
        {events.map(({ action, value: p, at, reason, by }, i) => (
          <li key={i}>
            <div>
              <b>{t(at ? action : p.pending ? "paymentQueued" : "legacyPayment")}</b>
              <span className="num">{money(toCents(p.amount), p.currency)}</span>
            </div>
            <small>
              {p.sender || memberName(g, p.from)} → {p.recipient || memberName(g, p.to)} ·{" "}
              {t(p.method)} · {dateText(lang, toDay(p.date), true)}
            </small>
            {p.currency !== g.currency && (
              <small>
                {money(toCents(p.amountBase))}
                {p.quote && (
                  <>
                    {" "}
                    · <Converted currency={p.currency} quote={p.quote} />
                  </>
                )}
              </small>
            )}
            {p.note && <p>{p.note}</p>}
            {reason && <p>{label(reason, t)}</p>}
            {!!at && (
              <small>
                {by} · {datetime.format(new Date(at))}
              </small>
            )}
          </li>
        ))}
      </ol>
    </details>
  );
}
function PayDetail({ event, first }: { event: PaymentEvent; first?: Suggestion }) {
  const { t, lang, money } = useLocale(),
    { g, go, me } = usePanel();
  const { action, value: p } = event,
    voided = action === "void",
    editable = !voided && canManage(g, p, me);
  const Icon = voided ? CircleX : action === "correct" ? Pencil : Check;
  const Method = payMethods[p.method];
  const open = first ? chooseDue(first) : reportRoute;
  return (
    <section className={"card proof-payment" + (voided ? " cancelled" : "")}>
      <div className="proof-top">
        <span className="proof-mark">
          <Icon size={24} />
        </span>
        <h2>
          {t(
            voided
              ? "paymentRemoved"
              : action === "correct"
                ? "paymentFixed"
                : p.pending
                  ? "paymentQueued"
                  : "paymentSaved",
          )}
        </h2>
        <strong className="num" data-value="recorded">
          {p.awaitingRate ? money(toCents(p.amount), p.currency) : money(toCents(p.amountBase))}
        </strong>
        {!p.awaitingRate && p.currency !== g.currency && (
          <small>
            {money(toCents(p.amount), p.currency)}
            {p.quote && (
              <>
                {" "}
                · <Converted currency={p.currency} quote={p.quote} />
              </>
            )}
          </small>
        )}
      </div>
      <Journey from={p.from} to={p.to} snapshot={p} />
      <div className="proof-facts">
        <small>
          <CalendarDays size={15} />
          {dateText(lang, toDay(p.date), true)}
        </small>
        <small>
          <Method size={15} />
          {t(p.method)}
        </small>
      </div>
      {p.note && <p className="proof-note">{p.note}</p>}
      {voided ? (
        <div className="proof-disclaimer">
          <Info size={16} />
          {t("voidedInfo")}
        </div>
      ) : null}
      {editable && (
        <div className="proof-actions">
          <button
            className="btn outline slim"
            data-action="correct"
            onClick={() => go({ step: "correct", payment: p.id })}
          >
            <Pencil /> {t("correctPayment")}
          </button>
          <button
            className="link minus"
            data-action="void"
            onClick={() => go({ step: "void", payment: p.id })}
          >
            <CircleX size={16} /> {t("voidPayment")}
          </button>
        </div>
      )}
      <PaymentLog id={p.id} />
      <div className="proof-bottom">
        <button className="btn wide" data-action="next" onClick={() => go(open)}>
          {first ? t("nextPayment") : t(g.closedAt || !g.owner ? "seeReport" : "closeReview")}{" "}
          <ArrowRight />
        </button>
      </div>
    </section>
  );
}

export function Payments() {
  const { g, me, go, page, revision, dirty, review } = usePanel();
  const { t } = useLocale();
  const [draft, remember] = useState<{
    route: string;
    version: string;
    value: Draft;
  } | null>(null);
  const list = suggested(g, me);
  const event = page.payment ? latest(g).find((r) => r.value.id === page.payment) : undefined;
  const picked = page.from ? list.find((r) => r.from === page.from && r.to === page.to) : list[0];
  const showing = !!(page.step || page.payment);
  const history =
    page.step === "detail" || page.step === "void" || page.step === "correct" || !!page.payment;
  const back = () =>
    go(
      event && (page.step === "void" || page.step === "correct") ? see(event.value.id) : payHome,
      true,
    );
  const hasDue = !!list.length;
  const math = page.step === "math" || (!hasDue && !history);
  const can = event && event.action !== "void" && canManage(g, event.value, me);
  const id =
    page.step + "_" + (page.payment || "") + "_" + (page.from || "") + "_" + (page.to || "");
  // Pin edits to the group revision, even if new balances reorder or remove the active suggestion.
  const stale = draft?.route === id && draft.version !== revision ? draft.value : null;
  const onDraft = (value: Draft) => remember({ route: id, version: revision, value });

  const side = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (!showing || !side.current) return;
    const detail = side.current;
    if (detail.getClientRects().length) {
      detail.focus({ preventScroll: true });
      if (window.matchMedia("(max-width:820px)").matches)
        window.scrollTo({ top: 0, behavior: "instant" });
      else if (detail.getBoundingClientRect().top < 0)
        detail.scrollIntoView({ block: "start", behavior: "instant" });
    }
  }, [id, showing]);
  useEffect(() => {
    function escape(event: KeyboardEvent) {
      if (
        event.key === "Escape" &&
        showing &&
        !event.defaultPrevented &&
        !document.querySelector("dialog[open],.kn details[open]") &&
        !(event.target instanceof HTMLSelectElement)
      ) {
        event.preventDefault();
        back();
      }
    }
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  });
  return (
    <div className={"pay-board" + (showing ? " pay-taken" : "")} key={g.id}>
      <div className="pay-list">
        {hasDue ? (
          <Outstanding
            items={list}
            selected={!stale && !math && !history && picked ? idFor(picked) : undefined}
          />
        ) : (
          <Settled show={() => go(reportRoute)} />
        )}
        {!hasDue && (
          <button
            className="pay-math settled-details"
            data-action="explain"
            onClick={() => go(balances(me))}
          >
            <WalletCards size={17} />
            <span>{t("dueBreakdown")}</span>
            <ChevronRight size={16} />
          </button>
        )}
        <PayHistory active={event?.value.id} />
      </div>
      <div className="pay-pane" ref={side} tabIndex={-1} data-step={page.step || "home"}>
        <button className="pay-back" onClick={back}>
          <ArrowLeft size={17} />
          {event && (page.step === "void" || page.step === "correct")
            ? t("paymentDetail")
            : t("backPayments")}
        </button>
        {stale ? (
          <section className="card pay-stale pay-missing" role="alert">
            <Info size={19} />
            <p>{t("outOfDate")}</p>
            <div className="pay-was">
              <small>{t("unsavedPayment")}</small>
              <b>
                {memberName(g, stale.from)} → {memberName(g, stale.to)}
              </b>
              <b className="num">
                {stale.value} {stale.currency}
              </b>
            </div>
            {stale.note && <p className="proof-note">{stale.note}</p>}
            <button
              type="button"
              className="btn outline"
              onClick={() => {
                dirty(false);
                go(payHome, true, true);
              }}
            >
              {t("reloadChanges")}
            </button>
          </section>
        ) : review && page.step === "review" && !g.closedAt ? (
          <PaymentEditor key={review.clientId + revision} onDraft={onDraft} />
        ) : math ? (
          <MathPanel />
        ) : history && event ? (
          can && (page.step === "correct" || page.step === "void") ? (
            <PaymentEditor
              key={id + revision}
              onDraft={onDraft}
              old={event.value}
              voiding={page.step === "void"}
            />
          ) : (
            <PayDetail key={event.value.id} event={event} first={list[0]} />
          )
        ) : !history && picked && !g.closedAt ? (
          <PaymentEditor key={id + revision} onDraft={onDraft} suggestion={picked} />
        ) : (
          <div className="card pay-missing" key={revision}>
            <Info />
            <p>{t("missingRecord")}</p>
            <button type="button" className="btn outline" onClick={back}>
              {t("backPayments")}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
