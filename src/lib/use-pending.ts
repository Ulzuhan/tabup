"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { Expense, Payment, Trip } from "@/lib/types";

import { calculateBalances, calculateSettlements, expenseTotal } from "@/lib/balances";
import {
  flushQueue,
  needsReview,
  allPending,
  subscribeToQueue,
  type PendingWrite,
} from "@/lib/write-queue";

/** An expense that only exists in this browser so far. */
export interface PendingExpense extends Expense {
  pending: true;
  clientId: string;
}

/** Only read rows belonging to the signed-in account, even when the
 * group was removed and no longer has a server-side representation. */
export function usePendingWrites(userId?: string, tripId?: string) {
  const [entries, setEntries] = useState<PendingWrite[]>([]);
  const [storageError, setStorageError] = useState(false);
  const seq = useRef(0);
  const refresh = useCallback(async () => {
    const next = ++seq.current;
    const pending = await allPending(userId).catch(() => null);
    if (next !== seq.current) return;
    setStorageError(pending === null);
    if (pending) setEntries(pending);
  }, [userId]);
  const cancel = useCallback(() => {
    seq.current++;
  }, []);
  const flush = useCallback(
    async (manual = true) => {
      await flushQueue(userId, manual);
      await refresh();
    },
    [refresh, userId],
  );
  useEffect(() => {
    if (!userId) return;
    let mounted = true;
    const unsubscribe = subscribeToQueue(() => void refresh());
    const passive = () => {
      if (!document.hidden && navigator.onLine) void flush(false);
    };
    const reconnect = () => {
      void flush(false);
    };
    void Promise.resolve().then(async () => {
      if (!mounted) return;
      await refresh();
      if (mounted) reconnect();
    });
    window.addEventListener("online", reconnect);
    window.addEventListener("focus", passive);
    document.addEventListener("visibilitychange", passive);
    return () => {
      mounted = false;
      cancel();
      unsubscribe();
      window.removeEventListener("online", reconnect);
      window.removeEventListener("focus", passive);
      document.removeEventListener("visibilitychange", passive);
    };
  }, [refresh, flush, userId, cancel]);
  // A failed retry must not need a second offline → online transition.
  // No timer runs with an empty queue or only human decisions left.
  useEffect(() => {
    if (!userId) return;
    const next = entries
      .filter((w) => w.userId === userId && !needsReview(w))
      .reduce((when, w) => Math.min(when, Math.max(w.lease?.until ?? 0, w.nextTry ?? 0)), Infinity);
    if (!Number.isFinite(next)) return;
    const timer = window.setTimeout(
      () => {
        if (navigator.onLine && !document.hidden) void flush(false);
      },
      Math.max(5500, Math.min(next - Date.now() + 100, 120000)),
    );
    return () => clearTimeout(timer);
  }, [entries, userId, flush]);
  const pending = useMemo(
    () =>
      entries.filter((w) => !!userId && w.userId === userId && (!tripId || w.tripId === tripId)),
    [entries, userId, tripId],
  );
  return { pending, refresh, flush, storageError };
}

// The original response can be lost after commit. If a refresh has
// already returned a receipt, the queue must not add the same row again.
export function mergePending(trip: Trip, pending: PendingWrite[]) {
  const expenseKeys = new Set(trip.expenses.map((e) => e.clientId));
  const paymentKeys = new Set(trip.payments.map((p) => p.clientId));
  const pendingExpenses: PendingExpense[] = [];
  const pendingPayments: Payment[] = [];
  let awaitingRate = false;
  for (const write of pending) {
    if ((write.kind === "expense" ? expenseKeys : paymentKeys).has(write.clientId)) continue;
    // Once a reviewed amount is challenged by the server, keep its
    // draft on the device but show the current ledger, without that amount.
    if (needsReview(write)) continue;
    const body = write.body;
    const currency = String(body.currency ?? trip.currency);
    const foreign = currency !== trip.currency;
    const amount = Number(body.amount) || 0;
    const common = {
      id: `pending-${write.clientId}`,
      clientId: write.clientId,
      pending: true as const,
      amount,
      currency,
      awaitingRate: foreign,
      amountBase: foreign ? 0 : amount,
      rateAvailable: !foreign,
      date: Number(body.date ?? write.createdAt),
      note: body.note as string | undefined,
    };
    awaitingRate ||= foreign;
    if (write.kind === "expense") {
      pendingExpenses.push({
        ...common,
        description: String(body.description ?? ""),
        paidBy: String(body.paidBy ?? ""),
        splitAmong: (body.splitAmong as string[] | undefined) ?? trip.members.map((m) => m.id),
        splitMode: body.splitMode as PendingExpense["splitMode"],
        receipt: body.receipt as string | undefined,
        splitShares: body.splitShares as Record<string, number> | undefined,
        category: String(body.category ?? "other"),
      });
    } else {
      pendingPayments.push({
        ...common,
        method: body.method as Payment["method"],
        from: String(body.from ?? ""),
        to: String(body.to ?? ""),
      });
    }
  }
  const expenses = [...trip.expenses, ...pendingExpenses];
  const payments = [...trip.payments, ...pendingPayments];
  const priced = {
    ...trip,
    expenses: expenses.filter((e) => !e.awaitingRate),
    payments: payments.filter((p) => !p.awaitingRate),
  };
  const balances = calculateBalances(priced);
  return {
    expenses,
    payments,
    awaitingRate,
    pricedExpenses: priced.expenses,
    totalExpenses: expenseTotal(priced.expenses),
    balances,
    settlements: calculateSettlements(priced, balances),
  };
}
