import { useId, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  ArrowRight,
  ArrowUpRight,
  Check,
  ChevronRight,
  CloudCheck,
  CloudOff,
  Download,
  HandCoins,
  History,
  LoaderCircle,
  LockKeyhole,
  MonitorSmartphone,
  ReceiptText,
  RefreshCw,
  ShieldAlert,
  TriangleAlert,
  Trash2,
  WifiOff,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { useLocale } from "@/i18n/provider";
import { useOnline } from "@/components/offline";
import type { SyncInfo } from "@/lib/use-snapshot";
import { mayReview, needsReview, remove, sendingNow, type PendingWrite } from "@/lib/write-queue";
import { useSyncText, type Term } from "./words";
import "./status.css";

type GroupInfo = { id: string; name: string; closedAt?: number };
type Props = {
  info: SyncInfo;
  entries: PendingWrite[];
  groups?: GroupInfo[];
  review?: (row: PendingWrite) => void;
  masked?: boolean;
  awaitingRate?: boolean;
  placement?: "cover" | "heading" | "notice";
};

export function saveCopy(lines: string[]) {
  const uri = URL.createObjectURL(
    new Blob([lines.filter(Boolean).join("\n") + "\n"], { type: "text/plain;charset=utf-8" }),
  );
  const link = document.createElement("a");
  link.href = uri;
  link.download = "TabUp-" + new Date().toISOString().slice(0, 10) + ".txt";
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(uri), 30000);
}

function explanation(row: PendingWrite): Term {
  if (sendingNow(row)) return "sending";
  switch (row.lastError) {
    case "missing_access":
      return "accessHint";
    case "access_restored":
      return "restored";
    case "retired":
      return "retired";
    case "group_closed":
      return "closed";
    case "invalid_member":
      return "person";
  }
  if (needsReview(row)) return row.kind === "payment" ? "changed" : "changeRate";
  return row.attempts ? "retrying" : "send";
}

