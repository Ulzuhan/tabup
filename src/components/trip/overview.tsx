"use client";

import { CloudOff } from "lucide-react";
import { useOnline } from "@/components/offline";
import { expenseTotals, paymentDelta } from "@/lib/balances";
import type { Balance, Member, Expense } from "@/lib/types";
import { cn } from "@/lib/utils";
import { CategoryIcon, categoryTint, useCategoryName } from "@/components/category-icon";
import { MemberAvatar } from "@/components/member-avatar";
import { Money, useAmountFormatter } from "@/components/money";
import { useT, usePlural } from "@/i18n/provider";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";

/**
 * The band above the tabs: what the trip has cost, who is up and who is down, and where
 * the money went.
 *
 * All of it reads from the merged view — the server's data with any queued offline
 * writes folded in — so an expense added without a connection moves these figures
 * immediately rather than waiting for a sync to make it real.
 */

/**
 * Writes still sitting in the local queue.
 *
 * Two states, not one. "Waiting for a connection" and "tried several times and is not
 * going through" look identical from the outside and mean completely different things —
 * the first resolves itself on the walk back down, the second wants somebody to look at
 * it. The count of attempts was recorded from the first day and shown nowhere.
 */
export function PendingBanner({
  count,
  awaitingRate,
  reviewMessage,
  onReview,
  stuck,
  onFlush,
}: {
  count: number;
  awaitingRate: boolean;
  reviewMessage?: string;
  onReview: () => void;
  stuck: number;
  onFlush: () => void;
}) {
  const t = useT();
  const online = useOnline();
  if (count === 0) return null;

  return (
    <div
      role="status"
      className="mb-4 flex items-center gap-2.5 rounded-xl border border-warning/25 bg-warning/10 px-4 py-2.5 text-sm text-warning"
    >
      <CloudOff className="size-4 shrink-0" />
      <div className="min-w-0 flex-1">
        <p className="font-medium">
          {!online && <>{t("ledger.offline")} · </>}
          {count === 1 ? t("offline.pendingOne") : t("offline.pendingMany", { count })}
        </p>
        <p className="text-xs opacity-80">
          {reviewMessage || (awaitingRate ? t("ledger.awaiting") :
            stuck > 0 ? t("offline.pendingStuck") : t("offline.pendingHint"))}
        </p>
      </div>
      {online && <Button
        size="sm"
        variant="ghost"
        className="shrink-0 text-warning hover:text-warning"
        onClick={reviewMessage ? onReview : onFlush}
      >
        {reviewMessage ? t("ledger.review") : t("offline.sendNow")}
      </Button>}
    </div>
  );
}

/**
 * The band above the tabs.
 *
 * The big number is *your* balance, not the trip's total. Nobody opens an app about
 * shared expenses to find out what a holiday cost in aggregate; they open it to find out
 * whether they owe money or are owed it. The total is still here, one line down, because
 * it is worth knowing — just not worth the largest type on the screen.
 *
 * Falls back to the total when the reader is in nobody's split, which is the one case
 * where there is no personal answer to give.
 */
export function TripTotal({
  total,
  currency,
  expenseCount,
  awaitingRate,
  memberCount,
  yourBalance,
}: {
  total: number;
  currency: string;
  expenseCount: number;
  awaitingRate?: boolean;
  memberCount: number;
  /** Null while the reader has not said which participant they are. */
  yourBalance: number | null;
}) {
  const t = useT();
  const plural = usePlural();

  // Below a cent it is not a debt, it is a rounding artefact, and calling it one sends
  // somebody chasing a transfer that cannot be made.
  const settled = yourBalance !== null && Math.abs(yourBalance) < 0.01;
  const personal = yourBalance !== null && !settled;

  return (
    <Card className="tb-total-card edge-light mb-4">
      <CardContent className="py-1">
        <p className="text-xs tracking-wider text-muted-foreground uppercase">
          {personal
            ? yourBalance > 0
              ? t("trip.youAreOwed")
              : t("trip.youOwe")
            : settled
              ? awaitingRate ? t("ledger.unpriced") : t("trip.youAreSettled")
              : t("trip.totalSpent")}
        </p>
        <p
          className={cn(
            "mt-1.5 text-4xl font-semibold tracking-tight",
            personal && (yourBalance > 0 ? "text-success" : "text-destructive")
          )}
        >
          {awaitingRate && settled ? "—" : <Money amount={personal ? Math.abs(yourBalance) : settled ? 0 : total} currency={currency} />}
        </p>
        {expenseCount > 0 && (
          <p className="tabular mt-1 text-sm text-muted-foreground">
            {yourBalance !== null && (!awaitingRate || total > 0) && (
              <>
                {awaitingRate ? t("ledger.priced") : t("trip.totalSpent")} <Money amount={total} currency={currency} /> ·{" "}
              </>
            )}
            {t("trip.expenseCount", {
              expenses: plural("trip.nExpenses", expenseCount),
              people: plural("trip.nPeople", memberCount),
            })}
          </p>
        )}
      </CardContent>
    </Card>
  );
}

