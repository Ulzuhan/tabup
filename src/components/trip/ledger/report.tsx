import { useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  FileDown,
  Printer,
  Check,
  CheckCircle2,
  LockKeyhole,
  LockKeyholeOpen,
  History,
  ChevronDown,
  TriangleAlert,
  CircleDashed,
  FileText,
} from "lucide-react";
import { usePanel } from "./panel";
import { Avatar, useLocale, Modal, color } from "./ui";
import { DueList, PayHistory, payHome } from "./payments";
import { overview, consistent, impacts, groupChanges, toDay } from "./settlement";
import { afterDay, label, memberName, type Group } from "./model";
import { dateText, locale } from "./words";
import { toCents } from "@/lib/balances";
import { art } from "@/app/groups/model";
import { download } from "./export";

function Stages({ g, canClose }: { g: Group; canClose: boolean }) {
  const { t, lang, money } = useLocale();
  const { owner, go, notify, commit, revision } = usePanel();
  const v = overview(g);
  const [confirm, review] = useState(""),
    [busy, wait] = useState(false);
  const closed = !!g.closedAt;
  const closeKey = closed ? "reopen" : "closeGroup";
  const Icon = closed ? LockKeyholeOpen : LockKeyhole;
  const Mark = closed ? LockKeyhole : canClose ? CheckCircle2 : CircleDashed;
  const logs = groupChanges(g);
  const invalid = revision !== confirm;
  const confirmAction = async () => {
    if (busy || invalid) return;
    if (!owner || (!closed && !canClose)) return;
    wait(true);
    if (await commit({ action: closeKey })) {
      review("");
      notify(closed ? "groupOpened" : "groupClosed");
    }
    wait(false);
  };
  return (
    <aside className="close-column">
      <section className={"card close-card " + (closed ? "locked" : canClose ? "ready" : "due")}>
        <div className="close-top">
          <span className="stage-icon">
            <Mark size={25} />
          </span>
          <h2>{t(closed ? "closedGroup" : canClose ? "readyToClose" : "beforeClosing")}</h2>
        </div>
        <p>
          {closed
            ? t("closedHint")
            : canClose
              ? t("closeExplain")
              : t("notZero", { amount: money(v.pending) })}
        </p>
        <ul className="stage-checks">
          <li>
            <Check size={17} />
            {t("checkExpenses")}
          </li>
          <li>
            <Check size={17} />
            {t("checkMoney")}
          </li>
          <li>
            {canClose ? <Check size={17} /> : <CircleDashed size={17} />}
            {t(canClose ? "checkZero" : "checkPending")}
          </li>
        </ul>
        {!canClose ? (
          <button className="btn wide" data-action="go-due" onClick={() => go(payHome, true)}>
            {t("remainingPayments")}
            <ArrowRight />
          </button>
        ) : !owner ? (
          <small>{t("ownerOnly")}</small>
        ) : (
          <button
            className={"btn wide" + (closed ? " outline" : "")}
            data-action={closed ? "reopen" : "close-group"}
            onClick={() => review(revision)}
          >
            <Icon />
            {t(closeKey)}
          </button>
        )}
      </section>
      {logs.length > 0 && (
        <section className="card close-log">
          <h3>
            <History size={16} />
            {t("activityLog")}
          </h3>
          {[...logs].reverse().map((event, i) => (
            <div key={i}>
              <b>{t(event.action === "closeGroup" ? "groupClosed" : "groupOpened")}</b>
              <small>
                {event.by} ·{" "}
                {new Intl.DateTimeFormat(locale[lang], {
                  dateStyle: "medium",
                  timeStyle: "short",
                }).format(event.at)}
              </small>
            </div>
          ))}
        </section>
      )}
      {!!confirm && (
        <Modal
          title={t(closed ? "openAgain" : "closeNow", { name: g.name })}
          locked={busy}
          close={() => review("")}
          kind="question stage-confirm"
        >
          <div className="modal-body">
            {invalid ? (
              <p className="hint" role="alert">
                {t("outOfDate")}
              </p>
            ) : (
              <>
                <p className="hint">{t(closed ? "openExplain" : "closeExplain")}</p>
                {!closed && g.pendingInvites > 0 && (
                  <p className="invite-alert">
                    <TriangleAlert size={16} />
                    {t("revokeWarning")}
                  </p>
                )}
              </>
            )}
          </div>
          <div className="modal-foot">
            <button className="btn outline" onClick={() => review("")} disabled={busy}>
              {t("cancel")}
            </button>
            {!invalid && (
              <button
                className="btn"
                disabled={busy}
                data-action="confirm-stage"
                onClick={confirmAction}
              >
                <Icon />
                {t(closeKey)}
              </button>
            )}
          </div>
        </Modal>
      )}
    </aside>
  );
}
function MemberSummary() {
  const { g, go, inspect } = usePanel(),
    { money, t, day } = useLocale();
  const v = overview(g);
  const [selected, set] = useState("");
  const keys = ["expensePaid", "share", "transfersOut", "transfersIn"] as const;
  return (
    <div className="report-detail">
      <h3>{t("dueBreakdown")}</h3>
      <div className="table-six report-headers">
        <span>{t("payMember")}</span>
        {keys.map((k) => (
          <span key={k}>{t(k)}</span>
        ))}
        <span>{t("fullBalance")}</span>
      </div>
      {v.people.map((p) => {
        const open = selected === p.id;
        return (
          <div key={p.id} className={"report-person" + (open ? " open" : "")}>
            <button
              className="table-six report-member"
              aria-expanded={open}
              data-row={p.id}
              onClick={() => set(open ? "" : p.id)}
            >
              <span className="member-title">
                <Avatar id={p.id} g={g} size={27} />
                <b>{p.name}</b>
              </span>
              {[p.paid, p.share, p.sent, p.received].map((n, i) => (
                <span className="num" key={i}>
                  <small>{t(keys[i])}</small>
                  {money(n)}
                </span>
              ))}
              <b className={"num person-total " + color(p.balance)}>
                <span className="sr-only">{t("fullBalance")}</span>
                {money(p.balance, g.currency, true)}
                <ChevronDown size={14} />
              </b>
            </button>
            {open && (
              <div className="report-reasons">
                {impacts(g, p.id).map((r) => (
                  <button
                    key={r.id}
                    onClick={() =>
                      r.item
                        ? inspect(r.item)
                        : go({ tab: "payments", step: "detail", payment: r.id })
                    }
                  >
                    <span className="grow">
                      <b>
                        {r.item
                          ? label(r.item.description, t)
                          : r.payment &&
                            memberName(g, r.payment.from) + " → " + memberName(g, r.payment.to)}
                      </b>
                      <small>
                        {day(r.day)} ·{" "}
                        {r.item
                          ? t("expensePaid") +
                            " " +
                            money(r.paid) +
                            " · " +
                            t("share") +
                            " " +
                            money(r.share)
                          : t("payment")}
                      </small>
                    </span>
                    <b className={"num " + color(r.effect)}>{money(r.effect, g.currency, true)}</b>
                    <ArrowRight size={14} />
                  </button>
                ))}
                {impacts(g, p.id).length === 0 && <small>{t("emptyForPerson")}</small>}
              </div>
            )}
          </div>
        );
      })}
      <p className="screen-reminder">
        {t("howLedger")} {t("activityNote")}
      </p>
    </div>
  );
}

