import { useEffect, useRef } from "react";
import { toast } from "sonner";
import { enqueue, hasReceipt, writeHeaders, needsRateReview, remove } from "@/lib/write-queue";
import { useServerError } from "@/i18n/provider";
import type { useTripData } from "../use-trip-data";
import type { Session, SettlementRequest } from "./panel";
import type { TripData } from "../types";
import { useLocale } from "./ui";

function payload(trip: TripData, request: SettlementRequest) {
  const expectedVersion = trip.version;
  if (!("value" in request))
    return {
      settlement: request.action,
      expectedVersion,
      pendingInvites: trip.pendingInvites ?? 0,
    };
  const { value: p, action, detail, reason } = request;
  const edit = {
    settlement: action,
    paymentId: p.id,
    expectedVersion,
    reason,
    detail: reason === "otherReason" ? detail : undefined,
  };
  if (action === "void") return edit;
  return {
    ...(action === "correct" ? edit : { expectedVersion }),
    from: p.from,
    to: p.to,
    currency: p.currency,
    amount: p.amount,
    date: p.date,
    method: p.method === "unspecified" ? "" : p.method,
    note: p.note ?? "",
    expectedBase: p.amountBase,
    offset: -new Date().getTimezoneOffset(),
  };
}

// Other tabs send a version, never names, amounts, credentials or receipts.
function useLedgerUpdates({ trip, loadTrip }: ReturnType<typeof useTripData>) {
  const id = trip?.id,
    version = trip?.version,
    viewer = trip?.youAccount;
  useEffect(() => {
    if (!id || !viewer) return;
    const channel =
      typeof BroadcastChannel === "function"
        ? new BroadcastChannel(`tabup-ledger-${viewer}-${id}`)
        : undefined;
    const refresh = () => {
      if (document.visibilityState === "visible" && navigator.onLine) void loadTrip();
    };
    if (channel) {
      channel.onmessage = (e) => {
        if (typeof e.data === "number" && e.data > (version ?? 0)) refresh();
      };
      channel.postMessage(version);
    }
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("online", refresh);
    return () => {
      channel?.close();
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("online", refresh);
    };
  }, [id, viewer, version, loadTrip]);
}

export function useSettlementWrites(data: ReturnType<typeof useTripData>): Session["commit"] {
  useLedgerUpdates(data);
  const { trip, stale, loadTrip, refreshPending, pending } = data;
  const busy = useRef(false);
  const serverError = useServerError();
  const { t } = useLocale();
  return async function commit(request) {
    if (!trip || busy.current) return;
    const userId = trip.youAccount;
    const clientId = request.action === "register" ? request.value.id : undefined;
    const reviewing =
      !!clientId &&
      pending.some((w) => w.clientId === clientId && w.kind === "payment" && needsRateReview(w));
    if (
      pending.length &&
      !reviewing &&
      request.action !== "reopen" &&
      (!clientId || pending.some(needsRateReview))
    ) {
      toast.error(t("syncFirst"));
      return;
    }
    if (!userId || ((!clientId || reviewing) && (!navigator.onLine || stale))) {
      toast.error(t("onlineOnly"));
      return;
    }
    busy.current = true;
    const body = payload(trip, request);
    const after = reviewing
      ? []
      : pending
          .filter(
            (w) =>
              !(w.kind === "payment" ? trip.payments : trip.expenses).some(
                (row) => row.clientId === w.clientId,
              ),
          )
          .map(({ kind, clientId }) => ({ kind, clientId }));
    try {
      if (clientId && after.length) {
        // Every committed new entry advances this trip exactly once. A
        // concurrent edit will force review, not automatically reprice a payment.
        body.expectedVersion += after.length;
        await enqueue({
          tripId: trip.id,
          clientId,
          userId,
          kind: "payment",
          body,
          after,
          createdAt: Math.max(Date.now(), ...pending.map((w) => w.createdAt + 1)),
        });
        await refreshPending();
        return { queued: true };
      }
      const res = await fetch(`/api/trips/${trip.id}${clientId ? "/payment" : ""}`, {
        method: clientId ? "POST" : "PATCH",
        headers: writeHeaders(userId),
        body: JSON.stringify({ ...body, clientId }),
      });
      const answer = await res.json().catch(() => null);
      if (!res.ok && (res.status < 500 || answer?.code)) {
        const text =
          answer?.code === "group_closed"
            ? t("closedHint")
            : answer?.code === "payment_limit"
              ? t("excessPayment")
              : answer?.code === "balance_outstanding" || answer?.code === "entry_changed"
                ? t("outOfDate")
                : serverError(answer, "common.somethingWrong");
        toast.error(text);
        if (res.status === 409 || res.status === 403) await loadTrip();
        return;
      }
      if (!res.ok || !(clientId ? hasReceipt(answer) : answer?.success === true))
        throw Error("Unconfirmed write");
      await loadTrip();
      if (reviewing) await remove(clientId).catch(() => toast.error(t("tryPayment")));
      return { id: answer.id };
    } catch {
      if (clientId && !after.length) {
        // Replay only a creation with the exact same client ID, reviewed
        // balance, account and version. Never replay a correction or closure.
        try {
          await enqueue({
            tripId: trip.id,
            clientId,
            userId,
            kind: "payment",
            body,
            createdAt: Date.now(),
          });
          await refreshPending();
          return { queued: true };
        } catch {
          /* The form stays open and retains its retry ID. */
        }
      } else if (navigator.onLine) await loadTrip();
      toast.error(t("tryPayment"));
    } finally {
      busy.current = false;
    }
  };
}
