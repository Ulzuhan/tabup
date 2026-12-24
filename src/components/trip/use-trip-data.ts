"use client";

import { useCallback, useMemo } from "react";
import { useSnapshot } from "@/lib/use-snapshot";
import { toAmount, toCents } from "@/lib/balances";
import { usePendingWrites, mergePending } from "@/lib/use-pending";
import type { TripData } from "./types";

async function decode(response: Response, account: string): Promise<TripData> {
  const data: TripData = await response.json();
  if (data.youAccount !== account) throw Error("Wrong account");
  return {
    ...data,
    cover: (response.headers.get("X-TabUp-Cover") as TripData["cover"]) || undefined,
  };
}

export function useTripData(id: string, expectedAccount?: string) {
  const {
    data,
    status,
    reload: loadTrip,
    checkedAt,
    checking,
  } = useSnapshot("/api/trips/" + id, expectedAccount || "", decode, id);
  const trip = data?.id === id && data.youAccount === expectedAccount ? data : null;
  const error = status === "expired" || status === "denied" || (!trip && status === "failed");
  const stale = status === "offline" || status === "failed";
  const {
    pending,
    refresh: refreshPending,
    flush: flushPending,
    storageError,
  } = usePendingWrites(status === "expired" ? undefined : expectedAccount, id);
  const retry = useCallback(async () => {
    await flushPending();
    await loadTrip();
  }, [flushPending, loadTrip]);
  const sync = { status, checkedAt, checking, retry, storageError };
  const view = useMemo(
    () => (trip ? mergePending(trip, trip.closedAt ? [] : pending) : null),
    [trip, pending],
  );

  const categoryBreakdown = useMemo(() => {
    if (!view) return [];
    const totals: Record<string, number> = {};
    for (const e of view.pricedExpenses)
      totals[e.category] = (totals[e.category] || 0) + toCents(e.amountBase);
    return Object.entries(totals)
      .sort((a, b) => b[1] - a[1])
      .map(([k, v]): [string, number] => [k, toAmount(v)]);
  }, [view]);

  const breakdownTotal = useMemo(
    () => toAmount(categoryBreakdown.reduce((sum, [, v]) => sum + toCents(v), 0)),
    [categoryBreakdown],
  );

  return {
    trip,
    error,
    stale,
    sync,
    view,
    categoryBreakdown,
    breakdownTotal,
    pending,
    loadTrip,
    refreshPending,
    flushPending,
  };
}
