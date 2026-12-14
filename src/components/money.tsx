"use client";

import { cn } from "@/lib/utils";
import { useIntlLocale } from "@/i18n/provider";
import { CURRENCIES } from "@/lib/types";

/**
 * Amounts.
 *
 * Every figure in the app goes through here so that they all line up in columns and
 * none of them jump width as a value changes — `tabular-nums` is doing the work, and
 * it only helps if it is applied everywhere rather than remembered case by case.
 */

export function currencySymbol(code: string): string {
  return CURRENCIES.find((c) => c.code === code)?.symbol || code;
}

// TabUp records amounts in cents even when Intl defaults to whole units.
// Keep sign handling in Money for balances, including the settled threshold.
export function moneyFormatter(locale: string, currency: string) {
  return new Intl.NumberFormat(locale, {
    style: "currency", currency, minimumFractionDigits: 2, maximumFractionDigits: 2,
  }).format;
}

export function useAmountFormatter(currency: string) {
  return moneyFormatter(useIntlLocale(), currency);
}

export function Money({
  amount,
  currency,
  className,
  /** Renders +/- and colours the value, for balances. */
  signed = false,
}: {
  amount: number;
  currency: string;
  className?: string;
  signed?: boolean;
}) {
  const format = useAmountFormatter(currency);
  // Below one cent the sign is noise: it reads as a debt that cannot be settled.
  const settled = Math.abs(amount) < 0.01;
  const tone = !signed || settled ? "" : amount > 0 ? "text-success" : "text-destructive";
  const prefix = signed && !settled ? (amount > 0 ? "+" : "−") : "";

  return (
    <span className={cn("tabular", tone, className)}>
      {prefix}
      {format(Math.abs(amount))}
    </span>
  );
}