export function BalancesCard({ balances, expenses, members, currency }: {
  balances: Pick<Balance, "memberId" | "balance">[];
  expenses: Expense[];
  members: Member[];
  currency: string;
}) {
  const t = useT();
  if (!balances.length) return null;
  const original = expenseTotals({ members, expenses });
  const adjustments = new Map(balances.map(b => [b.memberId,
    paymentDelta(b.balance, original.get(b.memberId)),
  ]));
  const showPayments = [...adjustments.values()].some(value => value !== 0);
  return <section className="tu-breakdown-table" data-payments={showPayments}>
    <h2>{t("demo.view")}</h2>
    <div className="tu-cols" aria-hidden>
      <span>{t("demo.person")}</span><span>{t("demo.paid")}</span>
      <span>{t("demo.share")}</span>
      {showPayments && <span>{t("ledger.payments")}</span>}
      <span>{t("trip.balance")}</span>
    </div>
    {balances.map(({ memberId: id, balance }) => {
      const member = members.find(m => m.id === id);
      return <div className="tu-data" key={id}>
        <div><MemberAvatar emoji={member?.emoji} name={member?.name} size="sm"/>{member?.name}</div>
        <div><small>{t("demo.paid")}</small><Money currency={currency} amount={original.get(id)?.totalPaid ?? 0}/></div>
        <div><small>{t("demo.share")}</small><Money currency={currency} amount={original.get(id)?.totalShare ?? 0}/></div>
        {showPayments && <div><small>{t("ledger.payments")}</small>
          <Money signed currency={currency} amount={adjustments.get(id) ?? 0}/></div>}
        <div><small>{t("trip.balance")}</small><Money signed currency={currency} amount={balance}/></div>
      </div>;
    })}
    {showPayments && <p className="tb-ledger-balance-help">{t("ledger.formula")}</p>}
  </section>;
}

export function CategoryBreakdown({
  breakdown,
  total,
  currency,
}: {
  breakdown: [string, number][];
  total: number;
  currency: string;
}) {
  const fmt = useAmountFormatter(currency);
  const t = useT();
  const categoryName = useCategoryName();
  if (breakdown.length === 0) return null;

  return (
    <Card className="tb-category-card mb-4">
      <CardContent className="space-y-3">
        <h2 className="text-xs font-medium tracking-wider text-muted-foreground uppercase">
          {t("trip.byCategory")}
        </h2>
        {breakdown.map(([catId, amount]) => {
          const pct = total > 0 ? (amount / total) * 100 : 0;
          return (
            <div key={catId} className="space-y-1.5">
              <div className="flex items-center gap-2 text-sm">
                <CategoryIcon category={catId} className={cn("size-4", categoryTint(catId))} />
                <span className="min-w-0 flex-1 truncate">{categoryName(catId)}</span>
                <span className="tabular text-muted-foreground">{pct.toFixed(0)}%</span>
                <span className="tabular w-20 text-right">
                  {fmt(amount)}
                </span>
              </div>
              <div className="h-1.5 overflow-hidden rounded-full bg-secondary">
                <div
                  className={cn(
                    "h-full rounded-full bg-current transition-all",
                    categoryTint(catId)
                  )}
                  style={{ width: `${pct}%` }}
                />
              </div>
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}
