import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import {
  LockKeyhole,
  Download,
  Eye,
  EyeOff,
  Loader2,
  Pause,
  Play,
  Trash2,
  ChevronDown,
  WalletCards,
  CalendarClock,
  Pencil,
} from "lucide-react";
import { useServerError, useT, useIntlLocale } from "@/i18n/provider";
import { useSession } from "@/app/session";
import { Workspace, NewButton, useAmountMask } from "@/app/groups/workspace";
import { EntryIcon, Money, Flag } from "@/app/groups/ui";
import { useT as useGroups } from "@/app/groups/i18n";
import { toCents } from "@/lib/balances";
import { writeHeaders } from "@/lib/write-queue";
import { useCategoryName } from "@/components/category-icon";
import {
  RecurringDialog,
  type RecurringDraft,
  emptyRecurring,
} from "@/components/recurring/recurring-dialog";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  activeAt,
  byCategory,
  chargedInMonth,
  monthlyTotal,
  nextCharge,
  upcoming,
  type Recurring,
} from "@/lib/recurring";

// Accumulate in annual cents and round only once per currency. This includes
// all 52 weekly charges and never re-prices a standing cost to add it up.
function monthlyByCurrency(items: Recurring[], at: number) {
  const totals = new Map<string, number>();
  for (const item of items) {
    const times = { weekly: 52, monthly: 12, quarterly: 4, yearly: 1 }[
      item.period
    ];
    const annual = activeAt(item, at) ? toCents(item.amount) * times : 0;
    totals.set(item.currency, (totals.get(item.currency) ?? 0) + annual);
  }
  return [...totals]
    .map(([code, total]) => ({ code, amount: Math.round(total / 12) }))
    .sort((a, b) => a.code.localeCompare(b.code));
}

