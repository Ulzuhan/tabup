import { useRef, useState } from "react";
import { toast } from "sonner";
import type { Expense } from "@/lib/types";
import { ExpenseDialog, type ExpenseStart } from "@/components/trip/expense-dialog";
import {
  announce,
  hasReceipt,
  mayReview,
  type PendingWrite,
  newClientId,
  submitCreation,
  writeHeaders,
} from "@/lib/write-queue";
import { useServerError, useT } from "@/i18n/provider";
import { mergePending } from "@/lib/use-pending";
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
  const { trip, view, loadTrip, refreshPending } = data;
  const t = useT();
  const serverError = useServerError();

  const sending = useRef(false);
  const intent = useRef("");
  const original = useRef<PendingWrite | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [expense, setExpense] = useState<ExpenseStart | null>(null);
  function startExpense(options: Omit<ExpenseStart, "version">, row?: PendingWrite) {
    if (!trip || sending.current) return;
    toast.dismiss();
    original.current = row;
    intent.current = row?.clientId ?? "";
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
  const reviewPending = (row: PendingWrite) => {
    if (row.kind !== "expense" || !trip || trip.closedAt || !mayReview(row) || sending.current)
      return;
    // A conflicted draft is deliberately absent from the live balances.
    const source = { ...row, review: false, lastError: undefined };
    const queued = mergePending(trip, [source]).expenses.find((e) => e.clientId === row.clientId);
    if (queued) startExpense({ original: queued, recovered: true }, row);
  };

  const saveEntry = async (body: Record<string, unknown>, editing = false): Promise<boolean> => {
    if (!trip || sending.current) return false;
    sending.current = true;
    setBusy(true);
    // Keep one identity from the initial POST until the response is
    // acknowledged, even if the server committed just before a disconnect.
    const clientId = (intent.current ||= newClientId());
    const userId = trip.youAccount ?? undefined;
    const reviewing = original.current;
    let queued = false;
    let receiptId: string | undefined;
    try {
      if (reviewing && body.currency !== trip.currency && body.expectedBase == null) {
        toast.error(t("ledger.reviewOnline"));
        return false;
      }
      if (!userId || ((editing || reviewing) && (!navigator.onLine || data.stale))) {
        toast.error(t("ledger.reviewOnline"));
        return false;
      }
      try {
        if (editing) {
          const res = await fetch(`/api/trips/${id}/expense`, {
            method: "PATCH",
            headers: writeHeaders(userId),
            body: JSON.stringify(body),
          });
          const reply = await res.json().catch(() => null);
          if (!res.ok) {
            toast.error(serverError(reply, "expense.saveFailed"));
            await loadTrip();
            return false;
          }
          if (!hasReceipt(reply)) throw Error("No write confirmation");
          receiptId = reply.id;
          announce(userId, id);
        } else {
          const result = await submitCreation(
            {
              clientId,
              userId,
              tripId: id,
              kind: "expense",
              body,
              createdAt: reviewing?.createdAt ?? Date.now(),
            },
            reviewing,
          );
          if (result.error) {
            toast.error(serverError(result.reply, "expense.saveFailed"));
            if (result.status === 409) await loadTrip();
            return false;
          }
          queued = !!result.queued;
          receiptId = result.id;
        }
      } catch {
        toast.error(t(editing ? "common.serverUnreachable" : "ledger.notQueued"));
        if (navigator.onLine) await loadTrip();
        return false;
      }
      intent.current = "";
      closeExpense(receiptId ?? `pending-${clientId}`);
      if (queued) await refreshPending();
      else await loadTrip();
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
    reviewPending,
  };
}
