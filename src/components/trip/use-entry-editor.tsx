import { useRef, useState } from "react";
import { toast } from "sonner";
import type { Expense, Settlement } from "@/lib/types";
import { ExpenseDialog, type ExpenseStart } from "@/components/trip/expense-dialog";
import { SettleDialog, type PaymentDraft } from "@/components/trip/settle-dialog";
import { parseMoney } from "@/lib/money-input";
import {
  enqueue,
  hasReceipt,
  needsRateReview,
  newClientId,
  remove,
  writeHeaders,
} from "@/lib/write-queue";
import { useServerError, useT } from "@/i18n/provider";
import { afterDay } from "./ledger/model";
import type { useTripData } from "./use-trip-data";

const today = () => new Date().toISOString().split("T")[0];

/**
 * Both the group overview and the complete ledger use this editor. Keep one
 * write path for client IDs, offline recovery, split amounts and FX review.
 */
export function useEntryEditor(
  id: string,
  data: ReturnType<typeof useTripData>,
  onSaved?: () => void,
  actions?: { remove: (e: Expense) => Promise<boolean>; saved: (id?: string) => void },
) {
  const { trip, seeded, view, pending, loadTrip, refreshPending } = data;
  const t = useT();
  const serverError = useServerError();

  const sending = useRef(false);
  const intent = useRef("");
  const [busy, setBusy] = useState(false);
  const [expense, setExpense] = useState<ExpenseStart | null>(null);
  function startExpense(options: Omit<ExpenseStart, "version">, clientId = "") {
    if (!trip || sending.current) return;
    toast.dismiss();
    intent.current = clientId;
    if (!history.state?.tabupEntry) history.pushState({ ...history.state, tabupEntry: true }, "");
    setExpense({ ...options, version: trip.version });
  }
  function closeExpense(saved?: string) {
    setExpense(null);
    if (history.state?.tabupEntry) {
      if (saved && actions) {
        history.replaceState({ ...history.state, tabupEntry: false }, "");
      } else history.back();
    }
    if (saved) actions?.saved(saved);
  }
  const [settleOpen, setSettleOpen] = useState(false);
  const [paymentDraft, setPaymentDraft] = useState<PaymentDraft>({
    from: "",
    to: "",
    amount: "",
    currency: "",
    note: "",
    date: today(),
  });

  const patchPayment = (patch: Partial<PaymentDraft>) =>
    setPaymentDraft((d) => ({ ...d, ...patch }));

  /**
   * Open a suggestion for review, or use the last manual selection.
   *
   * Seeded on opening rather than when the trip loads: an effect that writes state the
   * moment data arrives is a render pass nobody asked for, and this is the only moment
   * the value is actually needed.
   */
  const openSettle = (suggestion?: Settlement) => {
    if (sending.current) return;
    toast.dismiss();
    intent.current = "";
    if (suggestion && trip) {
      setPaymentDraft({
        from: suggestion.from,
        to: suggestion.to,
        currency: trip.currency,
        amount: suggestion.amount.toFixed(2),
        note: "",
        date: today(),
      });
    } else if (seeded) {
      setPaymentDraft((d) => ({
        ...d,
        amount: "",
        note: "",
        date: today(),
        from: d.from || seeded.from,
        to: d.to || seeded.to,
        currency: trip?.currency || "EUR",
      }));
    }
    setSettleOpen(true);
  };

  const toReview = pending.find(needsRateReview);
  const reviewPending = () => {
    if (!toReview || !trip || sending.current) return;
    const { body: d, clientId, kind } = toReview;
    const common = {
      amount: String(d.amount),
      currency: String(d.currency ?? trip.currency),
      date: new Date(Number(d.date ?? toReview.createdAt)).toISOString().slice(0, 10),
      note: String(d.note ?? ""),
    };
    intent.current = clientId;
    if (kind === "payment") {
      setPaymentDraft({ ...common, from: String(d.from), to: String(d.to) });
      setSettleOpen(true);
    } else {
      const queued = view?.expenses.find((e) => e.clientId === clientId);
      if (queued) startExpense({ original: queued }, clientId);
    }
  };

  const saveEntry = async (
    kind: "expense" | "payment",
    body: Record<string, unknown>,
    editing = false,
  ): Promise<boolean> => {
    if (!trip || sending.current) return false;
    sending.current = true;
    setBusy(true);
    // Keep one identity from the initial POST until the response is
    // acknowledged, even if the server committed just before a disconnect.
    const clientId = (intent.current ||= newClientId());
    const userId = trip.youAccount ?? undefined;
    const reviewing = toReview?.clientId === clientId;
    let queued = false;
    let receiptId: string | undefined;
    try {
      if (reviewing && body.currency !== trip.currency && body.expectedBase == null) {
        toast.error(t("ledger.reviewOnline"));
        return false;
      }
      try {
        const res = await fetch(`/api/trips/${id}/${kind}`, {
          method: editing ? "PATCH" : "POST",
          headers: writeHeaders(userId),
          body: JSON.stringify({ ...body, clientId: editing ? undefined : clientId }),
        });
        const data = await res.json().catch(() => null);
        if (!res.ok && (res.status < 500 || data?.code)) {
          toast.error(
            serverError(data, kind === "expense" ? "expense.saveFailed" : "settle.failed"),
          );
          if (editing && res.status === 409) await loadTrip();
          return false;
        }
        if (!res.ok || !hasReceipt(data)) throw new Error("No write confirmation");
        receiptId = (data as { id: string }).id;
      } catch {
        // Never replay a stale edit or attribute an anonymous write to
        // whichever account happens to use this device later.
        if (editing || !userId) {
          toast.error(t("common.serverUnreachable"));
          return false;
        }
        try {
          await enqueue({ clientId, userId, tripId: id, kind, body, createdAt: Date.now() });
          queued = true;
        } catch {
          toast.error(t("ledger.notQueued"));
          return false;
        }
      }

      intent.current = "";
      if (kind === "expense") {
        closeExpense(receiptId ?? `pending-${clientId}`);
      } else {
        setSettleOpen(false);
        setPaymentDraft((d) => ({ ...d, amount: "", note: "" }));
      }
      if (queued) await refreshPending();
      else {
        await loadTrip();
        if (reviewing) await remove(clientId).catch(() => toast.error(t("common.somethingWrong")));
      }
      onSaved?.();
      toast.success(
        queued
          ? t("offline.queued")
          : kind === "payment"
            ? t("settle.recorded")
            : editing
              ? t("expense.updated")
              : t("expense.added"),
      );
      return true;
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };

  const submitPayment = (expectedBase?: number) =>
    saveEntry("payment", {
      from: paymentDraft.from,
      to: paymentDraft.to,
      amount: parseMoney(paymentDraft.amount),
      currency: paymentDraft.currency || trip?.currency,
      note: paymentDraft.note.trim() || undefined,
      date: new Date(paymentDraft.date).getTime(),
      expectedBase,
    });

  const openNewExpense = () => startExpense({});
  const openEditExpense = (original: Expense, focus?: ExpenseStart["focus"]) =>
    startExpense({ original, editing: true, focus });
  const duplicateExpense = (e: Expense) => {
    // A duplicate is a new transaction. Never share the original's
    // immutable receipt or its exchange-rate snapshot with the copy.
    startExpense({
      original: {
        ...e,
        id: "",
        receipt: undefined,
        clientId: undefined,
        date: new Date(afterDay()).getTime(),
        exchangeRate: undefined,
      },
    });
    toast.info(t("expense.duplicated"));
  };
  const dialogs = trip && (
    <>
      {expense && (
        <ExpenseDialog
          trip={trip}
          view={view}
          start={expense}
          sheet={!actions}
          onRemove={
            actions
              ? async (e) => {
                  const deleted = await actions.remove(e);
                  if (deleted) closeExpense();
                  return deleted;
                }
              : undefined
          }
          onClose={() => {
            if (!sending.current) closeExpense();
          }}
          onSubmit={(body, editing) => saveEntry("expense", body, editing)}
        />
      )}
      <SettleDialog
        key={settleOpen ? "pay-open" : "pay-closed"}
        balances={view?.balances ?? []}
        settlements={view?.settlements ?? []}
        tripId={id}
        open={settleOpen}
        onOpenChange={(open) => {
          if (!sending.current) setSettleOpen(open);
        }}
        members={trip.members}
        currency={trip.currency}
        draft={paymentDraft}
        setDraft={patchPayment}
        busy={busy}
        onSubmit={submitPayment}
      />
    </>
  );

  return {
    dialogs,
    open: !!expense || settleOpen,
    expenseOpen: !!expense,
    busy,
    openNewExpense,
    startExpense,
    openSettle,
    openEditExpense,
    duplicateExpense,
    toReview,
    reviewPending,
  };
}
