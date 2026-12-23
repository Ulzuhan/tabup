"use client";

import { useRef, useState } from "react";
import { useRouter } from "@/app/navigation";
import Link from "@/components/link";
import { toast } from "sonner";
import { Loader2, Plus, TriangleAlert } from "lucide-react";
import type { Expense, Member, Settlement } from "@/lib/types";
import { ExpenseDialog, type ExpenseDraft } from "@/components/trip/expense-dialog";
import { SettleDialog, type PaymentDraft } from "@/components/trip/settle-dialog";
import { ShareDialog } from "@/components/trip/share-dialog";
import { ClaimPrompt } from "@/components/trip/claim-prompt";
import { ActivityFeed } from "@/components/trip/activity-feed";
import { CommentsDialog } from "@/components/trip/comments-dialog";
import { ManageDialog } from "@/components/trip/manage-dialog";
import { SpendingPace } from "@/components/trip/spending-pace";
import { TripHeader } from "@/components/trip/trip-header";
import {
  BalancesCard,
  CategoryBreakdown,
  PendingBanner,
  TripTotal,
} from "@/components/trip/overview";
import { ExpenseList } from "@/components/trip/expense-list";
import { PaymentHistory, SettlementList } from "@/components/trip/settle-up";
import { useTripData } from "@/components/trip/use-trip-data";
import {
  ExpenseFilterBar,
  NO_FILTERS,
  type ExpenseFilters,
} from "@/components/trip/expense-filter";
import { OfflineBanner } from "@/components/offline";
import { parseMoney, savedPercent, splitInfo } from "@/lib/money-input";
import { enqueue, hasReceipt, needsRateReview, newClientId, remove, writeHeaders } from "@/lib/write-queue";
import { stuckCount } from "@/lib/use-pending";
import { useServerError, useT } from "@/i18n/provider";
import { useCategoryName } from "@/components/category-icon";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Separator } from "@/components/ui/separator";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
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

const today = () => new Date().toISOString().split("T")[0];

/**
 * `you` rather than the first member in the list.
 *
 * Whoever is typing is usually whoever paid — they are the one holding the phone — and
 * defaulting to the top of the list meant the commonest case needed a correction every
 * single time. Falls back to the first member for a reader who is in nobody's split yet.
 */
const emptyExpense = (currency: string, members: Member[], you: string | null): ExpenseDraft => ({
  description: "",
  amount: "",
  currency,
  paidBy: you ?? members[0]?.id ?? "",
  splitAmong: members.map((m) => m.id),
  category: "food",
  note: "",
  splitMode: "equal",
  splitValues: {},
  date: today(),
});

