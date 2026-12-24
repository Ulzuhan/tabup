import { ExpenseConflict } from "./ledger/reconcile";
import { useSyncText } from "@/components/sync/words";
import { useState, useEffect, useEffectEvent, useRef, useLayoutEffect, useMemo } from "react";
import { createPortal } from "react-dom";
import {
  ArrowLeft,
  ArrowUp,
  ArrowDown,
  ArrowRight,
  Check,
  Trash2,
  Info,
  Plus,
  NotebookPen,
  Equal,
  ChartPie,
  Percent,
  Coins,
  ChevronDown,
  ChevronRight,
  RefreshCw,
  UsersRound,
} from "lucide-react";
import {
  draft,
  amountChanged,
  switchMode,
  withPeople,
  evaluate,
  selected,
  fillRemainder,
  expenseBody,
  type Draft,
} from "./ledger/editor";
import {
  shares,
  asItem,
  bookValue,
  asGroup,
  type Group,
  memberName,
  modes,
  modeLong,
  hNumber,
  type Item,
} from "./ledger/model";
import { CURRENCIES } from "@/lib/types";
import { numberText, locale } from "./ledger/words";
import {
  useLocale,
  Picker,
  DateField,
  Badge,
  Avatar,
  Bar,
  categoryIds,
  Rounding,
  Prompt,
  color,
  Stack,
} from "./ledger/ui";
import { useCategoryName } from "@/components/category-icon";
import { useServerError } from "@/i18n/provider";
import type { Expense, Payment } from "@/lib/types";
import type { TripData } from "./types";
import { useConversion, Conversion } from "./conversion";
import { toCents } from "@/lib/balances";
import { AttachField, uploadPhoto, type Reading } from "./ledger/receipts";
const icons = {
  equal: Equal,
  shares: ChartPie,
  percent: Percent,
  exact: Coins,
};
const jump = (id: string) => {
  const section = document.getElementById(id);
  section?.focus({ preventScroll: true });
  section?.scrollIntoView({
    block: "start",
    behavior: matchMedia("(prefers-reduced-motion:reduce)").matches ? "instant" : "smooth",
  });
};
function startOfEdit(d: Draft, g: Group) {
  return d.original ? g.items.find((x) => x.id === d.original?.id) : undefined;
}
type SplitProps = {
  g: Group;
  me: string;
  ledger: ReturnType<typeof bookValue>;
  d: Draft;
  set: (d: Draft) => void;
  ev: ReturnType<typeof evaluate>;
  tried: boolean;
};
function SplitEditor({ g, me, ledger, d, set, ev, tried }: SplitProps) {
  const { t, money, lang, names } = useLocale();
  const { allocations, base, price, off, issue, validPrice, weights } = ev;
  const old = startOfEdit(d, g),
    oldNet = old ? (old.paid === me ? old.base : 0) - (shares(old)[me] ?? 0) : 0;
  const current = ledger.byId(me)?.balance ?? 0;
  const future = current - oldNet + (d.who === me ? base : 0) - (allocations[me] ?? 0);
  const isEqual = d.mode === "equal",
    exact = d.mode === "exact",
    percentage = d.mode === "percent";
  const original = d.currency !== g.currency;
  const mismatch = !!off && (percentage || (exact && validPrice));
  const message = issue
    ? t(issue, {
        n: percentage
          ? numberText(lang, Math.abs(off), true) + " %"
          : money(Math.abs(off), d.currency),
      })
    : "";
  const sum = weights.reduce((s, [, v]) => s + v, 0);
  const value = (v: number) =>
    percentage ? numberText(lang, v, true) + " %" : money(v, d.currency);
  const allocated = validPrice && !issue;
  const all = g.people.every((m) => d.ids.includes(m.id));
  return (
    <section className="card split-card" id="split" tabIndex={-1} aria-labelledby="split-title">
      <button className="back-general" onClick={() => jump("general")}>
        <ArrowUp size={15} />
        <span>{d.text.trim() || t(d.cat)}</span>
      </button>
      <div className="section-title">
        <h2 id="split-title">{t("split")}</h2>
        <span className="muted">{names(d.ids.length)}</span>
      </div>
      <div role="group" className="methods" aria-label={t("splitHow")}>
        {modes.map((mode) => {
          const Icon = icons[mode];
          return (
            <button
              key={mode}
              aria-pressed={mode === d.mode}
              data-mode={mode}
              title={t(modeLong[mode])}
              onClick={() => {
                if (mode !== d.mode) set(switchMode(d, lang, mode));
              }}
            >
              <Icon size={18} />
              {mode === "percent" ? (
                <>
                  <span aria-hidden="true">%</span>
                  <span className="sr-only">{t(mode)}</span>
                </>
              ) : (
                <span>{t(mode)}</span>
              )}
            </button>
          );
        })}
      </div>
      <div className="share-head">
        <strong>{t(modeLong[d.mode])}</strong>
        {!all ? (
          <button
            className="link"
            onClick={() =>
              set(
                withPeople(
                  d,
                  lang,
                  g.people.map((m) => m.id),
                ),
              )
            }
          >
            {t("allIn")}
          </button>
        ) : (
          <span className="num">{validPrice ? money(base) : "—"}</span>
        )}
      </div>
      <Bar g={g} parts={allocated ? d.ids.map((id) => [id, allocations[id]]) : weights} />
      <div className="parts">
        {g.people.map((m) => {
          const id = m.id,
            included = d.ids.includes(id),
            raw = d.weights[id] ?? "",
            w = hNumber(raw);
          const visibleSum = allocated && included;
          const last = included && d.ids.length === 1;
          return (
            <div
              key={id}
              className={"part-edit" + (included ? "" : " excluded") + (isEqual ? " auto" : "")}
            >
              <label className="include">
                <input
                  type="checkbox"
                  name="members"
                  value={id}
                  checked={included}
                  disabled={last}
                  title={last ? t("lastSeat") : undefined}
                  onChange={() => set(selected(d, id, lang, g))}
                  aria-label={t(included ? "exclude" : "addTo", {
                    name: m.name,
                  })}
                />
                <span className="ck">
                  <Check size={14} strokeWidth={3} />
                </span>
                <Avatar g={g} id={id} size={32} />
                <span className="grow">
                  <b>{m.name}</b>
                  {d.who === id ? (
                    <small>{t("payerMark")}</small>
                  ) : id === me ? (
                    <small>{t("you")}</small>
                  ) : null}
                </span>
              </label>
              {!included ? (
                <span className="muted">{t("excluded")}</span>
              ) : (
                <>
                  {!isEqual && (
                    <label className="portion">
                      <input
                        aria-label={m.name + " · " + t(d.mode)}
                        aria-invalid={!w && (tried || !!raw)}
                        inputMode="decimal"
                        type="text"
                        maxLength={14}
                        autoComplete="off"
                        value={raw}
                        onFocus={(e) => e.currentTarget.select()}
                        onChange={(e) =>
                          set({
                            ...d,
                            dirty: true,
                            autoExact: false,
                            weights: { ...d.weights, [id]: e.target.value },
                          })
                        }
                      />
                      {(percentage || exact) && <span>{percentage ? "%" : d.currency}</span>}
                    </label>
                  )}
                  {(!exact || original) && (
                    <strong className="num">{visibleSum ? money(allocations[id]) : "—"}</strong>
                  )}
                </>
              )}
            </div>
          );
        })}
      </div>
      <div className="split-check" aria-live="polite">
        {(percentage || exact) && !!d.ids.length && (
          <div className="total-split">
            <span>{t("splitTotal")}</span>
            <b className={"num " + (mismatch ? "minus" : "")}>
              {value(sum)} / {value(percentage ? 10000 : price)}
            </b>
            {!issue && <Check size={16} className="plus" />}
          </div>
        )}
        {issue && (tried || d.amount || !exact) && (
          <div className="adjust">
            <span className="minus">{message}</span>
            {mismatch && !!d.ids.length && (
              <button
                className="link"
                data-action="rest"
                onClick={() => set(fillRemainder(d, lang))}
              >
                <RefreshCw size={14} />
                {t("balanceRest")}
              </button>
            )}
          </div>
        )}
        {isEqual && allocated && <Rounding g={g} ids={d.ids} base={base} />}
        {d.ids.length === 1 && (
          <span className="hint">
            <Info size={15} />
            {t("lastSeat")}
          </span>
        )}
        {isEqual && d.ids.length > 1 && !issue && (!allocated || base % d.ids.length === 0) && (
          <span className="hint">
            <Info size={15} />
            {t("seatHint")}
          </span>
        )}
        {d.mode === "shares" && d.ids.length > 1 && !issue && (
          <span className="hint">
            <Info size={15} />
            {t("ratioHint", {
              name: memberName(g, d.ids[0]),
              own: numberText(lang, weights[0][1], true),
              total: numberText(lang, sum, true),
            })}
          </span>
        )}
        {original && validPrice && (
          <span className="hint">{t("converted", { code: g.currency })}</span>
        )}
      </div>
      {me && (
        <div className="change">
          <div>
            <span>{t("balance")}</span>
            <strong className="num">{money(current, g.currency, true)}</strong>
          </div>
          <ArrowRight />
          <div>
            <span>{t("after")}</span>
            <strong className={"num " + (allocated ? color(future) : "")}>
              {allocated ? money(future, g.currency, true) : "—"}
            </strong>
          </div>
        </div>
      )}
    </section>
  );
}
export interface ExpenseStart {
  original?: Expense;
  editing?: boolean;
  recovered?: boolean;
  focus?: "split" | "receipt";
  version: number;
}
type Props = {
  trip: TripData;
  view: { expenses: Expense[]; payments: Payment[] } | null;
  start: ExpenseStart;
  sheet: boolean;
  onClose: () => void;
  onRemove?: (e: Expense) => Promise<boolean>;
  onSubmit: (body: Record<string, unknown>, editing: boolean) => Promise<boolean>;
};
export function ExpenseDialog({ trip, view, start, sheet, onClose, onSubmit, onRemove }: Props) {
  const { t, money, lang } = useLocale(),
    categoryName = useCategoryName(),
    serverError = useServerError();
  const g = useMemo(() => asGroup(trip, view), [trip, view]);
  const ledger = useMemo(() => bookValue(g), [g]);
  const me = trip.you ?? "";
  const say = useSyncText();
  const [basis, setBasis] = useState({ original: start.original, version: start.version });
  const item = useMemo(
    () => (basis.original ? asItem(trip.id, basis.original) : undefined),
    [basis.original, trip.id],
  );
  const [d, update] = useState(() => draft(g, me || g.people[0]?.id || "", lang, item));
  const [busy, saving] = useState(false),
    [loading, reading] = useState(false),
    [tried, validate] = useState(false),
    [removing, remove] = useState(false),
    [leaving, ask] = useState(false),
    [error, fail] = useState(""),
    [note, expand] = useState(!!d.note);
  const savingNow = useRef(false);
  const conversion = useConversion(
    true,
    { currency: d.currency, amount: d.amount, date: d.day },
    g.currency,
    start.editing ? basis.original : undefined,
  );
  const ev = evaluate(d, conversion.baseAmount ? toCents(conversion.baseAmount) : 0);
  const { price, valid, validPrice, validDay } = ev;
  const removed =
    (!!d.who && !g.people.some((p) => p.id === d.who)) ||
    d.ids.some((id) => !g.people.some((p) => p.id === id));
  const stale = !!trip.closedAt || removed || (!!start.editing && trip.version !== basis.version);
  const disabled = busy || loading || stale;
  const shell = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const dialog = shell.current;
    const scroll = document.body.style.overflow;
    if (dialog) {
      dialog.showModal();
      document.body.style.overflow = "hidden";
    } else window.scrollTo(0, 0);
    heading.current?.focus({ preventScroll: true });
    return () => {
      if (dialog) {
        dialog.close();
        document.body.style.overflow = scroll;
      }
    };
  }, []);
  const closeEdit = () => {
    if (savingNow.current) return;
    if (d.dirty) ask(true);
    else onClose();
  };
  // Register once for the entire editor lifetime. During a history traversal
  // the parent can synchronously re-render, so replacing this listener on
  // every keystroke risks missing the Back event on Chromium.
  const pop = useEffectEvent((e: PopStateEvent) => {
    e.stopImmediatePropagation();
    if (!savingNow.current && !d.dirty && !removing && !leaving) {
      onClose();
      return;
    }
    history.pushState({ ...history.state, tabupEntry: true }, "");
    if (!savingNow.current) {
      if (removing) remove(false);
      else ask(true);
    }
  });
  const key = useEffectEvent((e: KeyboardEvent) => {
    if (e.key !== "Escape" || sheet || document.querySelector("dialog[open]")) return;
    e.preventDefault();
    closeEdit();
  });
  const unload = useEffectEvent((e: BeforeUnloadEvent) => {
    if (!d.dirty && !savingNow.current) return;
    e.preventDefault();
    e.returnValue = true;
  });
  useLayoutEffect(() => {
    window.addEventListener("popstate", pop, true);
    window.addEventListener("beforeunload", unload);
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("popstate", pop, true);
      window.removeEventListener("beforeunload", unload);
      window.removeEventListener("keydown", key);
    };
  }, []);
  const set = (next: Draft) => {
    fail("");
    update(next);
  };
  const patch = (changes: Partial<Draft>) => set({ ...d, ...changes, dirty: true });
  const currencyNames = new Intl.DisplayNames(locale[lang], {
    type: "currency",
  });
  useEffect(() => {
    const target = start.focus;
    if (!target) return;
    if (target === "split" || target === "receipt") {
      const tid = requestAnimationFrame(() => {
        const element = document.getElementById(target);
        element?.focus({ preventScroll: true });
        element?.scrollIntoView({ block: "nearest" });
      });
      return () => cancelAnimationFrame(tid);
    }
  }, [start.focus]);
  async function save() {
    if (disabled || savingNow.current) return;
    validate(true);
    if (!valid || !conversion.ready) {
      jump(!price ? "amount" : !validDay ? "general" : ev.issue ? "split" : "amount");
      return;
    }
    savingNow.current = true;
    saving(true);
    fail("");
    try {
      let data = d;
      if (d.ticket?.photo) {
        const { ticket } = await uploadPhoto(g.id, trip.youAccount, d.ticket.photo);
        data = { ...d, ticket };
        update(data);
      }
      const body = expenseBody(
        data,
        !!start.editing,
        conversion.expectedBase,
        basis.version,
        categoryName(d.cat),
      );
      if (await onSubmit(body, !!start.editing)) return;
    } catch (e) {
      fail(serverError(e, "expense.saveFailed"));
    }
    savingNow.current = false;
    saving(false);
  }
  function attach(ticket?: Draft["ticket"], info?: Reading) {
    update((current) => {
      const next = { ...current, ticket, dirty: true };
      if (!info) return next;
      if (info.merchant && !current.text) next.text = info.merchant;
      if (
        !current.titleChanged &&
        !current.text &&
        categoryIds.includes(info.category as Item["cat"])
      )
        next.cat = info.category as Item["cat"];
      if (!start.editing && !current.amount) {
        if (info.date && /^\d{4}-\d{2}-\d{2}$/.test(info.date)) next.day = info.date;
        if (info.currency && CURRENCIES.some((c) => c.code === info.currency))
          next.currency = info.currency;
        if (info.total && info.total > 0)
          return amountChanged(next, numberText(lang, toCents(info.total)), lang);
      }
      return next;
    });
  }
  function amount(v: string) {
    set(amountChanged(d, v, lang));
  }
  const amountError = (tried || !!d.amount) && !price;
  const content = (
    <div className="tu-trip-ledger">
      <div className="workspace editing">
        <div className="composer" ref={heading} tabIndex={-1}>
          <div className="composer-heading">
            <button
              className="icon-only outline"
              aria-label={t("back")}
              onClick={() => closeEdit()}
            >
              <ArrowLeft />
            </button>
            <div>
              <span>
                {g.name} <ChevronRight size={13} /> {t("expenses")}
              </span>
              <h1>{t(start.editing ? "editExpense" : "newExpense")}</h1>
            </div>
            {start.editing && item && onRemove && (
              <button
                className="danger icon-only"
                aria-label={t("delete")}
                title={t("delete")}
                disabled={disabled}
                onClick={() => remove(true)}
              >
                <Trash2 />
              </button>
            )}
          </div>
          {stale ? (
            <ExpenseConflict
              key={trip.version}
              trip={trip}
              editing={start.editing}
              g={g}
              mine={d}
              busy={busy || loading}
              apply={(next, latest) => {
                setBasis({ original: latest ?? basis.original, version: trip.version });
                set(next);
                expand(!!next.note);
                validate(false);
                requestAnimationFrame(() => heading.current?.focus());
              }}
            />
          ) : (
            start.recovered && (
              <p className="card hint" role="status">
                {say("reviewCopy")} · {say("withheld")}
              </p>
            )
          )}
          <fieldset className="columns editor-columns" disabled={busy || stale}>
            <section className="card general" id="general" tabIndex={-1} aria-label={t("general")}>
              <div className="money-block">
                <label htmlFor="amount" className="control-label">
                  {t(d.currency === g.currency ? "amount" : "original")}
                </label>
                <div className="money-field">
                  <input
                    id="amount"
                    className={"num magnitude" + (d.amount.length > 8 ? " long" : "")}
                    type="text"
                    autoComplete="off"
                    inputMode="decimal"
                    maxLength={14}
                    placeholder={numberText(lang, 0)}
                    value={d.amount}
                    aria-invalid={amountError}
                    onChange={(e) => amount(e.currentTarget.value)}
                    onFocus={(e) => e.currentTarget.select()}
                  />
                  <label className="currency">
                    <span>{d.currency}</span>
                    <ChevronDown size={17} />
                    <select
                      aria-label={t("moneyLabel")}
                      value={d.currency}
                      onChange={(e) =>
                        patch({
                          currency: e.currentTarget.value as Item["currency"],
                        })
                      }
                    >
                      {CURRENCIES.map(({ code }) => (
                        <option key={code} value={code}>
                          {code} · {currencyNames.of(code)}
                        </option>
                      ))}
                    </select>
                  </label>
                </div>
                {amountError && (
                  <p className="alert hint" role="alert">
                    {t("badAmount")}
                  </p>
                )}
                {d.currency !== g.currency && price > 0 && (
                  <div className="rate">
                    <Conversion quote={conversion} id="entry-conversion" />
                    {start.editing && item && !conversion.saved && (
                      <small>
                        {t("before")} · {money(item.price, item.currency)} → {money(item.base)}
                      </small>
                    )}
                    {conversion.saved && <p className="hint">{t("rateHint")}</p>}
                  </div>
                )}
                {start.editing &&
                  item &&
                  item.currency !== g.currency &&
                  d.currency === g.currency && (
                    <div className="rate">
                      <div className="rate-title">
                        <span>{t("before")}</span>
                        <strong className="num">
                          {money(item.price, item.currency)} → {money(item.base)}
                        </strong>
                      </div>
                      <p className="hint">{t("nowBase")}</p>
                    </div>
                  )}
              </div>
              <label>
                <span className="control-label">
                  {t("concept")}
                  <span className="optional">{t("optional")}</span>
                </span>
                <input
                  id="text"
                  className="text-input"
                  placeholder={t("autoTitle", { name: t(d.cat) })}
                  maxLength={200}
                  autoComplete="off"
                  value={d.text}
                  onChange={(e) => patch({ text: e.currentTarget.value, titleChanged: true })}
                />
              </label>
              <div className="pair-fields">
                <div>
                  <span className="control-label">{t("payer")}</span>
                  <Picker
                    value={d.who}
                    title={t("payer")}
                    icon={<Avatar g={g} id={d.who} size={24} />}
                    items={g.people.map((p) => ({
                      key: p.id,
                      text: p.name + (me === p.id ? " · " + t("you") : ""),
                    }))}
                    set={(who) => patch({ who })}
                  />
                </div>
                <div>
                  <span className="control-label">{t("date")}</span>
                  <DateField s={d.day} set={(day) => patch({ day })} />
                  {tried && !validDay && (
                    <span role="alert" className="alert hint">
                      {t("badDate")}
                    </span>
                  )}
                </div>
              </div>
              <div className="cat-line">
                <div className="grow">
                  <span className="control-label">{t("category")}</span>
                  <Picker
                    value={d.cat}
                    title={t("category")}
                    icon={<Badge cat={d.cat} />}
                    items={categoryIds.map((key) => ({ key, text: t(key) }))}
                    set={(cat) => patch({ cat })}
                  />
                </div>
                {!note && (
                  <button className="link add-note" onClick={() => expand(true)}>
                    <Plus size={15} />
                    {t("addNote")}
                  </button>
                )}
              </div>
              {note && (
                <label className="add-note-label">
                  <span className="control-label">
                    <NotebookPen size={14} />
                    {t("notes")}
                  </span>
                  <textarea
                    rows={2}
                    className="text-input"
                    placeholder={t("noteHint")}
                    value={d.note}
                    maxLength={500}
                    onChange={(e) => patch({ note: e.currentTarget.value, noteChanged: true })}
                  />
                </label>
              )}
              <button className="mobile-jump" onClick={() => jump("split")}>
                <Stack g={g} ids={d.ids} limit={3} />
                <span>{t(modeLong[d.mode])}</span>
                <ArrowDown size={16} />
              </button>
              <AttachField
                ticket={d.ticket}
                account={trip.youAccount}
                tripId={trip.id}
                update={attach}
                mismatch={
                  !!item?.ticket &&
                  item.ticket.file === d.ticket?.file &&
                  (item.price !== price || item.currency !== d.currency)
                }
                disabled={disabled}
                loading={loading}
                setLoading={reading}
              />
            </section>
            <SplitEditor {...{ g, me, ledger, d, set, ev, tried }} />
          </fieldset>
          {error && (
            <p className="hint alert" role="alert">
              {error}
            </p>
          )}
          <div className="save-line">
            <button className="link muted cancel-edit" onClick={() => closeEdit()}>
              {t("cancel")}
            </button>
            <button className="mini-share" onClick={() => jump("split")} title={t("jump")}>
              <UsersRound size={17} />
              <span>
                {t("yourShare")}
                <b className="num">
                  {validPrice && !ev.issue ? money(ev.allocations[me] ?? 0) : "—"}
                </b>
              </span>
            </button>
            <button
              className="btn"
              data-action="save"
              onClick={save}
              disabled={disabled || conversion.waiting || conversion.tooSmall}
            >
              <Check />
              {t(busy ? "saving" : start.editing ? "save" : "saveExpense")}
            </button>
          </div>
          {removing && (
            <Prompt
              title="deleteQ"
              body={t("deleteHint")}
              ok="delete"
              onCancel={() => remove(false)}
              onConfirm={async () => {
                if (!item || !onRemove || disabled || savingNow.current) return;
                savingNow.current = true;
                saving(true);
                remove(false);
                const deleted = await onRemove(item.raw);
                savingNow.current = false;
                if (!deleted) saving(false);
              }}
            />
          )}
          {leaving && (
            <Prompt title="leave" dismiss="stay" onCancel={() => ask(false)} onConfirm={onClose} />
          )}
        </div>
      </div>
    </div>
  );
  return sheet ? (
    createPortal(
      <dialog
        aria-label={t("newExpense")}
        className="entry-shell"
        ref={shell}
        onCancel={(e) => {
          e.preventDefault();
          closeEdit();
        }}
      >
        {content}
      </dialog>,
      document.body,
    )
  ) : (
    <main>{content}</main>
  );
}
