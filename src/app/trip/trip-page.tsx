"use client";

import { useMemo, useEffect, useState } from "react";
import { useSession } from "@/app/session";
import { useRouter } from "@/app/navigation";
import Link from "@/components/link";
import { toast } from "sonner";
import { Loader2, TriangleAlert } from "lucide-react";
import type { Expense } from "@/lib/types";
import { ShareDialog } from "@/components/trip/share-dialog";
import { ClaimPrompt } from "@/components/trip/claim-prompt";
import { ActivityFeed } from "@/components/trip/activity-feed";
import { CommentsDialog } from "@/components/trip/comments-dialog";
import { ManageDialog } from "@/components/trip/manage-dialog";
import { SpendingPace } from "@/components/trip/spending-pace";
import { TripHeader, GroupSelect } from "@/components/trip/trip-header";
import {
  BalancesCard,
  CategoryBreakdown,
  PendingBanner,
  TripTotal,
} from "@/components/trip/overview";
import { asGroup, bookValue, CurrencyContext } from "@/components/trip/ledger/model";
import { readPage, Panel, type Pop, type Page, type Session } from "@/components/trip/ledger/panel";
import { Expenses, Splits, clear } from "@/components/trip/ledger/expenses";
import { Viewer, Receipts, ChooseExpense } from "@/components/trip/ledger/receipts";
import { Invitations } from "@/components/trip/ledger/invitations";
import { useLocale } from "@/components/trip/ledger/ui";
import "@/components/trip/ledger/style.css";
import { PaymentHistory, SettlementList } from "@/components/trip/settle-up";
import { useTripData } from "@/components/trip/use-trip-data";
import { OfflineBanner } from "@/components/offline";
import { newClientId, writeHeaders } from "@/lib/write-queue";
import { useEntryEditor } from "@/components/trip/use-entry-editor";
import { stuckCount } from "@/lib/use-pending";
import { useServerError, useT } from "@/i18n/provider";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Separator } from "@/components/ui/separator";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

/**
 * One trip.
 *
 * This page owns the state and the writes — loading, the drafts, what a button press
 * sends, and what happens when it cannot be sent — and hands the drawing to the
 * components under components/trip. It used to draw all of it as well, which came to
 * some twelve hundred lines and twenty-two hooks in a single function, and every one of
 * the hook-order bugs this app has had came out of that.
 */

