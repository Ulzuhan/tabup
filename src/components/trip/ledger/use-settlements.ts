import { useRef } from "react";
import { toast } from "sonner";
import {
  enqueue,
  announce,
  writeHeaders,
  needsReview,
  mayReview,
  submitCreation,
} from "@/lib/write-queue";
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

export function useSettlementWrites(data: ReturnType<typeof useTripData>): Session["commit"] {
  const { trip, stale, loadTrip, refreshPending, pending } = data;
  const busy = useRef(false);
  const serverError = useServerError();
  const { t } = useLocale();
  return async function commit(request) {
    if (!trip || busy.current) return;
    const userId = trip.youAccount;
    const clientId = request.action === "register" ? request.value.id : undefined;
    const reviewing = clientId
      ? pending.find((w) => w.clientId === clientId && w.kind === "payment" && mayReview(w))
      : undefined;
    if (
      pending.length &&
      !reviewing &&
      request.action !== "reopen" &&
      (!clientId || pending.some(needsReview))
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
      let answer, status;
      if (clientId) {
        const result = await submitCreation(
          {
            tripId: trip.id,
            clientId,
            userId,
            kind: "payment",
            body,
            createdAt: reviewing?.createdAt ?? Date.now(),
          },
          reviewing,
        );
        if (result.queued) {
          await refreshPending();
          return { queued: true };
        }
        if (result.id) {
          await loadTrip();
          return { id: result.id };
        }
        answer = result.reply;
        status = result.status;
      } else {
        const res = await fetch(`/api/trips/${trip.id}`, {
          method: "PATCH",
          headers: writeHeaders(userId),
          body: JSON.stringify(body),
        });
        answer = await res.json().catch(() => null);
        status = res.status;
        if (res.ok && answer?.success === true) {
          announce(userId, trip.id);
          await loadTrip();
          return { id: answer.id };
        }
      }
      const text =
        answer?.code === "group_closed"
          ? t("closedHint")
          : answer?.code === "payment_limit"
            ? t("excessPayment")
            : answer?.code === "balance_outstanding" || answer?.code === "entry_changed"
              ? t("outOfDate")
              : serverError(answer, "common.somethingWrong");
      toast.error(text);
      if (status === 409 || status === 403 || status === 401 || status === 404) await loadTrip();
      return;
    } catch {
      if (navigator.onLine) await loadTrip();
      toast.error(t("tryPayment"));
    } finally {
      busy.current = false;
    }
  };
}