function PrintDetails() {
  const { t, money, lang } = useLocale();
  const { g } = usePanel();
  return (
    <section className="on-paper">
      {!!overview(g).due.length && (
        <>
          <h3>{t("paymentsHeader")}</h3>
          {overview(g).due.map((p) => (
            <div className="paper-row" key={p.from + "-" + p.to}>
              <span>
                {t("payFromTo", {
                  sender: memberName(g, p.from),
                  recipient: memberName(g, p.to),
                })}
              </span>
              <span>{money(p.cents)}</span>
            </div>
          ))}
        </>
      )}
      <h3>{t("expenses")}</h3>
      {g.items.map((x) => (
        <div className="paper-row" key={x.id}>
          <span>
            {dateText(lang, x.day, true)} · {label(x.description, t)} · {memberName(g, x.paid)}
          </span>
          <span>
            {x.currency !== g.currency ? money(x.price, x.currency) + " · " : ""}
            {money(x.base)}
          </span>
        </div>
      ))}
      <h3>{t("paidSum")}</h3>
      {g.payments.length ? (
        g.payments.map((p) => (
          <div key={p.id} className="paper-row">
            <span>
              {dateText(lang, toDay(p.date), true)} · {memberName(g, p.from)} →{" "}
              {memberName(g, p.to)} · {t(p.method)} {p.note ? " · " + p.note : ""}
            </span>
            <span>
              {p.currency !== g.currency ? money(toCents(p.amount), p.currency) + " · " : ""}
              {money(toCents(p.amountBase))}
            </span>
          </div>
        ))
      ) : (
        <p>{t("noneYet")}</p>
      )}
      {!!g.log.length && (
        <>
          <h3>{t("activityLog")}</h3>
          <p>{t("includesVoid")}</p>
        </>
      )}
      {g.log.map((e, i) => (
        <div key={i} className="paper-row">
          <span>
            {e.at
              ? new Intl.DateTimeFormat(locale[lang], {
                  dateStyle: "medium",
                  timeStyle: "short",
                }).format(e.at) +
                " · " +
                e.by +
                " · " +
                t(e.action)
              : t("legacyPayment")}
            {"value" in e &&
              " · " +
                (e.value.sender || memberName(g, e.value.from)) +
                " → " +
                (e.value.recipient || memberName(g, e.value.to))}
            {e.reason && " · " + label(e.reason, t)}
          </span>
          <span>{"value" in e && money(toCents(e.value.amountBase))}</span>
        </div>
      ))}
      <p>
        TabUp · {g.name} · {g.currency}
      </p>
    </section>
  );
}
export function Report() {
  const { g, go } = usePanel(),
    { lang, t, money } = useLocale();
  const v = overview(g);
  const ok = !g.syncing && !v.pendingRate && consistent(g);
  const state = g.syncing
    ? "pendingSummary"
    : g.closedAt
      ? "isClosed"
      : v.balanced
        ? "alreadySettled"
        : "groupOpen";
  return (
    <div className="report-layout">
      <div className="report-nav">
        <button
          className="link muted"
          aria-label={t("backPayments")}
          data-action="back-payments"
          onClick={() => go(payHome, true)}
        >
          <ArrowLeft size={17} />
          <span className="back-long">{t("backPayments")}</span>
          <span className="back-small">{t("payments")}</span>
        </button>
        <div>
          <button
            type="button"
            className="btn outline slim print-btn"
            aria-label={t("printReport")}
            data-action="print"
            disabled={!ok}
            onClick={() => window.print()}
          >
            <Printer />
            <span>{t("printReport")}</span>
          </button>
          <button
            type="button"
            className="btn outline slim"
            title={t("exportHint")}
            disabled={!ok}
            data-action="csv"
            onClick={() => download(g, lang)}
          >
            <FileDown />
            {t("fileCSV")}
          </button>
        </div>
      </div>
      <div className="report-grid">
        <section className="card report-summary">
          <header className={"report-hero " + g.cover}>
            <img src={art(g.cover)} alt="" />
            <div>
              <span>
                <FileText size={16} />
                {t("groupReport")}
              </span>
              <h1>{g.name}</h1>
              <small>
                {dateText(lang, afterDay(), true)} · {t(state)}
              </small>
            </div>
          </header>
          <dl className="statement-totals">
            {(
              [
                ["totalGroup", v.total],
                ["paidSum", v.paid],
                ["outstanding", v.pending],
              ] as const
            ).map(([key, num]) => (
              <div key={key}>
                <dt>{t(key)}</dt>
                <dd className="num" data-sum={key}>
                  {money(num)}
                </dd>
              </div>
            ))}
          </dl>
          <MemberSummary />
        </section>
        {ok ? (
          <Stages g={g} canClose={v.balanced} />
        ) : (
          <p className="alert" role="alert">
            {t(g.syncing ? "syncFirst" : "reviewMismatch")}
          </p>
        )}
        <div className="report-payments">
          {!!v.due.length && (
            <section className="card">
              <div className="pay-list-head">
                <h2>{t("paymentsHeader")}</h2>
              </div>
              <DueList items={v.due} report />
            </section>
          )}
          <PayHistory all />
          <p className="pay-helper">
            {t("exportHint")} {t("includesVoid")}
          </p>
        </div>
        <PrintDetails />
      </div>
    </div>
  );
}