export default function TripPage({ id }: { id: string }) {
  const t = useT();
  const serverError = useServerError();
  const router = useRouter();

  const { t: word } = useLocale();
  const [filters, setFilters] = useState(clear);
  const [page, setPage] = useState(readPage);
  const [overlay, pop] = useState<Pop | null>(null);
  const [confirm, setConfirm] = useState<{
    type: "expense" | "payment" | "trip";
    id: string;
    version?: number;
  } | null>(null);

  function go(patch: Partial<Page>, replace = false) {
    const next = { ...page, ...patch };
    const url = new URL(location.href);
    for (const k of ["tab", "expense", "member"] as const) {
      const v = next[k];
      if (v) url.searchParams.set(k, v);
      else url.searchParams.delete(k);
    }
    history[replace ? "replaceState" : "pushState"]({}, "", url);
    setPage(next);
    pop(null);
    if (next.tab !== page.tab || matchMedia("(max-width:820px)").matches) window.scrollTo(0, 0);
  }
  useEffect(() => {
    const back = () => {
      setPage(readPage());
      pop(null);
    };
    window.addEventListener("popstate", back);
    return () => window.removeEventListener("popstate", back);
  }, []);

  const { user } = useSession();
  const data = useTripData(id, user?.id);
  const {
    trip,
    error,
    stale,
    view,
    categoryBreakdown,
    breakdownTotal,
    pending,
    loadTrip,
    flushPending,
  } = data;
  const panel = useMemo(() => {
    if (!trip) return null;
    const g = asGroup(trip, view);
    return { g, ledger: bookValue(g) };
  }, [trip, view]);
  const requestRemoval = (e: Expense) =>
    setConfirm({ type: "expense", id: e.id, version: trip?.version });
  const {
    dialogs,
    expenseOpen,
    startExpense,
    openSettle,
    openEditExpense,
    duplicateExpense,
    toReview,
    reviewPending,
  } = useEntryEditor(id, data, undefined, {
    remove: (e) => runDelete({ type: "expense", id: e.id, version: trip?.version }),
    saved: (expense) => {
      setFilters(clear);
      go({ tab: "expenses", expense, member: undefined }, true);
    },
  });
  const [shareOpen, setShareOpen] = useState(false);
  const [manageOpen, setManageOpen] = useState(false);
  /** The expense whose comments are open, if any. */
  const [commenting, setCommenting] = useState<Expense | null>(null);

  const [deleting, setDeleting] = useState(false);

  async function runDelete(target = confirm): Promise<boolean> {
    if (!target || deleting) return false;
    const confirm = target;
    setDeleting(true);
    try {
      if (confirm.type === "trip") {
        const res = await fetch(`/api/trips/${id}`, { method: "DELETE" });
        if (res.ok) {
          router.push("/");
          return true;
        }
        toast.error(t("trip.deleteTrip"));
      } else {
        // Captured before the request: once it is gone from the server there is nothing
        // left to rebuild it from.
        const removed =
          confirm.type === "expense" ? trip?.expenses.find((e) => e.id === confirm.id) : undefined;
        const endpoint = confirm.type === "expense" ? "expense" : "payment";
        const key = confirm.type === "expense" ? "expenseId" : "paymentId";
        const res = await fetch(`/api/trips/${id}/${endpoint}`, {
          method: "DELETE",
          headers: writeHeaders(trip?.youAccount),
          body: JSON.stringify({ [key]: confirm.id, expectedVersion: confirm.version }),
        });
        if (!res.ok) {
          toast.error(serverError(await res.json().catch(() => null), "common.somethingWrong"));
          if (res.status === 409) await loadTrip();
        } else {
          await loadTrip();

          // Deleting is the one destructive action people take by accident, and a
          // confirmation dialog does not help when the mistake is picking the wrong
          // row. Re-sending the same expense is enough to put it back.
          if (confirm.type === "expense" && removed && !removed.comments && !removed.receipt) {
            toast.success(t("expense.deleted"), {
              action: {
                label: t("expense.undo"),
                onClick: async () => {
                  const restored = await fetch(`/api/trips/${id}/expense`, {
                    method: "POST",
                    headers: writeHeaders(trip?.youAccount),
                    body: JSON.stringify({
                      description: removed.description,
                      expectedBase: removed.amountBase,
                      amount: removed.amount,
                      currency: removed.currency,
                      paidBy: removed.paidBy,
                      splitAmong: removed.splitAmong,
                      splitShares: removed.splitShares,
                      splitMode: removed.splitMode,
                      category: removed.category,
                      note: removed.note,
                      date: removed.date,
                      clientId: newClientId(),
                    }),
                  }).catch(() => null);
                  await loadTrip();
                  if (restored?.ok) toast.success(t("expense.restored"));
                  else toast.error(t("expense.saveFailed"));
                },
              },
            });
          } else {
            toast.success(confirm.type === "expense" ? t("expense.deleted") : t("settle.deleted"));
          }
          return true;
        }
      }
    } catch {
      toast.error(t("common.serverUnreachable"));
    } finally {
      setDeleting(false);
      setConfirm(null);
    }
    return false;
  }

  if (error) {
    return (
      <div className="flex flex-1 items-center justify-center px-4">
        <div className="text-center">
          <div className="mx-auto mb-4 flex size-12 items-center justify-center rounded-2xl bg-secondary">
            <TriangleAlert className="size-6 text-muted-foreground" />
          </div>
          <h1 className="text-lg font-medium">{t("trip.notFound")}</h1>
          <p className="mt-1.5 max-w-xs text-sm text-muted-foreground">{t("trip.notFoundHint")}</p>
          <Button
            variant="outline"
            className="mt-6"
            render={<Link href="/">{t("trip.goHome")}</Link>}
          />
        </div>
      </div>
    );
  }

  if (!trip || !panel) return <TripSkeleton />;
  if (expenseOpen) return dialogs;

  // Everyone in a trip adds expenses; what is not everyone's is changing a figure
  // somebody else entered, and that is decided per row rather than per person.
  const owner = trip.access === "owner";
  const memberById = (mid: string) => trip.members.find((m) => m.id === mid);
  const session: Session = {
    ...panel,
    me: trip.you ?? "",
    owner,
    page,
    go,
    pop,
    edit: (x, focus) => {
      pop(null);
      if (x) openEditExpense(x.raw, focus);
      else startExpense({ focus });
    },
    inspect: (x) => {
      setFilters(clear);
      go({ tab: "expenses", expense: x.id, member: undefined });
    },
    canEdit: (x) => !x.pending && x.raw.mine !== false,
    comment: setCommenting,
    duplicate: duplicateExpense,
    remove: requestRemoval,
  };
  const more =
    overlay?.type === "activity" || overlay?.type === "summary" || overlay?.type === "payments"
      ? overlay.type
      : null;
  return (
    <div className="tu-book-page">
      <main>
        <div className="book-banners">
          {pending.length === 0 && <OfflineBanner stale={stale} />}
          <PendingBanner
            count={pending.length}
            awaitingRate={view?.awaitingRate ?? false}
            reviewMessage={
              toReview
                ? serverError({ code: toReview.lastError }, "common.somethingWrong")
                : undefined
            }
            onReview={reviewPending}
            stuck={stuckCount(pending)}
            onFlush={() => flushPending()}
          />

          {/* Asked once, near the top, because until it is answered every figure below is a
          list of other people's names rather than what you owe. */}
          {trip.you === null && (
            <ClaimPrompt tripId={id} candidates={trip.unclaimed} onClaimed={loadTrip} />
          )}
        </div>
        <CurrencyContext.Provider value={trip.currency}>
          <Panel.Provider value={session}>
            <div className="tu-trip-ledger">
              <div className="workspace" data-active={page.tab}>
                <TripHeader
                  onManage={() => setManageOpen(true)}
                  onShare={() => setShareOpen(true)}
                  onDelete={() => setConfirm({ type: "trip", id })}
                />
                {page.tab === "expenses" ? (
                  <Expenses filters={filters} setFilters={setFilters} />
                ) : page.tab === "splits" ? (
                  <Splits />
                ) : page.tab === "receipts" ? (
                  <Receipts />
                ) : null}
                {(page.tab === "members" || overlay?.type === "invite") && (
                  <Invitations
                    account={trip.youAccount}
                    version={trip.version}
                    invite={overlay?.type === "invite" ? overlay : undefined}
                    refresh={loadTrip}
                    onManage={() => setManageOpen(true)}
                    onShare={() => setShareOpen(true)}
                  />
                )}
                {overlay?.type === "groups" && <GroupSelect account={trip.youAccount} />}
                {overlay?.type === "attach" && <ChooseExpense />}
                {overlay?.type === "ticket" && (
                  <Viewer item={overlay.item} ticket={overlay.ticket} close={() => pop(null)} />
                )}
              </div>
            </div>
          </Panel.Provider>
        </CurrencyContext.Provider>
        <Dialog
          open={!!more}
          onOpenChange={(v) => {
            if (!v) pop(null);
          }}
        >
          <DialogContent className="tu-book-info sm:max-w-2xl">
            <DialogHeader>
              <DialogTitle>
                {more === "payments"
                  ? word("payments")
                  : more === "summary"
                    ? word("stats")
                    : t("trip.activity")}
              </DialogTitle>
            </DialogHeader>
            {more === "payments" && (
              <>
                <div className="tu-suggestions">
                  <h2>{t("demo.suggestions")}</h2>
                  <SettlementList
                    settlements={view?.settlements ?? []}
                    awaitingRate={view?.awaitingRate}
                    members={trip.members}
                    currency={trip.currency}
                    onRecordPayment={(s) => {
                      pop(null);
                      openSettle(s);
                    }}
                  />
                </div>

                <h3>{t("trip.history")}</h3>
                <PaymentHistory
                  payments={view?.payments ?? trip.payments}
                  members={trip.members}
                  currency={trip.currency}
                  onDelete={(paymentId) => {
                    pop(null);
                    setConfirm({ type: "payment", id: paymentId });
                  }}
                />
              </>
            )}
            {more === "summary" && (
              <div className="tu-breakdown">
                <TripTotal
                  total={view?.totalExpenses ?? trip.totalExpenses}
                  currency={trip.currency}
                  expenseCount={view?.expenses.length ?? 0}
                  awaitingRate={view?.awaitingRate}
                  memberCount={trip.members.length}
                  // From the merged view, so an expense typed with no signal moves it straight
                  // away. Null until they have said which participant they are.
                  yourBalance={
                    trip.you
                      ? ((view?.balances ?? []).find((b) => b.memberId === trip.you)?.balance ?? 0)
                      : null
                  }
                />

                {!(view?.pricedExpenses.length || view?.payments.length) && (
                  <p>{t("trip.noExpensesHint")}</p>
                )}
                {!!(view?.pricedExpenses.length || view?.payments.length) && (
                  <BalancesCard
                    balances={view?.balances ?? []}
                    expenses={view?.pricedExpenses ?? []}
                    members={trip.members}
                    currency={trip.currency}
                  />
                )}

                <SpendingPace
                  expenses={view?.pricedExpenses ?? []}
                  currency={trip.currency}
                  budget={trip.budget}
                  startedAt={trip.createdAt}
                />

                <CategoryBreakdown
                  breakdown={categoryBreakdown}
                  total={breakdownTotal}
                  currency={trip.currency}
                />
              </div>
            )}
            {more === "activity" && <ActivityFeed key={trip.version} tripId={id} />}
          </DialogContent>
        </Dialog>

        <ShareDialog
          open={shareOpen}
          onOpenChange={setShareOpen}
          url={location.origin + location.pathname}
          tripId={id}
          tripName={trip.name}
          canInvite={owner}
          summary={{
            currency: trip.currency,
            total: view?.totalExpenses ?? trip.totalExpenses,
            expenseCount: view?.expenses.length ?? 0,
            balances: (view?.balances ?? []).map((b) => ({
              name: memberById(b.memberId)?.name ?? "",
              emoji: memberById(b.memberId)?.emoji ?? "",
              balance: b.balance,
            })),
            settlements: (view?.settlements ?? []).map((s) => ({
              fromName: memberById(s.from)?.name ?? "",
              toName: memberById(s.to)?.name ?? "",
              amount: s.amount,
            })),
          }}
        />

        <CommentsDialog
          open={commenting !== null}
          onOpenChange={(open) => !open && setCommenting(null)}
          tripId={id}
          expense={commenting}
          onChanged={loadTrip}
        />

        {dialogs}

        <ManageDialog
          open={manageOpen}
          onOpenChange={setManageOpen}
          tripId={id}
          tripName={trip.name}
          tripBudget={trip.budget}
          currency={trip.currency}
          members={trip.members}
          access={trip.access}
          you={trip.you}
          onChanged={loadTrip}
        />

        <Dialog open={Boolean(confirm)} onOpenChange={(open) => !open && setConfirm(null)}>
          <DialogContent className="sm:max-w-sm">
            <DialogHeader>
              <DialogTitle>
                {confirm?.type === "trip"
                  ? t("confirm.deleteTrip")
                  : confirm?.type === "expense"
                    ? t("confirm.deleteExpense")
                    : t("confirm.deletePayment")}
              </DialogTitle>
              <DialogDescription>
                {confirm?.type === "trip"
                  ? t("confirm.deleteTripHint")
                  : confirm?.type === "expense"
                    ? word("deleteHint")
                    : t("confirm.deleteHint")}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" onClick={() => setConfirm(null)}>
                {t("common.cancel")}
              </Button>
              <Button variant="destructive" onClick={() => void runDelete()} disabled={deleting}>
                {deleting ? <Loader2 className="size-4 animate-spin" /> : t("common.delete")}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </main>
    </div>
  );
}

function TripSkeleton() {
  return (
    <div className="kc-workspace tb-trip-page mx-auto w-full max-w-6xl px-4 pt-5 pb-20">
      <div className="mb-6 flex items-center gap-3">
        <Skeleton className="size-9 rounded-lg" />
        <div className="flex-1 space-y-2">
          <Skeleton className="h-6 w-40" />
          <Skeleton className="h-4 w-24" />
        </div>
      </div>
      <Skeleton className="mb-4 h-[104px] w-full rounded-xl" />
      <Skeleton className="mb-4 h-32 w-full rounded-xl" />
      <Separator className="my-4" />
      <div className="space-y-1.5">
        <Skeleton className="h-[62px] w-full rounded-xl" />
        <Skeleton className="h-[62px] w-full rounded-xl" />
        <Skeleton className="h-[62px] w-full rounded-xl" />
      </div>
    </div>
  );
}