function Draft({
  row,
  group,
  review,
  masked,
  simple,
}: {
  simple?: boolean;
  row: PendingWrite;
  group?: GroupInfo;
  review?: Props["review"];
  masked?: boolean;
}) {
  const t = useSyncText(),
    locale = useLocale();
  const [confirm, setConfirm] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const busy = sendingNow(row) || deleting;
  const reason = explanation(row);
  const data = row.body;
  const title = String(data.description || t(row.kind));
  const currency = String(data.currency || "");
  const sum =
    new Intl.NumberFormat(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(
      Number(data.amount),
    ) +
    " " +
    currency;
  const stamp = new Date(Number(data.date ?? row.createdAt));
  const day = Number.isFinite(stamp.getTime())
    ? stamp.toLocaleDateString(locale, { month: "short", day: "numeric", year: "numeric" })
    : "";
  const label = group && reason !== "accessHint" ? group.name : "";
  const blocked = needsReview(row);
  const open = review && mayReview(row) && group && !group.closedAt && !busy;
  const Kind = row.kind === "payment" ? HandCoins : ReceiptText;
  async function discard() {
    setDeleting(true);
    try {
      await remove(row);
    } catch {
      toast.error(t("busy"));
      setDeleting(false);
      setConfirm(false);
    }
  }
  return (
    <li className="sync-draft" data-reason={reason}>
      <div className="sync-item">
        <span className="sync-glyph">
          <Kind size={18} />
        </span>
        <div>
          <strong>{masked ? t(row.kind) : title}</strong>
          <span>{[label, day].filter(Boolean).join(" · ")}</span>
        </div>
        <b aria-label={masked ? t("hidden") : undefined}>{masked ? "••••" : sum}</b>
      </div>
      {!masked && !!data.note && <p className="sync-note">{String(data.note)}</p>}
      {(!simple || reason !== "accessHint") && (
        <p className={blocked ? "sync-warning" : ""}>{t(reason)}</p>
      )}
      {confirm ? (
        <div className="sync-confirm" role="alert">
          <strong>{t("confirm")}</strong>
          <div className="sync-actions">
            <button type="button" onClick={() => setConfirm(false)}>
              {t("keep")}
            </button>
            <button
              type="button"
              className="destructive"
              data-action="confirm-local"
              disabled={busy}
              onClick={discard}
            >
              {t("confirmYes")}
            </button>
          </div>
        </div>
      ) : (
        <div className="sync-actions">
          {!masked && (
            <button
              type="button"
              data-action="download-local"
              onClick={() =>
                saveCopy([
                  "TabUp",
                  t("local"),
                  label,
                  t(row.kind),
                  String(data.description || ""),
                  day,
                  sum,
                  String(data.note || ""),
                ])
              }
            >
              <Download />
              {t("download")}
            </button>
          )}
          {blocked && !busy && (
            <button
              type="button"
              className="destructive"
              data-action="discard-local"
              onClick={() => setConfirm(true)}
            >
              <Trash2 />
              {t("discard")}
            </button>
          )}
          {open ? (
            <button
              type="button"
              className="action"
              data-action="review-local"
              onClick={() => review(row)}
            >
              {t("review")}
              <ArrowRight />
            </button>
          ) : (
            !review &&
            label && (
              <a
                href={`/trip/${encodeURIComponent(row.tripId)}?tab=${row.kind === "payment" ? "payments" : "expenses"}`}
              >
                {t("open")}
                <ArrowUpRight />
              </a>
            )
          )}
        </div>
      )}
    </li>
  );
}

function Sheet({
  onDismiss,
  info,
  entries,
  groups,
  review,
  masked,
  awaitingRate,
}: Props & { onDismiss: () => void }) {
  const t = useSyncText(),
    locale = useLocale(),
    online = useOnline();
  const element = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const [working, setWorking] = useState(false);
  const blocked = entries.some(needsReview);
  const pending = entries.some((w) => !needsReview(w));
  const unavailable = info.status === "denied";
  const offline = !online || info.status === "offline" || info.status === "failed";
  const healthy = !info.storageError && !offline && info.status === "ready" && !entries.length;
  const summary = (): [typeof ShieldAlert, Term, Term] => {
    if (unavailable) return [ShieldAlert, "noAccess", "accessHint"];
    if (info.storageError) return [TriangleAlert, "storage", "storageHint"];
    if (offline && !info.checkedAt) return [CloudOff, "noCopy", "noData"];
    if (offline) return [CloudOff, online ? "stale" : "offline", "snapshot"];
    if (blocked) return [TriangleAlert, "conflict", "withheld"];
    if (healthy) return [CloudCheck, "online", "fresh"];
    return [History, "saved", "hint"];
  };
  const [Icon, title, copy] = summary();
  const stamp = info.checkedAt
    ? new Date(info.checkedAt).toLocaleString(locale, {
        day: "numeric",
        month: "short",
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
      })
    : "";
  useLayoutEffect(() => {
    const dialog = element.current!;
    const old = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    dialog.showModal();
    return () => {
      dialog.close();
      document.body.style.overflow = old;
    };
  }, []);
  async function now() {
    setWorking(true);
    try {
      await info.retry();
    } finally {
      setWorking(false);
    }
  }
  return createPortal(
    <dialog
      className="tu-sync sync-dialog"
      ref={element}
      aria-labelledby={titleId}
      data-mode={healthy ? "ok" : blocked || unavailable ? "review" : "local"}
      onCancel={(e) => {
        e.preventDefault();
        onDismiss();
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) onDismiss();
      }}
    >
      <div>
        <header>
          <h2 id={titleId}>{t("sync")}</h2>
          <button
            type="button"
            data-action="close-sync"
            onClick={onDismiss}
            aria-label={t("close")}
          >
            <X />
          </button>
        </header>
        <div className="sync-content">
          <section className="sync-summary">
            <div className="sync-track" aria-hidden="true">
              <span>
                <MonitorSmartphone />
              </span>
              <i />
              <span>
                <Icon />
              </span>
            </div>
            <div role="status">
              <h3>{t(title)}</h3>
              <p>{t(copy)}</p>
            </div>
            {stamp && (
              <div className="sync-checked">
                <History size={15} />
                {t("checked")}
                <time dateTime={new Date(info.checkedAt!).toISOString()}>{stamp}</time>
              </div>
            )}
          </section>
          {entries.length ? (
            <section>
              <h3 className="sync-device">
                {t("local")}
                <b>{entries.length}</b>
              </h3>
              {pending && <p>{t(awaitingRate ? "fx" : review ? "provisional" : "hint")}</p>}
              {blocked && copy !== "withheld" && !unavailable && <p>{t("withheld")}</p>}
              <ul>
                {entries.map((row) => (
                  <Draft
                    key={row.clientId + "/" + row.generation}
                    row={row}
                    masked={masked}
                    simple={unavailable}
                    group={groups?.find((g) => g.id === row.tripId)}
                    review={
                      review && !info.storageError
                        ? (w) => {
                            onDismiss();
                            review(w);
                          }
                        : undefined
                    }
                  />
                ))}
              </ul>
              <p className="sync-privacy">
                <LockKeyhole size={15} />
                {t("protected")}
              </p>
            </section>
          ) : info.storageError ? null : (
            <p className="sync-clear">
              <Check size={17} />
              {t("clear")}
            </p>
          )}
        </div>
        <footer>
          <button
            type="button"
            data-action="sync-now"
            onClick={now}
            disabled={working || info.checking || !online}
          >
            <RefreshCw className={working ? "sync-spin" : ""} />
            {t(working || info.checking ? "checking" : unavailable ? "checkAccess" : "retry")}
          </button>
        </footer>
      </div>
    </dialog>,
    document.body,
  );
}

