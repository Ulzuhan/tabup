"use client";

import { useEffect, useState } from "react";
import { ArrowRightLeft } from "lucide-react";
import { useIntlLocale, useT } from "@/i18n/provider";
import { convertCents, toAmount, toCents } from "@/lib/balances";
import { parseMoney } from "@/lib/money-input";
import type { Expense } from "@/lib/types";
import { Money } from "@/components/money";

type RateTable = { rates: Record<string, number>; exact: boolean };
type Result = { key: string; table?: RateTable; offline?: boolean };

export function useDayRates(day: string, active: boolean) {
  const [reply, setReply] = useState<Result>();
  const [revision, setRevision] = useState(0);
  const request = active && day ? `${day}/${revision}` : "";
  const reload = () => setRevision(v => v + 1);

  // Fetch only the table for the selected day. Never send an amount,
  // participant, note or group identifier to a rates provider.
  useEffect(() => {
    if (!request) return;
    const controller = new AbortController();
    const online = () => setRevision(v => v + 1);
    window.addEventListener("online", online);
    void (async () => {
      try {
        const res = await fetch(`/api/rates?day=${encodeURIComponent(day)}`, {
          signal: controller.signal, cache: "no-store",
        });
        const table: RateTable | undefined = res.ok ? await res.json() : undefined;
        const offline = !navigator.onLine || res.headers.get("X-TabUp-Offline") === "1";
        if (!controller.signal.aborted) setReply({
          key: request, table: table && offline ? { ...table, exact: false } : table, offline,
        });
      } catch {
        if (!controller.signal.aborted) setReply({ key: request, offline: true });
      }
    })();
    return () => {
      controller.abort();
      window.removeEventListener("online", online);
    };
  }, [request, day]);

  const result = request && reply?.key === request ? reply : undefined;
  return { request, result, reload };
}

export function useConversion(
  open: boolean,
  draft: { amount: string; currency: string; date: string },
  base: string,
  original?: Expense,
) {
  const amount = parseMoney(draft.amount);
  const locale = useIntlLocale();
  const from = draft.currency || base;
  const day = draft.date;
  const unchanged = original && original.currency === from && amount === original.amount &&
    new Date(original.date).toISOString().slice(0, 10) === day ? original : undefined;
  const foreign = from !== base;
  const { request, result, reload } = useDayRates(day, Boolean(open && foreign && !unchanged && amount > 0));
  const table = result?.table;
  const f = from === "EUR" ? 1 : table?.rates?.[from] ?? 0;
  const b = base === "EUR" ? 1 : table?.rates?.[base] ?? 0;
  const cents = !foreign ? toCents(amount) : unchanged ? toCents(unchanged.amountBase) :
    table ? convertCents(toCents(amount), f, b) : null;
  const baseAmount = cents !== null && cents > 0 ? toAmount(cents) : undefined;
  const waiting = !!request && !result;
  const offline = !!result?.offline && !table;
  const invalid = !!draft.amount && !(amount > 0);
  const ready = amount > 0 && !!day && !waiting && (baseAmount !== undefined || offline);
  return {
    amount, from, base, invalid, foreign, ready, baseAmount, waiting, offline, reload,
    placeholder: (0).toLocaleString(locale, { minimumFractionDigits: 2 }),
    expectedBase: foreign && !unchanged ? baseAmount : undefined,
    tooSmall: cents === 0 && amount > 0,
    exact: unchanged ? unchanged.rateAvailable : table?.exact && day <= new Date().toISOString().slice(0,10),
    saved: !!unchanged,
    rate: unchanged ? (unchanged.exchangeRate ? 1 / unchanged.exchangeRate : undefined) : b / f,
  };
}

export function Conversion({ quote, id }: { quote: ReturnType<typeof useConversion>; id: string }) {
  const t = useT();
  const locale = useIntlLocale();
  const { baseAmount, amount, base, from, rate, exact, saved } = quote;
  const label = quote.invalid ? t("ledger.invalid") :
    quote.waiting ? t("common.loading") : quote.offline ? t("ledger.awaiting") :
    quote.tooSmall ? t("errors.conversion_too_small") :
    !baseAmount && amount > 0 ? t("errors.rate_unavailable", {from, to: base}) : null;
  if (label) return <div role="status" id={id}
    className={`text-xs ${quote.waiting ? "text-muted-foreground" : "text-warning"}`}>
    {label} {!quote.invalid && !quote.waiting && !quote.tooSmall &&
      <button type="button" className="underline" onClick={quote.reload}>{t("ledger.retry")}</button>}
  </div>;
  if (!quote.foreign || !baseAmount) return null;
  return <div className="tb-ledger-quote" role="status" id={id}>
    <ArrowRightLeft className="size-4 shrink-0" aria-hidden/>
    <div>
      {rate && Number.isFinite(rate) ?
        <span>1 {from} = {new Intl.NumberFormat(locale, {maximumSignificantDigits: 7}).format(rate)} {base}</span> : null}
      {(saved || !exact) && <small>{saved ? t("ledger.saved") : t("ledger.approx")}</small>}
    </div>
    <strong><Money amount={baseAmount} currency={base}/></strong>
  </div>;
}