export default function TripPage({ id }: { id: string }) {
  const t = useT();
  const serverError = useServerError();
  const categoryName = useCategoryName();
  const router = useRouter();

  const sending = useRef(false);
  const intent = useRef("");
  const [busy, setBusy] = useState(false);
  const [filters, setFilters] = useState<ExpenseFilters>(NO_FILTERS);

  const {
    trip,
    error,
    stale,
    seeded,
    view,
    visibleExpenses,
    categoryBreakdown,
    breakdownTotal,
    pending,
    loadTrip,
    refreshPending,
    flushPending,
  } = useTripData(id, filters);

  const [expenseOpen, setExpenseOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [expenseDraft, setExpenseDraft] = useState<ExpenseDraft>(emptyExpense("EUR", [], null));

  const [settleOpen, setSettleOpen] = useState(false);
  const [paymentDraft, setPaymentDraft] = useState<PaymentDraft>({
    from: "",
    to: "",
    amount: "",
    currency: "",
    note: "",
    date: today(),
  });

  const [shareOpen, setShareOpen] = useState(false);
  const [manageOpen, setManageOpen] = useState(false);
  const [viewingReceipt, setViewingReceipt] = useState<string | null>(null);
  /** The expense whose comments are open, if any. */
  const [commenting, setCommenting] = useState<Expense | null>(null);

  const [confirm, setConfirm] = useState<{
    type: "expense" | "payment" | "trip";
    id: string;
  } | null>(null);
  const [deleting, setDeleting] = useState(false);

  const patchExpense = (patch: Partial<ExpenseDraft>) =>
    setExpenseDraft((d) => ({
      ...d, ...patch,
      savedWeights: patch.splitAmong || patch.splitMode || patch.splitValues ? undefined : d.savedWeights,
    }));
  const patchPayment = (patch: Partial<PaymentDraft>) =>
    setPaymentDraft((d) => ({ ...d, ...patch }));

  /**
   * Open a suggestion for review, or use the last manual selection.
   *
   * Seeded on opening rather than when the trip loads: an effect that writes state the
   * moment data arrives is a render pass nobody asked for, and this is the only moment
   * the value is actually needed.
   */
  const openSettle = (suggestion?: Settlement) => {
    if (sending.current) return;
    toast.dismiss();
    intent.current = "";
    if (suggestion && trip) {
      setPaymentDraft({
        from: suggestion.from, to: suggestion.to, currency: trip.currency,
        amount: suggestion.amount.toFixed(2), note: "", date: today(),
      });
    } else if (seeded) {
      setPaymentDraft((d) => ({
        ...d,
        amount: "", note: "", date: today(),
        from: d.from || seeded.from,
        to: d.to || seeded.to,
        currency: trip?.currency || "EUR",
      }));
    }
    setSettleOpen(true);
  };

  const toReview = pending.find(needsRateReview);
  const reviewPending = () => {
    if (!toReview || !trip || sending.current) return;
    const { body: d, clientId, kind } = toReview;
    const common = {
      amount: String(d.amount), currency: String(d.currency ?? trip.currency),
      date: new Date(Number(d.date ?? toReview.createdAt)).toISOString().slice(0, 10),
      note: String(d.note ?? ""),
    };
    intent.current = clientId;
    if (kind === "payment") {
      setPaymentDraft({ ...common, from: String(d.from), to: String(d.to) });
      setSettleOpen(true);
    } else {
      const ids = (d.splitAmong as string[] | undefined) ?? trip.members.map(m => m.id);
      const weights = d.splitShares as Record<string, number> | undefined;
      setEditingId(null);
      setExpenseDraft({
        ...common, description: String(d.description), paidBy: String(d.paidBy),
        category: String(d.category ?? "other"), receipt: d.receipt as string | undefined,
        splitAmong: ids, splitMode: weights ? "percent" : "equal",
        splitValues: savedPercent(ids, weights), savedWeights: weights,
      });
      setExpenseOpen(true);
    }
  };

  const saveEntry = async (
    kind: "expense" | "payment", body: Record<string, unknown>, editing = false,
  ): Promise<boolean> => {
    if (!trip || sending.current) return false;
    sending.current = true;
    setBusy(true);
    // Keep one identity from the initial POST until the response is
    // acknowledged, even if the server committed just before a disconnect.
    const clientId = intent.current ||= newClientId();
    const userId = trip.youAccount ?? undefined;
    const reviewing = toReview?.clientId === clientId;
    let queued = false;
    try {
      if (reviewing && body.currency !== trip.currency && body.expectedBase == null) {
        toast.error(t("ledger.reviewOnline"));
        return false;
      }
      try {
        const res = await fetch(`/api/trips/${id}/${kind}`, {
          method: editing ? "PATCH" : "POST",
          headers: writeHeaders(userId),
          body: JSON.stringify({ ...body, clientId: editing ? undefined : clientId }),
        });
        const data = await res.json().catch(() => null);
        if (!res.ok && (res.status < 500 || data?.code)) {
          toast.error(serverError(data, kind === "expense" ? "expense.saveFailed" : "settle.failed"));
          return false;
        }
        if (!res.ok || !hasReceipt(data)) throw new Error("No write confirmation");
      } catch {
        // Never replay a stale edit or attribute an anonymous write to
        // whichever account happens to use this device later.
        if (editing || !userId) {
          toast.error(t("common.serverUnreachable"));
          return false;
        }
        try {
          await enqueue({ clientId, userId, tripId: id, kind, body, createdAt: Date.now() });
          queued = true;
        } catch {
          toast.error(t("ledger.notQueued"));
          return false;
        }
      }

      intent.current = "";
      if (kind === "expense") {
        setExpenseOpen(false);
        setEditingId(null);
      } else {
        setSettleOpen(false);
        setPaymentDraft(d => ({ ...d, amount: "", note: "" }));
      }
      if (queued) await refreshPending();
      else {
        await loadTrip();
        if (reviewing) await remove(clientId).catch(() => toast.error(t("common.somethingWrong")));
      }
      toast.success(queued ? t("offline.queued") : kind === "payment" ?
        t("settle.recorded") : editing ? t("expense.updated") : t("expense.added"));
      return true;
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };

  const original = editingId ? trip?.expenses.find(e => e.id === editingId) : undefined;

  const submitExpense = async (expectedBase?: number) => {
    const d = expenseDraft;
    const amount = parseMoney(d.amount);
    const { balanced, positive } = splitInfo(d, amount);
    if (!balanced || !(amount > 0)) return false;
    const sameDay = original && new Date(original.date).toISOString().slice(0, 10) === d.date;
    return saveEntry("expense", {
      expenseId: editingId ?? undefined,
      description: d.description.trim() || categoryName(d.category),
      amount, expectedBase, currency: d.currency, paidBy: d.paidBy,
      category: d.category, note: d.note.trim() || (editingId ? "" : undefined),
      receipt: d.receipt ?? (original?.receipt ? null : undefined),
      splitAmong: positive.map(([mid]) => mid),
      splitShares: d.splitMode === "equal" ? (editingId ? {} : undefined) : Object.fromEntries(positive),
      date: sameDay ? original.date : new Date(d.date).getTime(),
    }, !!editingId);
  };

  const submitPayment = (expectedBase?: number) => saveEntry("payment", {
    from: paymentDraft.from,
    to: paymentDraft.to,
    amount: parseMoney(paymentDraft.amount),
    currency: paymentDraft.currency || trip?.currency,
    note: paymentDraft.note.trim() || undefined,
    date: new Date(paymentDraft.date).getTime(),
    expectedBase,
  });

  const runDelete = async () => {
    if (!confirm) return;
    setDeleting(true);
    try {
      if (confirm.type === "trip") {
        const res = await fetch(`/api/trips/${id}`, { method: "DELETE" });
        if (res.ok) {
          router.push("/");
          return;
        }
        toast.error(t("trip.deleteTrip"));
      } else {
        // Captured before the request: once it is gone from the server there is nothing
        // left to rebuild it from.
        const removed =
          confirm.type === "expense"
            ? trip?.expenses.find((e) => e.id === confirm.id)
            : undefined;
        const endpoint = confirm.type === "expense" ? "expense" : "payment";
        const key = confirm.type === "expense" ? "expenseId" : "paymentId";
        const res = await fetch(`/api/trips/${id}/${endpoint}`, {
          method: "DELETE",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ [key]: confirm.id }),
        });
        if (!res.ok) {
          toast.error(t("common.somethingWrong"));
        } else {
          await loadTrip();

          // Deleting is the one destructive action people take by accident, and a
          // confirmation dialog does not help when the mistake is picking the wrong
          // row. Re-sending the same expense is enough to put it back.
          if (confirm.type === "expense" && removed) {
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
        }
      }
    } catch {
      toast.error(t("common.serverUnreachable"));
    } finally {
      setDeleting(false);
      setConfirm(null);
    }
  };

  const openNewExpense = () => {
    if (!trip) return;
    setEditingId(null);
    setExpenseDraft(emptyExpense(trip.currency, trip.members, trip.you));
    toast.dismiss();
    intent.current = "";
    setExpenseOpen(true);
  };

  /**
   * Opens a copy of an expense, dated today and not yet saved.
   *
   * "Another coffee" is the single most repeated action on a trip, and retyping the
   * same four fields for it is the kind of friction that makes people stop bothering.
   */
  const duplicateExpense = (expense: Expense) => {
    setEditingId(null);
    setExpenseDraft({
      description: expense.description,
      amount: String(expense.amount),
      currency: expense.currency,
      paidBy: expense.paidBy,
      splitAmong: [...expense.splitAmong],
      category: expense.category,
      note: expense.note ?? "",
      receipt: expense.receipt,
      splitMode: expense.splitShares ? "percent" : "equal",
      splitValues: savedPercent(expense.splitAmong, expense.splitShares),
      savedWeights: expense.splitShares,
      date: today(),
    });
    toast.dismiss();
    intent.current = "";
    setExpenseOpen(true);
    toast.info(t("expense.duplicated"));
  };

  const openEditExpense = (expense: Expense) => {
    setEditingId(expense.id);
    setExpenseDraft({
      description: expense.description,
      amount: String(expense.amount),
      currency: expense.currency,
      paidBy: expense.paidBy,
      splitAmong: [...expense.splitAmong],
      category: expense.category,
      note: expense.note ?? "",
      receipt: expense.receipt,
      splitMode: expense.splitShares ? "percent" : "equal",
      // Stored shares are proportions on an arbitrary scale, so they are normalised to
      // percentages — the one reading that is always right, whatever scale was used.
      splitValues: savedPercent(expense.splitAmong, expense.splitShares),
      savedWeights: expense.splitShares,
      date: new Date(expense.date).toISOString().split("T")[0],
    });
    toast.dismiss();
    intent.current = "";
    setExpenseOpen(true);
  };

  if (error) {
    return (
      <div className="flex flex-1 items-center justify-center px-4">
        <div className="text-center">
          <div className="mx-auto mb-4 flex size-12 items-center justify-center rounded-2xl bg-secondary">
            <TriangleAlert className="size-6 text-muted-foreground" />
          </div>
          <h1 className="text-lg font-medium">{t("trip.notFound")}</h1>
          <p className="mt-1.5 max-w-xs text-sm text-muted-foreground">
            {t("trip.notFoundHint")}
          </p>
          <Button variant="outline" className="mt-6" render={<Link href="/">{t("trip.goHome")}</Link>} />
        </div>
      </div>
    );
  }

  if (!trip) return <TripSkeleton />;

  // Everyone in a trip adds expenses; what is not everyone's is changing a figure
  // somebody else entered, and that is decided per row rather than per person.
  const owner = trip.access === "owner";
  const memberById = (mid: string) => trip.members.find((m) => m.id === mid);
  return (
    <div className="kc-workspace tb-trip-page mx-auto flex w-full max-w-6xl flex-1 flex-col px-4 pt-5 pb-20">
      <main className="flex flex-1 flex-col">
      <TripHeader
        tripId={id}
        name={trip.name}
        members={trip.members}
        access={trip.access}
        onManage={() => setManageOpen(true)}
        onShare={() => setShareOpen(true)}
        onDelete={() => setConfirm({ type: "trip", id })}
      />

      {pending.length === 0 && <OfflineBanner stale={stale} />}
      <PendingBanner
        count={pending.length}
        awaitingRate={view?.awaitingRate ?? false}
        reviewMessage={toReview ? serverError({ code: toReview.lastError }, "common.somethingWrong") : undefined}
        onReview={reviewPending}
        stuck={stuckCount(pending)}
        onFlush={() => flushPending()}
      />

      {/* Asked once, near the top, because until it is answered every figure below is a
          list of other people's names rather than what you owe. */}
      {trip.you === null && (
        <ClaimPrompt tripId={id} candidates={trip.unclaimed} onClaimed={loadTrip} />
      )}

      <section className="tb-finance-grid">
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
            ? (view?.balances ?? []).find((b) => b.memberId === trip.you)?.balance ?? 0
            : null
        }
      />

        <div className="tu-suggestions">
          <h2>{t("demo.suggestions")}</h2>
          <SettlementList
            settlements={view?.settlements ?? []}
            awaitingRate={view?.awaitingRate}
            members={trip.members}
            currency={trip.currency}
            onRecordPayment={openSettle}
          />
        </div>
      </section>
      <Tabs defaultValue="expenses" className="tb-activity-panel">
        <TabsList className="tb-activity-tabs w-full">
          <TabsTrigger value="expenses" className="flex-1">
            {t("trip.expenses")}
          </TabsTrigger>
          <TabsTrigger value="split" className="flex-1">
            {t("demo.split")}
          </TabsTrigger>
          <TabsTrigger value="history" className="flex-1">
            {t("trip.history")}
          </TabsTrigger>
          <TabsTrigger value="activity" className="flex-1">
            {t("trip.activity")}
          </TabsTrigger>
        </TabsList>

        <TabsContent value="expenses" className="mt-4 space-y-3">
          <Button className="tu-add h-11" onClick={openNewExpense}>
            <Plus className="size-4" />
            {t("trip.addExpense")}
          </Button>

          {/* The bar only earns its space once there is enough to sift through. */}
          {(view?.expenses.length ?? trip.expenses.length) > 5 && (
            <ExpenseFilterBar
              members={trip.members}
              filters={filters}
              onChange={setFilters}
              shown={visibleExpenses.length}
              total={view?.expenses.length ?? trip.expenses.length}
            />
          )}

          <ExpenseList
            tripId={id}
            expenses={visibleExpenses}
            members={trip.members}
            currency={trip.currency}
            totalCount={view?.expenses.length ?? trip.expenses.length}
            onEdit={openEditExpense}
            onDuplicate={duplicateExpense}
            onComment={setCommenting}
            onDelete={(expenseId) => setConfirm({ type: "expense", id: expenseId })}
            onViewReceipt={setViewingReceipt}
          />
        </TabsContent>

        <TabsContent value="split" className="tu-breakdown">
          {!(view?.pricedExpenses.length || view?.payments.length) && <p>{t("trip.noExpensesHint")}</p>}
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
        </TabsContent>

        <TabsContent value="history" className="mt-4">
          <PaymentHistory
            payments={view?.payments ?? trip.payments}
            members={trip.members}
            currency={trip.currency}
            onDelete={(paymentId) => setConfirm({ type: "payment", id: paymentId })}
          />
        </TabsContent>

        <TabsContent value="activity" className="mt-4">
          {/* Keyed on the trip's version so it refetches after anything is written,
              rather than showing a feed that stops at whatever was true on arrival. */}
          <ActivityFeed key={trip.version} tripId={id} />
        </TabsContent>
      </Tabs>

      <ShareDialog
        open={shareOpen}
        onOpenChange={setShareOpen}
        url={typeof window === "undefined" ? "" : window.location.href}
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

      <ExpenseDialog
        key={expenseOpen ? "edit-open" : "edit-closed"}
        open={expenseOpen}
        base={trip.currency}
        original={original}
        onOpenChange={open => { if (!sending.current) setExpenseOpen(open); }}
        editing={Boolean(editingId)}
        members={trip.members}
        draft={expenseDraft}
        setDraft={patchExpense}
        busy={busy}
        onSubmit={submitExpense}
        tripId={id}
      />

      <SettleDialog
        key={settleOpen ? "pay-open" : "pay-closed"}
        balances={view?.balances ?? []}
        settlements={view?.settlements ?? []}
        tripId={id}
        open={settleOpen}
        onOpenChange={open => { if (!sending.current) setSettleOpen(open); }}
        members={trip.members}
        currency={trip.currency}
        draft={paymentDraft}
        setDraft={patchPayment}
        busy={busy}
        onSubmit={submitPayment}
      />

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

      <Dialog open={Boolean(viewingReceipt)} onOpenChange={(o) => !o && setViewingReceipt(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{t("expense.receipt")}</DialogTitle>
          </DialogHeader>
          {viewingReceipt && (
            <img
              src={`/api/trips/${id}/receipt?file=${encodeURIComponent(viewingReceipt)}`}
              alt={t("expense.receipt")}
              className="max-h-[70vh] w-full rounded-lg object-contain"
            />
          )}
        </DialogContent>
      </Dialog>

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
              {confirm?.type === "trip" ? t("confirm.deleteTripHint") : t("confirm.deleteHint")}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setConfirm(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="destructive" onClick={runDelete} disabled={deleting}>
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