export function SyncStatus(props: Props) {
  const { info, entries, review, groups, placement = "notice" } = props;
  const t = useSyncText();
  const online = useOnline();
  const [opened, setOpened] = useState(false);
  const offline = !online || info.status === "offline" || info.status === "failed";
  const blocked = entries.find(needsReview);
  const count = entries.length;
  const healthy = !info.storageError && !offline && info.status === "ready" && !count;
  const compact = placement !== "notice";
  const immediate =
    review &&
    blocked &&
    count === 1 &&
    !offline &&
    !info.storageError &&
    mayReview(blocked) &&
    groups?.some((g) => g.id === blocked.tripId && !g.closedAt);
  const Icon = blocked || info.storageError ? TriangleAlert : offline ? WifiOff : History;
  const message = (): [Term, Term] => {
    if (info.status === "denied") return ["localOnly", "protected"];
    if (info.storageError) return ["storage", "storageHint"];
    if (offline && !info.checkedAt) return ["noCopy", "noData"];
    if (blocked) return [online ? "conflict" : "offline", explanation(blocked)];
    const label = online ? (offline ? "stale" : "pending") : "offline";
    if (!count) return [label, "snapshot"];
    if (props.awaitingRate) return [label, "fx"];
    if (!review) return [label, "hint"];
    return [label, offline ? "sentLater" : "provisional"];
  };
  const [subject, explain] = message();
  const headline = t(subject) + (count ? " · " + count : "");
  const line = t(explain);
  if (info.status === "expired" || info.status === "loading") return null;
  return (
    <>
      {compact && healthy && (
        <button
          type="button"
          className={`tu-sync sync-chip ${placement === "cover" ? "icon-only" : "sync-home"}`}
          data-action="sync"
          aria-label={t("sync") + " · " + t("ok")}
          title={t("sync") + " · " + t("ok")}
          onClick={() => setOpened(true)}
        >
          <CloudCheck size={19} />
          <span>{t("ok")}</span>
        </button>
      )}
      {!compact && !healthy && (
        <div className="tu-sync sync-notice" data-mode={blocked ? "review" : "local"}>
          <Icon aria-hidden="true" />
          <div role="status">
            <strong>{headline}</strong>
            <p>{line}</p>
          </div>
          <div className="sync-open">
            {immediate && (
              <button
                type="button"
                className="sync-direct"
                data-action="review-sync"
                onClick={() => review(blocked)}
              >
                {t("review")}
              </button>
            )}
            <button
              type="button"
              data-action="sync"
              onClick={() => setOpened(true)}
              aria-label={t("details") + " · " + t("sync")}
            >
              {!immediate && <span>{t("details")}</span>}
              <ChevronRight />
            </button>
          </div>
        </div>
      )}
      {opened && <Sheet {...props} onDismiss={() => setOpened(false)} />}
    </>
  );
}

export function SessionEnded() {
  const t = useSyncText();
  return (
    <main id="main" className="tu-sync sync-empty" data-mode="review">
      <LockKeyhole />
      <h1>{t("session")}</h1>
      <p>{t("signIn")}</p>
      <a href="/">
        {t("back")}
        <ArrowRight size={17} />
      </a>
    </main>
  );
}

export function GroupUnavailable({ info, entries }: Props) {
  const t = useSyncText();
  const denied = info.status === "denied";
  return (
    <main id="main" className="tu-sync sync-empty" data-mode="review">
      {denied ? <ShieldAlert /> : <CloudOff />}
      <h1>{t(denied ? "noAccess" : "noCopy")}</h1>
      <p>{t(denied ? "accessHint" : "noCopyHint")}</p>
      {entries.length > 0 && <SyncStatus info={info} entries={entries} />}
      <div>
        <a href="/">{t("back")}</a>
        <button
          type="button"
          data-action="retry-read"
          onClick={info.retry}
          disabled={info.checking}
        >
          {info.checking ? <LoaderCircle className="sync-spin" /> : <RefreshCw />}
          {t("tryAgain")}
        </button>
      </div>
    </main>
  );
}
