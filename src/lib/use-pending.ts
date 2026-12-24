"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import type { Expense, Payment, Trip } from "@/lib/types";
import { useT } from "@/i18n/provider";
import { calculateBalances, calculateSettlements, expenseTotal } from "@/lib/balances";
import {
  flushQueue, needsRateReview,
  pendingFor,
  STUCK_AFTER,
  subscribeToQueue,
  type PendingWrite,
} from "@/lib/write-queue";

/** An expense that only exists in this browser so far. */
export interface PendingExpense extends Expense {
  pending: true;
  clientId: string;
}

/**
 * Queued writes for a trip, kept in step with the queue itself.
 *
 * Also flushes on mount and whenever the connection comes back, which is the moment
 * that matters: walking back into wifi should quietly deliver everything typed on the
 * mountain, with no button to press.
 */
export function usePendingWrites(
  tripId: string,
  /**
   * Whose queue this is. Undefined while the trip is still loading, and then nothing is
   * sent — a write belongs to the account that made it, and replaying somebody else's
   * under the session that happens to be signed in now is how one gets destroyed.
   */
  userId: string | undefined,
  onDelivered: () => void
) {
  const [pending, setPending] = useState<PendingWrite[]>([]);
  const t = useT();

  // The callback is held in a ref updated from an effect, never during render: callers
  // pass a fresh closure each time, and depending on it directly would resubscribe and
  // re-flush on every single render.
  const delivered = useRef(onDelivered);
  useEffect(() => {
    delivered.current = onDelivered;
  }, [onDelivered]);

  const refreshNumber = useRef(0);
  const refresh = useCallback(async () => {
    const current = ++refreshNumber.current;
    const entries = userId ? await pendingFor(tripId, userId) : [];
    if (current === refreshNumber.current) setPending(entries);
  }, [tripId, userId]);

  const attemptFlush = useCallback(async () => {
    if (!userId) return;
    const { dropped } = await flushQueue(userId);
    await refresh();
    // A write the server refused outright is gone, and it was somebody's money. It used
    // to disappear into a console warning; whoever typed it deserves to hear about it.
    if (dropped > 0) toast.error(t("offline.dropped", { count: dropped }));
  }, [refresh, t, userId]);

  useEffect(() => {
    // Deferred so no state is set during the render pass; both of these resolve after
    // IndexedDB answers anyway.
    Promise.resolve().then(refresh);
    // Flush on mount too: the queue may be left over from a previous session that was
    // closed before the connection returned.
    Promise.resolve().then(attemptFlush);

    const unsubscribe = subscribeToQueue((delivery) => {
      Promise.resolve().then(refresh);
      if (delivery && delivery.userId === userId && delivery.trips.has(tripId)) delivered.current();
    });
    const onOnline = () => attemptFlush();
    window.addEventListener("online", onOnline);
    return () => {
      unsubscribe();
      window.removeEventListener("online", onOnline);
    };
  }, [refresh, attemptFlush, tripId, userId]);

  return {
    pending: useMemo(() => pending.filter(w => !!userId && w.userId === userId && w.tripId === tripId),
      [pending, userId, tripId]),
    refresh, flush: attemptFlush,
  };
}

// The original response can be lost after commit. If a refresh has
// already returned a receipt, the queue must not add the same row again.
export function mergePending(trip: Trip, pending: PendingWrite[]) {
  const expenseKeys = new Set(trip.expenses.map(e => e.clientId));
  const paymentKeys = new Set(trip.payments.map(p => p.clientId));
  const pendingExpenses: PendingExpense[] = [];
  const pendingPayments: Payment[] = [];
  let awaitingRate = false;
  for (const write of pending) {
    if ((write.kind === "expense" ? expenseKeys : paymentKeys).has(write.clientId)) continue;
    // Once a reviewed amount is challenged by the server, keep its
    // draft on the device but show the current ledger, without that amount.
    if(write.kind==="payment" && needsRateReview(write)) continue;
    const body = write.body;
    const currency = String(body.currency ?? trip.currency);
    const foreign = currency !== trip.currency;
    const amount = Number(body.amount) || 0;
    const common = {
      id: `pending-${write.clientId}`,
      clientId: write.clientId, pending: true as const,
      amount, currency, awaitingRate: foreign,
      amountBase: foreign ? 0 : amount, rateAvailable: !foreign,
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
        ...common, method:body.method as Payment["method"], from: String(body.from ?? ""), to: String(body.to ?? ""),
      });
    }
  }
  const expenses = [...trip.expenses, ...pendingExpenses];
  const payments = [...trip.payments, ...pendingPayments];
  const priced = {
    ...trip, expenses: expenses.filter(e => !e.awaitingRate),
    payments: payments.filter(p => !p.awaitingRate),
  };
  const balances = calculateBalances(priced);
  return {
    expenses, payments, awaitingRate, pricedExpenses: priced.expenses,
    totalExpenses: expenseTotal(priced.expenses), balances,
    settlements: calculateSettlements(priced, balances),
  };
}

/**
 * How many of these have tried and failed rather than simply waited.
 *
 * The difference matters on screen: one is "there is no signal yet", the other is "this
 * is not going through and somebody should look".
 */
export function stuckCount(pending: PendingWrite[]): number {
  return pending.filter((w) => w.attempts >= STUCK_AFTER).length;
}
