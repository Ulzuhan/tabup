import { useRef, useState } from "react";
import { toast } from "sonner";
import type { Expense, Member, Settlement } from "@/lib/types";
import { ExpenseDialog, type ExpenseDraft } from "@/components/trip/expense-dialog";
import { SettleDialog, type PaymentDraft } from "@/components/trip/settle-dialog";
import { parseMoney, savedPercent, splitInfo } from "@/lib/money-input";
import { enqueue, hasReceipt, needsRateReview, newClientId, remove, writeHeaders } from "@/lib/write-queue";
import { useServerError, useT } from "@/i18n/provider";
import { useCategoryName } from "@/components/category-icon";
import type { useTripData } from "./use-trip-data";

const today = () => new Date().toISOString().split("T")[0];

/**
 * `you` rather than the first member in the list.
 *
 * Whoever is typing is usually whoever paid — they are the one holding the phone — and
 * defaulting to the top of the list meant the commonest case needed a correction every
 * single time. Falls back to the first member for a reader who is in nobody's split yet.
 */
const emptyExpense = (currency: string, members: Member[], you: string | null): ExpenseDraft => ({
  description: "",
  amount: "",
  currency,
  paidBy: you ?? members[0]?.id ?? "",
  splitAmong: members.map((m) => m.id),
  category: "food",
  note: "",
  splitMode: "equal",
  splitValues: {},
  date: today(),
});

/**
 * Both the group overview and the complete ledger use this editor. Keep one
 * write path for client IDs, offline recovery, split amounts and FX review.
 */
