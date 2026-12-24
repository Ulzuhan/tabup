import { useRef, useState } from "react";
import { toast } from "sonner";
import type { Expense } from "@/lib/types";
import { ExpenseDialog, type ExpenseStart } from "@/components/trip/expense-dialog";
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
  const { trip, view, pending, loadTrip, refreshPending } = data;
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
  const toReview = pending.find(needsRateReview);
  const reviewPending = () => {
    if (!toReview || toReview.kind !== "expense" || !trip || sending.current) return;
    const queued = view?.expenses.find((e) => e.clientId === toReview.clientId);
    if (queued) startExpense({ original: queued }, toReview.clientId);
  };

  const saveEntry = async (body: Record<string, unknown>, editing = false): Promise<boolean> => {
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
        const res = await fetch(`/api/trips/${id}/expense`, {
          method: editing ? "PATCH" : "POST",
          headers: writeHeaders(userId),
          body: JSON.stringify({ ...body, clientId: editing ? undefined : clientId }),
        });
        const data = await res.json().catch(() => null);
        if (!res.ok && (res.status < 500 || data?.code)) {
          toast.error(serverError(data, "expense.saveFailed"));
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
          await enqueue({
            clientId,
            userId,
            tripId: id,
            kind: "expense",
            body,
            createdAt: Date.now(),
          });
          queued = true;
        } catch {
          toast.error(t("ledger.notQueued"));
          return false;
        }
      }

      intent.current = "";
      closeExpense(receiptId ?? `pending-${clientId}`);
      if (queued) await refreshPending();
      else {
        await loadTrip();
        if (reviewing) await remove(clientId).catch(() => toast.error(t("common.somethingWrong")));
      }
      onSaved?.();
      toast.success(
        queued ? t("offline.queued") : editing ? t("expense.updated") : t("expense.added"),
      );
      return true;
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };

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
          onSubmit={(body, editing) => saveEntry(body, editing)}
        />
      )}
    </>
  );

  return {
    dialogs,
    open: !!expense,
    expenseOpen: !!expense,
    busy,
    openNewExpense,
    startExpense,
    openEditExpense,
    duplicateExpense,
    toReview,
    reviewPending,
  };
}
