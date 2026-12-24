import { useContext, useMemo, useState } from "react";
import {
  Archive,
  ArchiveRestore,
  ArrowRight,
  ArrowUpRight,
  Check,
  Clock3,
  ChevronRight,
  Eye,
  EyeOff,
  Plus,
} from "lucide-react";
import { useTripData } from "@/components/trip/use-trip-data";
import { useEntryEditor } from "@/components/trip/use-entry-editor";
import { NO_FILTERS } from "@/components/trip/expense-filter";
import { useT as useMessages } from "@/i18n/provider";
import { useSession } from "@/app/session";
import { toCents, expenseTotals } from "@/lib/balances";
import {
  art,
  describe,
  expenseLabel,
  personCount,
  type Entry,
  type Row,
} from "./model";
import {
  Avatar,
  Dialog,
  Due,
  Flag,
  HideAmounts,
  LedgerItem,
  Money,
} from "./ui";
import { useT } from "./i18n";

interface Props {
  current: Row;
  transactions: boolean;
  close: () => void;
  back?: () => void;
  archive: () => void;
  saving: boolean;
  failure: boolean;
  toggleMask: () => void;
  refresh: () => void;
}
export default function GroupDrawer({
  current,
  transactions,
  close,
  back,
  archive,
  toggleMask,
  saving,
  failure,
  refresh,
}: Props) {
  const t = useT(),
    message = useMessages(),
    hidden = useContext(HideAmounts);
  const { user } = useSession();
  const [initial, viewTab] = useState<"transactions" | "overview">(
    transactions ? "transactions" : "overview",
  );
  const [shown, setShown] = useState(40);
  const id = current.g.id;
  const data = useTripData(id, NO_FILTERS, user?.id);
  const { trip, view } = data;
  const editor = useEntryEditor(id, data, refresh);
  const items = useMemo<Entry[]>(() => {
    if (!view || !trip || initial !== "transactions") return [];
    const names = new Map(trip.members.map((m) => [m.id, m.name]));
    const common = (
      e: (typeof view.expenses)[number] | (typeof view.payments)[number],
    ) => ({
      groupId: trip.id,
      date: e.date,
      amount: e.amount,
      amountBase: e.amountBase,
      currency: e.currency,
      awaitingRate: e.awaitingRate,
      estimated: e.rateAvailable === false,
    });
    return [
      ...view.expenses.map((e) => ({
        ...common(e),
        key: "e" + e.id,
        payment: false,
        label: e.description,
        category: e.category,
        payer: names.get(e.paidBy),
      })),
      ...view.payments.map((p) => ({
        ...common(p),
        key: "p" + p.id,
        payment: true,
        label: names.get(p.from) + " → " + names.get(p.to),
        category: "payment",
      })),
    ].sort((a, b) => b.date - a.date || b.key.localeCompare(a.key));
  }, [initial, trip, view]);

  if (data.error || !trip || !view || trip.youAccount !== user?.id) {
    const failed = data.error || trip;
    return (
      <Dialog
        key="unavailable"
        title={current.name}
        testid="group"
        kind="drawer"
        close={close}
        back={back}
      >
        <p role="status" className="hint">
          {failed ? t("detailFailure") : t("loading")}
        </p>
        {failed && (
          <button className="secondary" onClick={() => void data.loadTrip()}>
            {t("retry")}
          </button>
        )}
      </Dialog>
    );
  }
  // The existing editors have their own focus trap and body portal. Only one
  // modal surface should be active, even on a browser with native <dialog>.
  if (editor.open) return editor.dialogs;
  const mine = trip.members.findIndex((m) => m.id === trip.you);
  const { balances, settlements: settle } = view;
  const before = expenseTotals({
    members: trip.members,
    expenses: view.pricedExpenses,
  });
  const row = describe({
    ...current.g,
    name: trip.name,
    people: trip.members.map((m) => m.name),
    kind: trip.kind,
    currency: trip.currency,
    expenseCount: view.expenses.length,
    paymentCount: view.payments.length,
    owned: trip.access === "owner",
    groupOpen: settle.length > 0,
    balance: balances.find((b) => b.memberId === trip.you)?.balance ?? null,
  });
  const { g } = row;
  return (
    <Dialog
      title={trip.name}
      testid="group"
      kind="drawer"
      close={close}
      back={back}
    >
      <div className="group-detail">
        {failure && (
          <p className="error" role="alert">
            {t("saveFailure")}
          </p>
        )}
        {data.stale && <p className="status-note">{t("offline")}</p>}
        {!!data.pending.length && (
          <p className="status-note">{t("unsynced")}</p>
        )}
        <img className="detail-art" alt="" src={art(g.cover)} />
        <div className="detail-info">
          <span>
            {t(g.kind)} · {personCount(g.people.length, t)} ·{" "}
            {expenseLabel(view.expenses.length, t)}
          </span>
          <span className="code-link">
            <Flag code={g.currency} />
            {g.currency}
          </span>
          <button
            className="icon-btn plain"
            data-action="toggle-detail"
            onClick={toggleMask}
            type="button"
            aria-label={t(hidden ? "show" : "hide")}
            title={t(hidden ? "show" : "hide")}
          >
            {hidden ? <EyeOff /> : <Eye />}
          </button>
        </div>
        <div className="detail-totals">
          <div>
            <span>
              {view.awaitingRate ? message("ledger.priced") : t("total")}
            </span>
            {view.awaitingRate && !view.pricedExpenses.length ? (
              "—"
            ) : (
              <Money value={toCents(view.totalExpenses)} code={g.currency} />
            )}
          </div>
          <Due
            row={row}
            pending={view.awaitingRate ? "ratePending" : undefined}
          />
        </div>
        {view.awaitingRate && (
          <p className="hint" role="status">
            {message("ledger.awaiting")}
          </p>
        )}
        {g.estimated && <p className="hint">{t("estimated")}</p>}
        {mine < 0 && <p className="status-note">{t("selectSeat")}</p>}
        <div className="detail-tabs">
          {(["overview", "transactions"] as const).map((k) => (
            <button
              data-detail={k}
              aria-pressed={initial === k}
              key={k}
              onClick={() => viewTab(k)}
            >
              {t(k)}
            </button>
          ))}
        </div>
        {initial === "overview" ? (
          <>
            <div className="member-list">
              {balances.map(({ balance, memberId }, i) => {
                const b = before.get(memberId)!;
                return (
                  <div key={memberId} className="member">
                    <Avatar name={g.people[i]} />
                    <span className="caption">
                      <strong>
                        {g.people[i]}
                        {i === mine && <small> · {t("you")}</small>}
                      </strong>
                      <small>
                        {t("paid")}{" "}
                        <Money code={g.currency} value={toCents(b.totalPaid)} />{" "}
                        · {t("share")}{" "}
                        <Money
                          code={g.currency}
                          value={toCents(b.totalShare)}
                        />
                      </small>
                    </span>
                    <span
                      className={
                        balance > 0
                          ? "incoming"
                          : balance < 0
                            ? "outgoing"
                            : "even"
                      }
                    >
                      <Money value={toCents(balance)} sign code={g.currency} />
                    </span>
                  </div>
                );
              })}
            </div>
            {settle.length > 0 ? (
              <div className="repay">
                <div className="group-pending">
                  <span>{t("leftForGroup")}</span>
                  <Money
                    value={settle.reduce(
                      (sum, item) => sum + toCents(item.amount),
                      0,
                    )}
                    code={g.currency}
                  />
                </div>
                <h3>{t("transfers")}</h3>
                {hidden && !g.archived && (
                  <button type="button" className="reveal" onClick={toggleMask}>
                    <Eye size={17} />
                    {t("showForPayment")}
                  </button>
                )}
                {settle.map(({ from, to, amount }) => {
                  const payer = trip.members.findIndex((m) => m.id === from),
                    recipient = trip.members.findIndex((m) => m.id === to);
                  const editable =
                    !hidden &&
                    !g.archived &&
                    (g.owned || payer === mine || recipient === mine);
                  return (
                    <button
                      type="button"
                      data-action="settle"
                      disabled={!editable}
                      key={from + to}
                      onClick={() => editor.openSettle({ from, to, amount })}
                    >
                      <span>
                        {g.people[payer]} <ArrowRight size={15} />{" "}
                        {g.people[recipient]}
                      </span>
                      <Money value={toCents(amount)} code={g.currency} />
                      {editable && (
                        <>
                          <span className="sr">{t("record")}</span>
                          <ChevronRight size={17} />
                        </>
                      )}
                    </button>
                  );
                })}
              </div>
            ) : view.awaitingRate ? (
              <div className="hint awaiting">
                <Clock3 size={16} /> {t("ratePending")}
              </div>
            ) : (
              <div className="hint clear-message">
                <Check size={16} />
                {view.expenses.length + view.payments.length
                  ? t("allClear")
                  : t("noExpenses")}
              </div>
            )}
          </>
        ) : (
          <div className="entries">
            {items.slice(0, shown).map((entry) => (
              <LedgerItem key={entry.key} entry={entry} row={row} />
            ))}
            {shown < items.length && (
              <button
                className="secondary"
                onClick={() => setShown((n) => n + 40)}
              >
                {t("moreActivity")}
              </button>
            )}
            {!(view.expenses.length + view.payments.length) && (
              <p className="hint">{t("noExpenses")}</p>
            )}
          </div>
        )}
        <div className="detail-controls">
          <a className="secondary open-ledger" href={"/trip/" + trip.id}>
            {t("openFull")}
            <ArrowUpRight size={16} />
          </a>
          {g.archived ? (
            <>
              <p className="hint">{t("archiveNote")}</p>
              <button className="secondary" disabled={saving} onClick={archive}>
                <ArchiveRestore size={17} />
                {t("restore")}
              </button>
            </>
          ) : (
            <>
              <button
                className="primary"
                data-action="add-expense"
                disabled={editor.busy}
                onClick={editor.openNewExpense}
              >
                <Plus size={17} />
                {t("addExpense")}
              </button>
              <button
                className="icon-btn secondary"
                aria-label={t("archiveIt")}
                title={t("archiveIt")}
                disabled={saving}
                onClick={archive}
              >
                <Archive size={18} />
              </button>
            </>
          )}
        </div>
      </div>
    </Dialog>
  );
}
