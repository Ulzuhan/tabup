"use client";

import { useEffect, useState } from "react";
import { toast } from "sonner";
import { ArrowDown, Copy, Loader2 } from "lucide-react";
import { CURRENCIES } from "@/lib/types";
import type { Balance, Member, Settlement } from "@/lib/types";
import { MemberAvatar } from "@/components/member-avatar";
import { toAmount, toCents } from "@/lib/balances";
import { Conversion, useConversion } from "./conversion";
import { currencySymbol, Money, useAmountFormatter } from "@/components/money";
import { useT } from "@/i18n/provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

export interface PaymentDraft {
  from: string;
  to: string;
  amount: string;
  /** What was actually handed over. Usually the trip's, but a transfer is a transfer. */
  currency: string;
  note: string;
  date: string;
}

/** Records that one member actually paid another back. */
export function SettleDialog({
  open,
  onOpenChange,
  tripId,
  members,
  balances,
  settlements,
  currency,
  draft,
  setDraft,
  busy,
  onSubmit,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  tripId: string;
  members: Member[];
  balances: Balance[];
  settlements: Settlement[];
  currency: string;
  draft: PaymentDraft;
  setDraft: (patch: Partial<PaymentDraft>) => void;
  busy: boolean;
  onSubmit: (expectedBase?: number) => Promise<boolean>;
}) {
  const t = useT();
  /**
   * Cómo cobra quien va a recibir el dinero.
   *
   * Hasta aquí la aplicación decía «debes 23 a Ana» y ahí soltaba a la gente: el número
   * correcto y ninguna forma de dárselos. Se pide al elegir a quién se paga —una ruta
   * aparte, por persona— porque es justo el momento en que hace falta y el único en que
   * ese dato tiene por qué salir de sus ajustes.
   */
  // Se guarda de quién es, no solo el dato: mientras llega la respuesta de la persona
  // nueva seguiría en pantalla la forma de cobrar de la anterior, y eso en una pantalla
  // de pagar dinero es exactamente el fallo que no se puede permitir.
  const [cobro, setCobro] = useState<{ memberId: string; payTo: string | null } | null>(null);
  useEffect(() => {
    if (!open || !draft.to) return;
    const destino = draft.to;
    let cancelado = false;
    fetch(`/api/trips/${tripId}/pay-to?member=${encodeURIComponent(destino)}`)
      .then((r) => (r.ok ? r.json() : { payTo: null }))
      .then((d) => !cancelado && setCobro({ memberId: destino, payTo: d.payTo ?? null }))
      .catch(() => !cancelado && setCobro({ memberId: destino, payTo: null }));
    return () => {
      cancelado = true;
    };
  }, [open, draft.to, tripId]);

  const payTo = cobro?.memberId === draft.to ? cobro.payTo : null;

  const sameMember = draft.from === draft.to;
  const quote = useConversion(open, draft, currency);
  const fmt = useAmountFormatter(currency);
  const suggestion = settlements.find(s => s.from === draft.from && s.to === draft.to);
  const suggested = toCents(suggestion?.amount ?? 0);
  const applied = toCents(quote.baseAmount ?? 0);
  const remaining = suggested - applied;
  const before = (id: string) => toCents(balances.find(b => b.memberId === id)?.balance ?? 0);
  const afterFrom = toAmount(before(draft.from) + applied);
  const afterTo = toAmount(before(draft.to) - applied);
  const over = applied > 0 && (suggestion ? remaining < 0 : afterFrom > 0 || afterTo < 0);
  const [reviewed, setReviewed] = useState("");
  const reviewKey = [draft.from, draft.to, draft.amount, draft.currency, draft.date,
    suggested, applied, afterFrom, afterTo].join("/");
  const valid = draft.from && draft.to && !sameMember && quote.ready && (!over || reviewed === reviewKey);
  const fill = (cents: number) => setDraft({ amount: toAmount(cents).toFixed(2), currency });


  const nameOf = (id: string) => members.find((m) => m.id === id)?.name ?? "";

  /**
   * Every member in both lists.
   *
   * They used to exclude whoever was picked in the other field, which sounds tidy and
   * makes the form unusable: with two people the "from" list held a single name, so
   * swapping who paid whom was impossible.
   */
  const memberOptions = members.map((m) => (
    <SelectItem key={m.id} value={m.id}>
      <span className="flex items-center gap-2">
        <MemberAvatar emoji={m.emoji} size="sm" />
        {m.name}
      </span>
    </SelectItem>
  ));

  /** Picking the person already in the other field swaps them, rather than refusing. */
  const setFrom = (id: string) =>
    setDraft(id === draft.to ? { from: id, to: draft.from } : { from: id });
  const setTo = (id: string) =>
    setDraft(id === draft.from ? { to: id, from: draft.to } : { to: id });

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="tb-ledger-settle sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("settle.title")}</DialogTitle>
          <DialogDescription>
            {t("settle.subtitle", { currency })}
          </DialogDescription>
        </DialogHeader>

        <form
          id="settle-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (valid && !busy) void onSubmit(quote.expectedBase).then(ok => { if (!ok) quote.reload(); });
          }}
          className="space-y-4"
        >
          <div className="tb-ledger-parties">
            <div className="min-w-0 space-y-2">
              <Label htmlFor="from">{t("settle.from")}</Label>
              <Select value={draft.from} onValueChange={(v) => setFrom(String(v))}>
                <SelectTrigger id="from" className="h-11 w-full">
                  {/* SelectValue renders the raw value, which here is a member id.
                      Without this the field showed a hex string until it was opened. */}
                  <SelectValue placeholder={t("settle.whoPaid")}>
                    {(value) => nameOf(String(value ?? ""))}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>{memberOptions}</SelectContent>
              </Select>
            </div>

            <div className="flex justify-center py-0.5">
              <ArrowDown className="size-4 text-muted-foreground" />
            </div>

            <div className="min-w-0 space-y-2">
              <Label htmlFor="to">{t("settle.to")}</Label>
              <Select value={draft.to} onValueChange={(v) => setTo(String(v))}>
                <SelectTrigger id="to" className="h-11 w-full">
                  <SelectValue placeholder={t("settle.whoReceived")}>
                    {(value) => nameOf(String(value ?? ""))}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>{memberOptions}</SelectContent>
              </Select>
            </div>
          </div>

          {payTo && !sameMember && (
            <div className="rounded-xl border border-border bg-secondary/40 px-3 py-2.5">
              <p className="text-xs text-muted-foreground">
                {t("settle.payTo", { name: nameOf(draft.to) })}
              </p>
              <div className="mt-1 flex items-center gap-2">
                <p className="min-w-0 flex-1 break-all text-sm font-medium">{payTo}</p>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="shrink-0"
                  onClick={() => {
                    navigator.clipboard?.writeText(payTo);
                    toast.success(t("common.copied"));
                  }}
                >
                  <Copy className="size-3.5" />
                  {t("common.copy")}
                </Button>
              </div>
            </div>
          )}

          <div className="space-y-2">
            <Label htmlFor="settle-amount">{t("settle.amount")}</Label>
            {/* With its own currency, because a peso debt is often cleared by a euro
                transfer — and pretending otherwise means somebody converts by hand and
                the trip records a figure nobody actually paid. */}
            <div className="flex gap-2">
              <div className="tb-pay-field">
                <span aria-hidden className="text-sm text-muted-foreground">
                  {currencySymbol(draft.currency || currency)}
                </span>
                <Input
                  id="settle-amount"
                  type="text"
                  inputMode="decimal"
                  autoComplete="off"
                  aria-invalid={quote.invalid || quote.tooSmall}
                  aria-describedby="payment-conversion"
                  value={draft.amount}
                  onChange={(e) => setDraft({ amount: e.target.value })}
                  placeholder={quote.placeholder}
                  className="tabular h-11 text-base"
                />
              </div>
              <Select
                value={draft.currency || currency}
                onValueChange={(v) => setDraft({ currency: String(v) })}
              >
                <SelectTrigger aria-label={t("createTrip.currency")} className="h-11 w-28">
                  <SelectValue>
                    {(value) => {
                      const c = CURRENCIES.find((x) => x.code === value);
                      return c ? `${c.symbol} ${c.code}` : String(value ?? "");
                    }}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {CURRENCIES.map((c) => (
                    <SelectItem key={c.code} value={c.code}>
                      {c.symbol} {c.code}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <Conversion quote={quote} id="payment-conversion"/>
          </div>

          {!sameMember && (suggestion || applied > 0) && (
            <section className="tb-ledger-payment-preview">
              {suggestion && <div className="tb-ledger-actions">
                <span>{t("ledger.suggested")} <b>{fmt(suggestion.amount)}</b></span>
                <div>
                  {suggested > 1 && <button type="button" onClick={() => fill(Math.ceil(suggested / 2))}>
                    {t("ledger.half")}
                  </button>}
                  <button type="button" onClick={() => fill(suggested)}>{t("ledger.full")}</button>
                </div>
              </div>}
              <div role="status" aria-live="polite" aria-atomic="true">
                {applied > 0 && suggestion && <div className="tb-ledger-remaining" data-over={over}>
                  <span>{over ? t("ledger.over") : t("ledger.remaining")}</span>
                  <strong>{fmt(toAmount(Math.abs(remaining)))}</strong>
                </div>}
                {applied > 0 && <>
                  <p>{t("ledger.after")}</p>
                  <div className="tb-ledger-after">
                    <span>{nameOf(draft.from)} <Money signed amount={afterFrom} currency={currency}/></span>
                    <span>{nameOf(draft.to)} <Money signed amount={afterTo} currency={currency}/></span>
                  </div>
                </>}
              </div>
              {over && <label className="tb-ledger-over">
                <input type="checkbox" checked={reviewed === reviewKey}
                  onChange={e => setReviewed(e.target.checked ? reviewKey : "")}/>
                <span>{t("ledger.confirm")}</span>
              </label>}
            </section>
          )}

          <div className="space-y-2">
            <Label htmlFor="settle-date">{t("expense.date")}</Label>
            <Input
              id="settle-date"
              type="date"
              value={draft.date}
              onChange={(e) => setDraft({ date: e.target.value })}
              className="h-11"
            />
          </div>

          <div className="space-y-2">
            <Label htmlFor="note">
              {t("settle.note")} <span className="font-normal text-muted-foreground">({t("settle.optional")})</span>
            </Label>
            <Input
              id="note"
              maxLength={200}
              value={draft.note}
              onChange={(e) => setDraft({ note: e.target.value })}
              placeholder={t("settle.notePlaceholder")}
              className="h-11"
            />
          </div>
        </form>

        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="settle-form" disabled={!valid || busy}>
            {busy ? <Loader2 className="size-4 animate-spin" /> : t("settle.record")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
