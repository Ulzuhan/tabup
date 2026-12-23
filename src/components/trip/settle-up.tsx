"use client";

import { ArrowRight, CheckCircle2, Clock3, Trash2, Wallet } from "lucide-react";
import type { Member, Payment, Settlement } from "@/lib/types";
import { MemberAvatar } from "@/components/member-avatar";
import { Money } from "@/components/money";
import { useT, useIntlLocale } from "@/i18n/provider";
import { Button } from "@/components/ui/button";
import { EmptyPanel } from "./empty-panel";

/** Suggestions open an editable draft. Only the dialog can record a payment. */
export function SettlementList({ settlements, members, currency, awaitingRate, onRecordPayment }: {
  settlements: Settlement[];
  awaitingRate?: boolean;
  members: Member[];
  currency: string;
  onRecordPayment: (suggestion?: Settlement) => void;
}) {
  const t = useT();
  const member = (id: string) => members.find(m => m.id === id);
  return <>
    {settlements.length ? <ul>
      {settlements.map(s => <li key={s.from + "-" + s.to}>
        <button type="button" onClick={() => onRecordPayment(s)}>
          <span className="sr-only">{t("trip.recordPayment")}</span>
          <span><MemberAvatar emoji={member(s.from)?.emoji} name={member(s.from)?.name} size="sm"/>
            <span className="truncate">{member(s.from)?.name}</span></span>
          <ArrowRight size={15}/>
          <span><MemberAvatar emoji={member(s.to)?.emoji} name={member(s.to)?.name} size="sm"/>
            <span className="truncate">{member(s.to)?.name}</span></span>
          <Money className="text-primary" amount={s.amount} currency={currency}/>
        </button>
      </li>)}
    </ul> : awaitingRate ?
      <div className="flex items-center gap-2 py-3 text-sm text-warning"><Clock3 size={18}/>{t("ledger.unpriced")}</div>
      : <div className="tu-all-paid"><CheckCircle2 size={20}/>{t("trip.allSettledHint")}</div>}
    <Button variant="outline" onClick={() => onRecordPayment()}>
      <Wallet className="size-4"/>{t("trip.recordPayment")}
    </Button>
  </>;
}

export function PaymentHistory({
  payments,
  members,
  currency,
  onDelete,
}: {
  payments: Payment[];
  members: Member[];
  currency: string;
  onDelete: (paymentId: string) => void;
}) {
  const t = useT();
  const intlLocale = useIntlLocale();
  const memberById = (id: string) => members.find((m) => m.id === id);

  if (payments.length === 0) {
    return (
      <EmptyPanel
        icon={<Wallet className="size-5 text-muted-foreground" />}
        title={t("trip.noPayments")}
        hint={t("trip.noPaymentsHint")}
      />
    );
  }

  return (
    <ul className="space-y-1.5">
      {[...payments]
        .sort((a, b) => b.date - a.date)
        .map((payment) => {
          const from = memberById(payment.from);
          const to = memberById(payment.to);
          return (
            <li
              key={payment.id}
              className="group flex items-center gap-2.5 rounded-xl border border-border bg-card p-3"
            >
              <MemberAvatar emoji={from?.emoji} name={from?.name} size="sm" />
              <ArrowRight className="size-3.5 shrink-0 text-muted-foreground" />
              <MemberAvatar emoji={to?.emoji} name={to?.name} size="sm" />

              <div className="min-w-0 flex-1">
                <p className="truncate text-sm">
                  {t("trip.paidTo", { from: from?.name ?? "", to: to?.name ?? "" })}
                </p>
                <p className="truncate text-xs text-muted-foreground">
                  {new Date(payment.date).toLocaleDateString(intlLocale)}
                  {payment.note && ` · ${payment.note}`}
                </p>
              </div>

              {/* What was handed over, in the currency it was handed over in — and what
                  that came to in the trip's, when they differ. Labelling a euro transfer
                  with a peso symbol was the bug this replaces. */}
              <div className="shrink-0 text-right">
                <Money
                  amount={payment.amount}
                  currency={payment.currency ?? currency}
                  className="text-sm font-medium"
                />
                {payment.currency && payment.currency !== currency && !payment.awaitingRate && (
                  <p className="text-xs text-muted-foreground">
                    ≈ <Money amount={payment.amountBase} currency={currency} />
                  </p>
                )}
                {(payment.pending || payment.rateAvailable === false && payment.currency !== currency) &&
                  <p className="text-xs text-warning">{payment.pending ? t("ledger.pending") : t("ledger.approx")}</p>}
              </div>

              {/* Undoing a settle-up is rewriting what somebody says they were paid, so
                  it stays with whoever recorded it — and with the owner. */}
              {payment.mine && (
                <Button
                  variant="ghost"
                  size="icon"
                  className="size-8 shrink-0 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100 hover:text-destructive max-sm:opacity-100"
                  onClick={() => onDelete(payment.id)}
                  aria-label={t("common.delete")}
                >
                  <Trash2 className="size-3.5" />
                </Button>
              )}
            </li>
          );
        })}
    </ul>
  );
}