export default function RecurringPage() {
  const { user } = useSession();
  const account = user?.id ?? "";
  const { hidden, toggle } = useAmountMask(account);
  const [items, setItems] = useState<Recurring[]>([]);
  const t = useT(),
    u = useGroups(),
    serverError = useServerError(),
    locale = useIntlLocale(),
    categoryName = useCategoryName();
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false),
    [stale, setStale] = useState(false);
  const [at, setAt] = useState(Date.now);
  const sequence = useRef(0);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<string | null>(null);
  const [draft, setDraft] = useState<RecurringDraft>(emptyRecurring());
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState<Recurring | null>(null);

  const load = useCallback(async () => {
    const current = ++sequence.current;
    try {
      const res = await fetch("/api/recurring", {
        headers: { "X-TabUp-Account": account },
      });
      if (!res.ok || res.headers.get("X-TabUp-Account") !== account)
        throw Error();
      const data = await res.json();
      if (current !== sequence.current) return;
      setItems(data.items);
      setAt(Date.now());
      setStale(res.headers.get("X-TabUp-Offline") === "1");
      setFailed(false);
    } catch {
      if (current === sequence.current) {
        setItems([]);
        setFailed(true);
      }
    } finally {
      if (current === sequence.current) setLoading(false);
    }
  }, [account]);
  useEffect(() => {
    void Promise.resolve().then(load);
    const reload = () => {
      if (!document.hidden) void load();
    };
    const restore = (e: PageTransitionEvent) => {
      if (e.persisted) reload();
    };
    window.addEventListener("online", reload);
    window.addEventListener("pageshow", restore);
    document.addEventListener("visibilitychange", reload);
    return () => {
      window.removeEventListener("online", reload);
      window.removeEventListener("pageshow", restore);
      document.removeEventListener("visibilitychange", reload);
    };
  }, [load]);
  const active = useMemo(
    () => items.filter((i) => activeAt(i, at)),
    [items, at],
  );
  const perMonth = useMemo(() => monthlyTotal(items, at), [items, at]);
  const categories = useMemo(() => byCategory(items, at), [items, at]);
  const next30 = useMemo(() => upcoming(items, 30, at), [items, at]);
  const thisMonth = useMemo(() => {
    const date = new Date(at);
    return chargedInMonth(items, date.getUTCFullYear(), date.getUTCMonth());
  }, [items, at]);
  const totals = useMemo(() => monthlyByCurrency(items, at), [items, at]);
  async function togglePaused(item: Recurring) {
    if (busy) return;
    setBusy(true);
    try {
      const res = await fetch("/api/recurring/" + item.id + "/pause", {
        method: "PATCH",
        headers: writeHeaders(account),
        body: JSON.stringify({ paused: item.pausedAt == null }),
      });
      if (!res.ok) {
        toast.error(u("saveFailure"));
        return;
      }
      await load();
      toast.success(t("recurring.saved"));
    } catch {
      toast.error(t("common.serverUnreachable"));
    } finally {
      setBusy(false);
    }
  }
  const save = async () => {
    setBusy(true);
    try {
      const res = await fetch("/api/recurring", {
        method: editing ? "PATCH" : "POST",
        headers: writeHeaders(account),
        body: JSON.stringify({ ...draft, id: editing ?? undefined }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        toast.error(serverError(data, "common.somethingWrong"));
        return;
      }
      setOpen(false);
      setEditing(null);
      await load();
      toast.success(t("recurring.saved"));
    } catch {
      toast.error(t("common.serverUnreachable"));
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!confirm) return;
    setBusy(true);
    try {
      const res = await fetch("/api/recurring", {
        method: "DELETE",
        headers: writeHeaders(account),
        body: JSON.stringify({ id: confirm.id }),
      });
      if (!res.ok) {
        toast.error(t("common.somethingWrong"));
        return;
      }
      await load();
      toast.success(t("recurring.deleted"));
    } catch {
      toast.error(t("common.serverUnreachable"));
    } finally {
      setBusy(false);
      setConfirm(null);
    }
  };

  const openNew = () => {
    setEditing(null);
    setDraft({ ...emptyRecurring(), currency: user?.defaultCurrency || "EUR" });
    setOpen(true);
  };

  const openEdit = (item: Recurring) => {
    setEditing(item.id);
    setDraft({
      name: item.name,
      amount: String(item.amount),
      currency: item.currency,
      period: item.period,
      chargeDay: String(item.chargeDay),
      chargeMonth: item.chargeMonth ? String(item.chargeMonth) : "1",
      category: item.category,
      startedAt: new Date(item.startedAt).toISOString().split("T")[0],
      endedAt: item.endedAt
        ? new Date(item.endedAt).toISOString().split("T")[0]
        : "",
      note: item.note ?? "",
    });
    setOpen(true);
  };

  const dayLabel = (ms: number) =>
    new Date(ms).toLocaleDateString(locale, {
      timeZone: "UTC",
      day: "numeric",
      month: "short",
    });
  return (
    <>
      <Workspace tab="fixed" hidden={hidden}>
        <main id="main" className="workspace personal">
          <div className="heading">
            <div>
              <h1>{u("fixed")}</h1>
              <span className="count private" title={u("private")}>
                <LockKeyhole size={13} />
                <span>{u("private")}</span>
              </span>
            </div>
            <NewButton onClick={openNew} fixed />
          </div>
          {loading ? (
            <div role="status" className="centered">
              <span className="loading" />
              {u("loading")}
            </div>
          ) : failed ? (
            <div role="alert" className="status-note">
              {u("fixedFailure")}
              <button className="secondary" onClick={() => void load()}>
                {u("retry")}
              </button>
            </div>
          ) : (
            <>
              {stale && (
                <p role="status" className="status-note">
                  {u("offline")}
                </p>
              )}
              <div className="fixed-board">
                <section className="sheet private-list" aria-label={u("fixed")}>
                  <p className="private-hint">
                    <LockKeyhole size={18} />
                    {u("personalHelp")}
                  </p>
                  {!items.length && (
                    <p className="hint no-costs">{u("fixedEmpty")}</p>
                  )}
                  {items.map((item) => {
                    const cancelled =
                      item.endedAt != null && item.endedAt <= at;
                    const paused = item.pausedAt != null;
                    const next = nextCharge(item, at);
                    const label =
                      u(paused ? "resume" : "pause") + " · " + item.name;
                    return (
                      <div
                        key={item.id}
                        className={
                          "cost" + (paused || cancelled ? " paused" : "")
                        }
                      >
                        <EntryIcon category={item.category} />
                        <button
                          type="button"
                          className="caption cost-name"
                          title={u("editCost", { name: item.name })}
                          disabled={busy}
                          onClick={() => openEdit(item)}
                        >
                          <strong>
                            {item.name} <Pencil size={13} />
                          </strong>
                          <small>
                            {t(`recurring.${item.period}`)}
                            {cancelled
                              ? " · " + t("recurring.cancelled")
                              : paused
                                ? " · " + u("paused")
                                : next != null
                                  ? " · " + dayLabel(next)
                                  : ""}
                          </small>
                          <span className="sr"> · {t("common.edit")}</span>
                        </button>
                        <Money
                          value={toCents(item.amount)}
                          code={item.currency}
                        />
                        <div className="cost-actions">
                          {!cancelled && (
                            <button
                              type="button"
                              className="icon-btn secondary"
                              disabled={busy}
                              data-cost={item.id}
                              aria-label={label}
                              title={label}
                              onClick={() => void togglePaused(item)}
                            >
                              {paused ? <Play /> : <Pause />}
                            </button>
                          )}
                          <button
                            type="button"
                            className="icon-btn plain"
                            disabled={busy}
                            aria-label={u("deleteCost", { name: item.name })}
                            title={t("common.delete")}
                            onClick={() => setConfirm(item)}
                          >
                            <Trash2 />
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </section>
                <aside className="sheet personal-summary">
                  <div className="row-title">
                    <h2>
                      <WalletCards size={19} />
                      {u("month")}
                    </h2>
                    <button
                      className="icon-btn plain"
                      onClick={toggle}
                      aria-label={u(hidden ? "show" : "hide")}
                      title={u(hidden ? "show" : "hide")}
                    >
                      {hidden ? <EyeOff /> : <Eye />}
                    </button>
                  </div>
                  {totals.map(({ code, amount }) => (
                    <div className="total-private" key={code}>
                      <Flag code={code} />
                      {code}
                      <Money value={amount} code={code} />
                    </div>
                  ))}
                  {!items.length && (
                    <p className="hint">{t("recurring.empty")}</p>
                  )}
                </aside>
              </div>
              {!!items.length && (
                <div className="recurring-footer">
                  <details className="sheet analysis">
                    <summary>
                      {u("details")}
                      <ChevronDown size={17} />
                    </summary>
                    <div className="analysis-columns">
                      <div>
                        <h3>{t("recurring.total")} · EUR</h3>
                        <div className="review-line">
                          {t("recurring.active", { count: active.length })}
                          <Money value={toCents(perMonth)} code="EUR" />
                        </div>
                        <div className="review-line">
                          {t("recurring.perYear")}
                          <Money value={toCents(perMonth * 12)} code="EUR" />
                        </div>
                        <div className="review-line">
                          {t("recurring.thisMonth")}
                          <Money value={toCents(thisMonth)} code="EUR" />
                        </div>
                        {!!categories.length && <h3>{t("trip.byCategory")}</h3>}
                        {categories.map(([id, amount]) => (
                          <div key={id} className="review-line">
                            <EntryIcon category={id} />
                            <span>{categoryName(id)}</span>
                            {!hidden && perMonth > 0 && (
                              <small>
                                {Math.round((amount / perMonth) * 100)}%
                              </small>
                            )}
                            <Money value={toCents(amount)} code="EUR" />
                          </div>
                        ))}
                      </div>
                      <div>
                        <h3>
                          <CalendarClock size={16} />
                          {t("recurring.upcoming")}
                        </h3>
                        {next30.length ? (
                          next30.map(({ item, at: when }) => (
                            <div
                              key={item.id + "-" + when}
                              className="review-line"
                            >
                              <small>{dayLabel(when)}</small>
                              <span>{item.name}</span>
                              <Money
                                value={toCents(item.amount)}
                                code={item.currency}
                              />
                            </div>
                          ))
                        ) : (
                          <p className="hint">—</p>
                        )}
                      </div>
                    </div>
                  </details>
                  <a
                    className="secondary export-costs"
                    href="/api/recurring/export"
                    download
                  >
                    <Download size={17} />
                    {t("trip.exportCsv")}
                  </a>
                </div>
              )}
            </>
          )}
        </main>
      </Workspace>
      <RecurringDialog
        open={open}
        onOpenChange={setOpen}
        editing={Boolean(editing)}
        draft={draft}
        setDraft={(patch) => setDraft((d) => ({ ...d, ...patch }))}
        busy={busy}
        onSubmit={save}
      />

      <Dialog
        open={Boolean(confirm)}
        onOpenChange={(o) => !o && setConfirm(null)}
      >
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>{confirm?.name}</DialogTitle>
            <DialogDescription>{t("confirm.deleteHint")}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setConfirm(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="destructive" onClick={remove} disabled={busy}>
              {busy ? (
                <Loader2 className="size-4 animate-spin" />
              ) : (
                t("common.delete")
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