export function useEntryEditor(id: string, data: ReturnType<typeof useTripData>, onSaved?: () => void) {
  const {trip, seeded, view, pending, loadTrip, refreshPending} = data;
  const t = useT();
  const serverError = useServerError();
  const categoryName = useCategoryName();
  const sending = useRef(false);
  const intent = useRef("");
  const [busy, setBusy] = useState(false);
  const [expenseOpen, setExpenseOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [expenseDraft, setExpenseDraft] = useState<ExpenseDraft>(emptyExpense("EUR", [], null));

  const [settleOpen, setSettleOpen] = useState(false);
  const [paymentDraft, setPaymentDraft] = useState<PaymentDraft>({
    from: "",
    to: "",
    amount: "",
    currency: "",
    note: "",
    date: today(),
  });

  const patchExpense = (patch: Partial<ExpenseDraft>) =>
    setExpenseDraft((d) => ({
      ...d, ...patch,
      savedWeights: patch.splitAmong || patch.splitMode || patch.splitValues ? undefined : d.savedWeights,
    }));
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
        from: suggestion.from, to: suggestion.to, currency: trip.currency,
        amount: suggestion.amount.toFixed(2), note: "", date: today(),
      });
    } else if (seeded) {
      setPaymentDraft((d) => ({
        ...d,
        amount: "", note: "", date: today(),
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
      amount: String(d.amount), currency: String(d.currency ?? trip.currency),
      date: new Date(Number(d.date ?? toReview.createdAt)).toISOString().slice(0, 10),
      note: String(d.note ?? ""),
    };
    intent.current = clientId;
    if (kind === "payment") {
      setPaymentDraft({ ...common, from: String(d.from), to: String(d.to) });
      setSettleOpen(true);
    } else {
      const ids = (d.splitAmong as string[] | undefined) ?? trip.members.map(m => m.id);
      const weights = d.splitShares as Record<string, number> | undefined;
      setEditingId(null);
      setExpenseDraft({
        ...common, description: String(d.description), paidBy: String(d.paidBy),
        category: String(d.category ?? "other"), receipt: d.receipt as string | undefined,
        splitAmong: ids, splitMode: weights ? "percent" : "equal",
        splitValues: savedPercent(ids, weights), savedWeights: weights,
      });
      setExpenseOpen(true);
    }
  };

  const saveEntry = async (
    kind: "expense" | "payment", body: Record<string, unknown>, editing = false,
  ): Promise<boolean> => {
    if (!trip || sending.current) return false;
    sending.current = true;
    setBusy(true);
    // Keep one identity from the initial POST until the response is
    // acknowledged, even if the server committed just before a disconnect.
    const clientId = intent.current ||= newClientId();
    const userId = trip.youAccount ?? undefined;
    const reviewing = toReview?.clientId === clientId;
    let queued = false;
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
          toast.error(serverError(data, kind === "expense" ? "expense.saveFailed" : "settle.failed"));
          return false;
        }
        if (!res.ok || !hasReceipt(data)) throw new Error("No write confirmation");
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
        setExpenseOpen(false);
        setEditingId(null);
      } else {
        setSettleOpen(false);
        setPaymentDraft(d => ({ ...d, amount: "", note: "" }));
      }
      if (queued) await refreshPending();
      else {
        await loadTrip();
        if (reviewing) await remove(clientId).catch(() => toast.error(t("common.somethingWrong")));
      }
      onSaved?.();
      toast.success(queued ? t("offline.queued") : kind === "payment" ?
        t("settle.recorded") : editing ? t("expense.updated") : t("expense.added"));
      return true;
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };

  const original = editingId ? trip?.expenses.find(e => e.id === editingId) : undefined;

  const submitExpense = async (expectedBase?: number) => {
    const d = expenseDraft;
    const amount = parseMoney(d.amount);
    const { balanced, positive } = splitInfo(d, amount);
    if (!balanced || !(amount > 0)) return false;
    const sameDay = original && new Date(original.date).toISOString().slice(0, 10) === d.date;
    return saveEntry("expense", {
      expenseId: editingId ?? undefined,
      description: d.description.trim() || categoryName(d.category),
      amount, expectedBase, currency: d.currency, paidBy: d.paidBy,
      category: d.category, note: d.note.trim() || (editingId ? "" : undefined),
      receipt: d.receipt ?? (original?.receipt ? null : undefined),
      splitAmong: positive.map(([mid]) => mid),
      splitShares: d.splitMode === "equal" ? (editingId ? {} : undefined) : Object.fromEntries(positive),
      date: sameDay ? original.date : new Date(d.date).getTime(),
    }, !!editingId);
  };

  const submitPayment = (expectedBase?: number) => saveEntry("payment", {
    from: paymentDraft.from,
    to: paymentDraft.to,
    amount: parseMoney(paymentDraft.amount),
    currency: paymentDraft.currency || trip?.currency,
    note: paymentDraft.note.trim() || undefined,
    date: new Date(paymentDraft.date).getTime(),
    expectedBase,
  });

  const openNewExpense = () => {
    if (!trip) return;
    setEditingId(null);
    setExpenseDraft(emptyExpense(trip.currency, trip.members, trip.you));
    toast.dismiss();
    intent.current = "";
    setExpenseOpen(true);
  };

  /**
   * Opens a copy of an expense, dated today and not yet saved.
   *
   * "Another coffee" is the single most repeated action on a trip, and retyping the
   * same four fields for it is the kind of friction that makes people stop bothering.
   */
  const duplicateExpense = (expense: Expense) => {
    setEditingId(null);
    setExpenseDraft({
      description: expense.description,
      amount: String(expense.amount),
      currency: expense.currency,
      paidBy: expense.paidBy,
      splitAmong: [...expense.splitAmong],
      category: expense.category,
      note: expense.note ?? "",
      receipt: expense.receipt,
      splitMode: expense.splitShares ? "percent" : "equal",
      splitValues: savedPercent(expense.splitAmong, expense.splitShares),
      savedWeights: expense.splitShares,
      date: today(),
    });
    toast.dismiss();
    intent.current = "";
    setExpenseOpen(true);
    toast.info(t("expense.duplicated"));
  };

  const openEditExpense = (expense: Expense) => {
    setEditingId(expense.id);
    setExpenseDraft({
      description: expense.description,
      amount: String(expense.amount),
      currency: expense.currency,
      paidBy: expense.paidBy,
      splitAmong: [...expense.splitAmong],
      category: expense.category,
      note: expense.note ?? "",
      receipt: expense.receipt,
      splitMode: expense.splitShares ? "percent" : "equal",
      // Stored shares are proportions on an arbitrary scale, so they are normalised to
      // percentages — the one reading that is always right, whatever scale was used.
      splitValues: savedPercent(expense.splitAmong, expense.splitShares),
      savedWeights: expense.splitShares,
      date: new Date(expense.date).toISOString().split("T")[0],
    });
    toast.dismiss();
    intent.current = "";
    setExpenseOpen(true);
  };

  const dialogs = trip && (
    <>
      <ExpenseDialog
        key={expenseOpen ? "edit-open" : "edit-closed"}
        open={expenseOpen}
        base={trip.currency}
        original={original}
        onOpenChange={open => { if (!sending.current) setExpenseOpen(open); }}
        editing={Boolean(editingId)}
        members={trip.members}
        draft={expenseDraft}
        setDraft={patchExpense}
        busy={busy}
        onSubmit={submitExpense}
        tripId={id}
      />

      <SettleDialog
        key={settleOpen ? "pay-open" : "pay-closed"}
        balances={view?.balances ?? []}
        settlements={view?.settlements ?? []}
        tripId={id}
        open={settleOpen}
        onOpenChange={open => { if (!sending.current) setSettleOpen(open); }}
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
    dialogs, open: expenseOpen || settleOpen, busy, openNewExpense, openSettle,
    openEditExpense, duplicateExpense, toReview, reviewPending,
  };
}
