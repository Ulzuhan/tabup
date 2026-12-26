import { useEffect, useRef, useState } from "react";
import {
  MessageCircle,
  Copy,
  Trash2,
  ArrowLeft,
  SlidersHorizontal,
  Search,
  X,
  Check,
  Paperclip,
  NotebookPen,
  Pencil,
  Plus,
  ReceiptText,
  ChevronRight,
  Equal,
  ArrowRightLeft,
  Info,
} from "lucide-react";
import { useT } from "@/i18n/provider";
import { ordered, usePanel } from "./panel";
import { normalize, memberName, shares, modeLong, type Item, type Group } from "./model";
import { dateText, numberText, type Translator } from "./words";
import {
  Avatar,
  Bar,
  Next,
  Modal,
  Picker,
  Badge,
  Balance,
  Rounding,
  Converted,
  categoryIds,
  color,
  useLocale,
} from "./ui";
import { Thumb } from "./receipts";
import { toCents } from "@/lib/balances";
export function PersonName({ id }: { id: string }) {
  const { me, g } = usePanel(),
    { t } = useLocale();
  return (
    <span className="person-name">
      <b>{memberName(g, id)}</b>
      {me === id && <small>{t("you")}</small>}
    </span>
  );
}
function Details({ x }: { x: Item }) {
  const { t, money, lang } = useLocale();
  const legacy = useT();
  const { g, me, canEdit, pop, edit, duplicate, remove, comment } = usePanel(),
    editable = canEdit(x),
    accessory = x.ticket,
    values = shares(x);
  const original = x.currency !== g.currency;
  return (
    <article className="card expense-detail" aria-label={t("detail")} data-id={x.id}>
      <div className="detail-body">
        <div className="section-title">
          <div className="expense-id">
            <Badge cat={x.cat} />
            <div className="grow">
              <h2>{x.description}</h2>
              <small>{dateText(lang, x.day, true)}</small>
              {x.raw.fromTripPanel && (
                <span className="tp-provenance">
                  <span aria-hidden="true">tp</span>
                  {t("tripSource")}
                </span>
              )}
            </div>
          </div>
          {editable && (
            <button className="btn outline slim" data-action="edit" onClick={() => edit(x)}>
              <Pencil />
              {t("edit")}
            </button>
          )}
        </div>
        <div className="detail-price">
          <div className="grow">
            <strong className="num">
              {x.raw.awaitingRate ? money(x.price, x.currency) : money(x.base)}
            </strong>
            {original && !x.raw.awaitingRate && (
              <small>
                {money(x.price, x.currency)} · <Converted {...x} />
              </small>
            )}
          </div>
          <div className="paid-by">
            <span>{t("payerMark")}</span>
            <Avatar g={g} id={x.paid} size={25} />
            <b>{memberName(g, x.paid)}</b>
          </div>
        </div>
        {(x.pending || x.raw.by || x.raw.rateAvailable === false) && (
          <p className="hint">
            {[
              x.raw.awaitingRate
                ? legacy("ledger.unpriced")
                : x.pending
                  ? legacy("ledger.pending")
                  : "",
              !x.pending && x.raw.rateAvailable === false && original
                ? legacy("ledger.approx")
                : "",
              x.raw.by ? legacy("trip.enteredBy", { name: x.raw.by }) : "",
            ]
              .filter(Boolean)
              .join(" · ")}
          </p>
        )}
        {x.note && (
          <p className="note">
            <NotebookPen size={15} />
            {x.note}
          </p>
        )}
      </div>
      <div className="detail-body">
        <div className="section-title split-heading">
          <h3>{t(modeLong[x.mode])}</h3>
          {editable && (
            <button className="link" data-action="adjust" onClick={() => edit(x, "split")}>
              {t("splitEdit")}
              <ChevronRight size={15} />
            </button>
          )}
        </div>
        <Bar g={g} parts={x.weights.map(([id]) => [id, values[id]])} />
        <div className="share-rows">
          {x.weights.map(([id, part]) => (
            <div key={id} className="share-row">
              <Avatar g={g} id={id} size={29} />
              <PersonName id={id} />
              {x.mode !== "equal" && (
                <small className="part-value">
                  {x.mode === "percent"
                    ? numberText(lang, part, true) + " %"
                    : x.mode === "shares"
                      ? numberText(lang, part, true) +
                        " / " +
                        numberText(
                          lang,
                          x.weights.reduce((s, [, n]) => s + n, 0),
                          true,
                        )
                      : original
                        ? money(part, x.currency)
                        : ""}
                </small>
              )}
              <strong className="num">{x.raw.awaitingRate ? "—" : money(values[id])}</strong>
            </div>
          ))}
        </div>
        {x.mode === "equal" && <Rounding g={g} ids={x.weights.map(([id]) => id)} base={x.base} />}
        {me && !(me in values) && (
          <p className="hint">
            {t("excluded")} · {memberName(g, me)}
          </p>
        )}
      </div>
      {accessory ? (
        <button
          className="ticket-bar"
          onClick={() => pop({ type: "ticket", ticket: accessory, item: x })}
        >
          <Thumb ticket={accessory} />
          <span className="grow">
            <b>{t("openReceipt")}</b>
            <small>{t("photoLabel")}</small>
          </span>
          <Next />
        </button>
      ) : editable ? (
        <button className="no-slip" onClick={() => edit(x, "receipt")}>
          <Paperclip size={17} />
          {t("attach")}
        </button>
      ) : null}
      {!x.pending && (
        <div className="expense-actions">
          <button className="link" data-action="comments" onClick={() => comment(x.raw)}>
            <MessageCircle />
            {legacy("comments.title")}
            {x.raw.comments ? ` (${x.raw.comments})` : ""}
          </button>
          {!g.closedAt && (
            <button className="link muted" data-action="duplicate" onClick={() => duplicate(x.raw)}>
              <Copy />
              {legacy("expense.duplicate")}
            </button>
          )}
          {editable && (
            <button
              className="icon-only danger"
              data-action="remove"
              title={t("delete")}
              aria-label={t("delete")}
              onClick={() => remove(x.raw)}
            >
              <Trash2 />
            </button>
          )}
        </div>
      )}
      {!editable && !x.pending && (
        <p className="hint readonly">
          <Info size={15} />
          {t("readonly")}
        </p>
      )}
    </article>
  );
}
export type Filters = {
  q: string;
  cat: string;
  payer: string;
  receipt: string;
};
export const clear: Filters = { q: "", cat: "", payer: "", receipt: "" };
export function matches(x: Item, g: Group, t: Translator, f: Filters) {
  if (
    (f.cat && x.cat !== f.cat) ||
    (f.payer && x.paid !== f.payer) ||
    (f.receipt && !!x.ticket !== (f.receipt === "hasReceipt"))
  )
    return false;
  if (!f.q.trim()) return true;
  const text = [
    x.description,
    x.note,
    x.currency,
    x.price / 100,
    (x.price / 100).toFixed(2),
    (x.price / 100).toFixed(2).replace(".", ","),
    t(x.cat),
    memberName(g, x.paid),
    ...x.weights.map(([k]) => memberName(g, k)),
  ].join(" ");
  return normalize(text).includes(normalize(f.q));
}
function FiltersSheet({
  f,
  set,
  close,
}: {
  f: Filters;
  set: (next: Filters) => void;
  close: () => void;
}) {
  const [value, patch] = useState(f);
  const { g } = usePanel(),
    { t } = useLocale();
  const any = { key: "", text: t("any") },
    count = g.items.filter((x) => matches(x, g, t, value)).length;
  return (
    <Modal title={t("filters")} close={close}>
      <div className="modal-body form-stack">
        <div>
          <span className="control-label">{t("category")}</span>
          <Picker
            title={t("category")}
            value={value.cat}
            items={[any, ...categoryIds.map((key) => ({ key, text: t(key) }))]}
            set={(cat) => patch({ ...value, cat })}
          />
        </div>
        <div>
          <span className="control-label">{t("payer")}</span>
          <Picker
            title={t("payer")}
            value={value.payer}
            items={[any, ...g.people.map((m) => ({ key: m.id, text: m.name }))]}
            set={(payer) => patch({ ...value, payer })}
          />
        </div>
        <div>
          <span className="control-label">{t("receipt")}</span>
          <Picker
            title={t("receipt")}
            value={value.receipt}
            items={[
              any,
              { key: "hasReceipt", text: t("hasReceipt") },
              { key: "noReceipt", text: t("noReceipt") },
            ]}
            set={(receipt) => patch({ ...value, receipt })}
          />
        </div>
      </div>
      <div className="modal-foot">
        <button className="link muted" onClick={() => set(clear)}>
          {t("clear")}
        </button>
        <button className="btn" onClick={() => set(value)}>
          {t("apply")} ({count})
        </button>
      </div>
    </Modal>
  );
}
export function Expenses({
  filters: f,
  setFilters: update,
}: {
  filters: Filters;
  setFilters: (f: Filters) => void;
}) {
  const { g, me, ledger, page, go, edit } = usePanel(),
    { t, money, names, day } = useLocale();
  const legacy = useT();
  const [search, setSearch] = useState(!!f.q),
    [filter, setFilter] = useState(false),
    q = useRef<HTMLInputElement>(null);
  const list = ordered(g.items.filter((x) => matches(x, g, t, f)));
  const chosen = list.find((x) => x.id === page.expense),
    active = chosen ?? list[0];
  const count = [f.payer, f.receipt, f.cat].filter(Boolean).length;
  const apply = (next: Filters) => {
    update(next);
    setFilter(false);
    if (chosen && !matches(chosen, g, t, next)) go({ expense: undefined }, true);
  };
  useEffect(() => {
    if (search) q.current?.focus();
  }, [search]);
  const grouped = new Map<string, Item[]>();
  for (const x of list) {
    if (!grouped.has(x.day)) grouped.set(x.day, []);
    grouped.get(x.day)!.push(x);
  }
  return (
    <div className={"columns expenses-pane" + (chosen ? " focused" : "")}>
      <section className="card expenses-list" aria-label={t("expenses")}>
        <div className="totals">
          <div className="total-value">
            <span>{t("totalGroup")}</span>
            <strong className="num">
              {ledger.rateOnly ? legacy("ledger.unpriced") : money(ledger.total)}
            </strong>
          </div>
          {me && !(ledger.pendingRate && !ledger.byId(me)?.balance) && (
            <Balance n={ledger.byId(me)?.balance ?? 0} />
          )}
          <div className="row-buttons">
            <button
              className={"icon-only outline" + (search ? " on" : "")}
              aria-expanded={search}
              aria-label={t("search")}
              onClick={() => {
                if (search) apply({ ...f, q: "" });
                setSearch(!search);
              }}
            >
              <Search />
            </button>
            <button
              className={"icon-only outline" + (count ? " on" : "")}
              aria-label={t("filter")}
              onClick={() => setFilter(true)}
            >
              <SlidersHorizontal />
              {!!count && <i>{count}</i>}
            </button>
          </div>
        </div>
        {search && (
          <div className="find-area">
            <label className="find-line">
              <Search size={17} />
              <input
                type="search"
                ref={q}
                aria-label={t("search")}
                placeholder={t("searchText")}
                value={f.q}
                onChange={(e) => apply({ ...f, q: e.target.value })}
                onKeyDown={(e) => {
                  if (e.key === "Escape") {
                    apply({ ...f, q: "" });
                    setSearch(false);
                  }
                }}
              />
            </label>
            <button
              className="icon-only"
              aria-label={t("clearSearch")}
              onClick={() => {
                apply({ ...f, q: "" });
                setSearch(false);
              }}
            >
              <X />
            </button>
          </div>
        )}
        {!!count && (
          <div className="filter-footer">
            <span>
              {[
                t("expenses") + " (" + list.length + ")",
                f.cat && t(f.cat as Item["cat"]),
                f.payer && memberName(g, f.payer),
                f.receipt && t(f.receipt as "hasReceipt" | "noReceipt"),
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
            <button className="link" onClick={() => apply(clear)}>
              {t("clear")}
            </button>
          </div>
        )}
        {!list.length && (
          <div className="empty">
            <ReceiptText />
            {g.items.length ? t("resultNone") : t("nothing")}
            {g.items.length ? (
              <button className="link" onClick={() => apply(clear)}>
                {t("clear")}
              </button>
            ) : (
              <button className="btn" onClick={() => edit()}>
                <Plus />
                {t("add")}
              </button>
            )}
          </div>
        )}
        {[...grouped].map(([date, items]) => (
          <section className="daily" key={date}>
            <div className="day-heading">
              <h3>{day(date)}</h3>
              <span className="num">
                {items.every((x) => x.raw.awaitingRate)
                  ? legacy("ledger.unpriced")
                  : money(items.reduce((s, x) => s + x.base, 0))}
              </span>
            </div>
            {items.map((x) => (
              <button
                className="expense-row"
                data-expense={x.id}
                key={x.id}
                aria-current={active.id === x.id ? "true" : undefined}
                onClick={() => go({ expense: x.id }, !!page.expense)}
              >
                <Badge cat={x.cat} />
                <span className="grow">
                  <b>
                    {x.description}
                    {x.raw.fromTripPanel && (
                      <span
                        className="tp-provenance"
                        role="img"
                        aria-label={t("tripSource")}
                        title={t("tripSource")}
                      >
                        <span aria-hidden="true">tp</span>
                      </span>
                    )}
                    {x.ticket && (
                      <Paperclip
                        className="clip"
                        role="img"
                        aria-label={t("hasReceipt")}
                        size={14}
                      />
                    )}
                  </b>
                  <small>
                    {x.paid === me ? t("ownerPay") : t("by", { name: memberName(g, x.paid) })} ·{" "}
                    {names(x.weights.length)}
                    {x.pending
                      ? " · " + legacy("ledger.pending")
                      : x.raw.rateAvailable === false && x.currency !== g.currency
                        ? " · " + legacy("ledger.approx")
                        : ""}
                  </small>
                </span>
                <span className="row-price">
                  <strong className="num">
                    {x.raw.awaitingRate ? money(x.price, x.currency) : money(x.base)}
                  </strong>
                  {x.currency !== g.currency && !x.raw.awaitingRate && (
                    <small>{money(x.price, x.currency)}</small>
                  )}
                </span>
                <Next />
              </button>
            ))}
          </section>
        ))}
      </section>
      {active && (
        <div className="second">
          <button className="mobile-back" onClick={() => go({ expense: undefined }, true)}>
            <ArrowLeft />
            {t("expenses")}
          </button>
          <Details x={active} />
        </div>
      )}
      {filter && <FiltersSheet f={f} set={apply} close={() => setFilter(false)} />}
    </div>
  );
}
export function Splits() {
  const legacy = useT();
  const { g, me, ledger, page, go, inspect } = usePanel(),
    { t, money, day } = useLocale();
  if (ledger.rateOnly)
    return (
      <section className="card ledger-people">
        <h2 className="ledger-title">{legacy("ledger.unpriced")}</h2>
        <p className="hint">{legacy("offline.pendingHint")}</p>
      </section>
    );
  const person = ledger.info.find((p) => p.id === page.member),
    who = person ?? ledger.byId(me) ?? ledger.info[0];
  if (!who) return <p className="empty">{t("noPeople")}</p>;
  const id = who.id;
  const rows = [
    ...g.items
      .filter((x) => !x.raw.awaitingRate && (x.paid === id || x.weights.some(([k]) => k === id)))
      .map((x) => ({
        id: x.id,
        x,
        amount: (x.paid === id ? x.base : 0) - (shares(x)[id] ?? 0),
        day: x.day,
        text: x.description,
        description:
          x.paid === id
            ? t("payerMark") +
              " " +
              money(x.base) +
              " · " +
              t("share") +
              " " +
              money(shares(x)[id] ?? 0)
            : t("share") + " " + money(shares(x)[id] ?? 0),
      })),
    ...g.payments
      .filter((p) => !p.awaitingRate && (p.from === id || p.to === id))
      .map((p) => ({
        id: "payment-" + p.id,
        x: null,
        amount: (p.from === id ? 1 : -1) * toCents(p.amountBase),
        day: new Date(p.date).toISOString().slice(0, 10),
        text: t("recorded"),
        description:
          memberName(g, p.from) +
          " → " +
          memberName(g, p.to) +
          " · " +
          money(toCents(p.amount), p.currency),
      })),
  ].sort((a, b) => b.day.localeCompare(a.day));
  return (
    <div className={"columns ledger-pane" + (person ? " focused" : "")}>
      <section className="card ledger-people">
        <div className="ledger-title">
          <h2>{t("groupSplit")}</h2>
          <strong className="num">{money(ledger.total)}</strong>
        </div>
        <Bar g={g} parts={ledger.info.map((z) => [z.id, z.share])} />
        <div className="ledger-heading">
          <span>{t("eachPerson")}</span>
          <span>{t("paid")}</span>
          <span>{t("share")}</span>
          <span>{t("fullBalance")}</span>
          <i />
        </div>
        {ledger.info.map((p) => (
          <button
            className="person-row"
            key={p.id}
            data-person={p.id}
            aria-current={p.id === id ? "true" : undefined}
            onClick={() => go({ member: p.id }, !!page.member)}
          >
            <span>
              <Avatar g={g} id={p.id} />
              <PersonName id={p.id} />
            </span>
            <span className="num">
              <span className="mini-label">{t("paid")}</span>
              {money(p.paid)}
            </span>
            <span className="num">
              <span className="mini-label">{t("share")}</span>
              {money(p.share)}
            </span>
            <strong className={"num " + color(p.balance)}>
              {money(p.balance, g.currency, true)}
            </strong>
            <Next />
          </button>
        ))}
        <p className="hint rule">
          <Info size={17} />
          {t("balanceRule")}
        </p>
      </section>
      <div className="second">
        <button className="mobile-back" onClick={() => go({ member: undefined }, true)}>
          <ArrowLeft />
          {t("splits")}
        </button>
        <article className="card ledger-detail">
          <div className="math-intro">
            <Avatar g={g} id={id} size={42} />
            <h2>{t("byPerson", { name: who.name })}</h2>
          </div>
          <div className="equation">
            <span>
              {t("paid")}
              <b className="num">{money(who.paid)}</b>
            </span>
            <span>
              {t(id === me ? "yourShare" : "shareCost")}
              <b className="num">{money(-who.share)}</b>
            </span>
            {!!who.cashflow && (
              <span>
                {t("paidBack")}
                <b className="num">{money(who.cashflow, g.currency, true)}</b>
              </span>
            )}
            <span>
              <Equal size={16} />
              {t("fullBalance")}
              <b className={"num " + color(who.balance)}>{money(who.balance, g.currency, true)}</b>
            </span>
          </div>
          <h3>{t("movements")}</h3>
          {rows.length ? (
            rows.map((r) => {
              const content = (
                <>
                  {r.x ? (
                    <Badge cat={r.x.cat} />
                  ) : (
                    <span className="badge mint">
                      <ArrowRightLeft />
                    </span>
                  )}
                  <span className="grow">
                    <b>{r.text}</b>
                    <small>
                      {day(r.day)} · {r.description}
                    </small>
                  </span>
                  <strong className={"num " + color(r.amount)}>
                    {money(r.amount, g.currency, true)}
                  </strong>
                  {r.x ? <Next /> : <Check size={15} />}
                </>
              );
              return r.x ? (
                <button className="movement" key={r.id} onClick={() => inspect(r.x!)}>
                  {content}
                </button>
              ) : (
                <div key={r.id} className="movement">
                  {content}
                </div>
              );
            })
          ) : (
            <p className="empty">{t("emptyForPerson")}</p>
          )}
        </article>
      </div>
    </div>
  );
}
