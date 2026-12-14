"use client";

import { useState, useEffect } from "react";
import Link from "@/components/link";
import {
  ArrowUpRight,
  ArrowDownLeft,
  ArrowRight,
  CircleCheck,
  Compass,
  Loader2,
  Plus,
  Receipt,
  Users,
  X,
} from "lucide-react";
import { CURRENCIES, EMOJIS, type TripKind } from "@/lib/types";
import { TripKindIcon, TripKindPicker, useKindName } from "@/components/trip-kind";
import { useServerError, useIntlLocale, useT, usePlural } from "@/i18n/provider";
import { Money } from "@/components/money";
import type { SessionUser } from "@/components/account-menu";
import { SectionTabs, SectionTabsSpacer } from "@/components/section-tabs";
import { MemberAvatar } from "@/components/member-avatar";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

interface TripSummary {
  id: string;
  name: string;
  kind: TripKind;
  currency: string;
  memberCount: number;
  expenseCount: number;
  createdAt: number;
  owned?: boolean;
  /** Where the reader stands, in the trip's currency. Null when they are in no split. */
  balance: number | null;
}

export function TripsView() {
  const t = useT();
  const serverError = useServerError();
  const [filter, setFilter] = useState<"all" | "open" | "settled">("all");
  const [trips, setTrips] = useState<TripSummary[]>([]);
  const [user, setUser] = useState<SessionUser | null>(null);
  const [usage, setUsage] = useState<{ trips: number; tripLimit: number | null } | null>(null);
  const [loading, setLoading] = useState(true);
  const [showCreate, setShowCreate] = useState(false);
  const [tripName, setTripName] = useState("");
  const [kind, setKind] = useState<TripKind>("trip");
  // La moneda con la que se abre el formulario. Estaba fijada a EUR aquí, y la de un
  // grupo no se puede cambiar después: quien vive en pesos creaba todos sus grupos mal
  // y no tenía arreglo. Ahora es la de su perfil, y se recoge al llegar la sesión.
  const [currency, setCurrency] = useState("EUR");
  // Empty: you are already in the trip, and everyone else can arrive by invitation.
  const [members, setMembers] = useState<string[]>([]);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState<string | null>(null);

  /** Trips the account owns or was given. There is no other source any more. */
  useEffect(() => {
    let cancelled = false;

    const load = async () => {
      const [session, owned] = await Promise.all([
        fetch("/api/auth/me").then((r) => r.json()).catch(() => ({ user: null })),
        fetch("/api/trips").then((r) => (r.ok ? r.json() : { trips: [] })).catch(() => ({ trips: [] })),
      ]);

      if (cancelled) return;

      setUser(session.user ?? null);
      if (session.user?.defaultCurrency) setCurrency(session.user.defaultCurrency);
      setUsage(session.usage ?? null);
      setTrips([...(owned.trips ?? [])].sort((a, b) => b.createdAt - a.createdAt));
      setLoading(false);
    };

    load();
    return () => {
      cancelled = true;
    };
  }, []);


  const filtered = trips.filter(({balance}) => filter === "all" || (balance !== null &&
    (filter === "open" ? Math.abs(balance) >= 0.01 : Math.abs(balance) < 0.01)));

  const addMember = () => {
    if (members.length < 10) setMembers([...members, ""]);
  };

  const removeMember = (index: number) => {
    setMembers(members.filter((_, i) => i !== index));
  };

  const updateMember = (index: number, value: string) => {
    const next = [...members];
    next[index] = value;
    setMembers(next);
  };

  const namedMembers = members.filter((m) => m.trim());
  /**
   * A name for the trip is all it takes.
   *
   * Two people used to be required, which is backwards once anyone can be invited: at
   * this moment you do not know what the second person will be called, and inventing a
   * placeholder for them is exactly the typed-in name this is moving away from. You are
   * in the trip either way — the server seats the owner — so a trip of one that grows
   * by invitation is the normal way round.
   */
  const canCreate = tripName.trim().length > 0;

  const createTrip = async () => {
    if (!canCreate) return;
    setCreating(true);
    setCreateError(null);
    try {
      const res = await fetch("/api/trips", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          name: tripName.trim(),
          kind,
          currency,
          members: namedMembers.map((m) => ({ name: m.trim() })),
        }),
      });
      const data = await res.json();

      if (!res.ok) {
        setCreateError(serverError(data, "createTrip.failed"));
        setCreating(false);
        return;
      }

      window.location.href = `/trip/${data.id}`;
    } catch {
      setCreateError(t("common.serverUnreachable"));
      setCreating(false);
    }
  };

  return (
    <div className="kc-workspace tb-home mx-auto flex w-full max-w-5xl flex-1 flex-col px-4 pt-5 pb-16 sm:pt-8">
      <SectionTabs current="trips" />

      {/* Everything that is not the header or the navigation. There was no `main` in the
          app at all, so anything navigating by landmark — which is how a screen reader
          skims a page — had nothing to jump to. A flex column, so the layout is exactly
          what it was. */}
      <main className="flex flex-1 flex-col">
        {showCreate ? (
        <CreateTripForm
          tripName={tripName}
          setTripName={setTripName}
          kind={kind}
          setKind={setKind}
          currency={currency}
          setCurrency={setCurrency}
          userName={user?.name ?? ""}
          members={members}
          addMember={addMember}
          removeMember={removeMember}
          updateMember={updateMember}
          canCreate={canCreate}
          creating={creating}
          error={createError}
          onCancel={() => {
            setShowCreate(false);
            setCreateError(null);
          }}
          onSubmit={createTrip}
        />
      ) : (
        <>
          <div className="tu-home-heading">
            <div>
              <p className="tu-kicker">{t("demo.title")}</p>
              <h1 className="tu-page-title">{t("home.yourTrips")}</h1>
            </div>
            <Button size="lg" className="tb-new-trip" onClick={() => setShowCreate(true)}>
              <Plus className="size-5" />{t("home.newTrip")}
            </Button>
          </div>
          <section className="tb-trip-section mt-8">
            {loading ? <Skeleton className="h-40 rounded-xl" /> : trips.length > 0 ? <>
              <GroupSummary trips={trips} />
              <div className="tu-filters" role="group" aria-label={t("search.filters")}>
                {(["all", "open", "settled"] as const).map(key =>
                  <button key={key} aria-pressed={filter === key} onClick={() => setFilter(key)}>
                    {t(`demo.${key}`)}
                  </button>)}
                {usage?.tripLimit != null && <span>{usage.trips}/{usage.tripLimit}</span>}
              </div>
              {filtered.length === 0 && <p role="status">{t("demo.noMatches")}</p>}
              <ul className="tb-trip-grid">
                {filtered.map(trip => <li key={trip.id}><TripRow trip={trip} /></li>)}
              </ul>
            </> : <EmptyState signedIn={Boolean(user)} />}
          </section>
          </>
        )}
      </main>

      {/* The spacer belongs to the page, not to the empty state. It reserves the height
          of the bar fixed to the bottom of a phone screen, and it was rendered only when
          there were no trips — so the moment there was a list, its last row sat under the
          bar. */}
      <SectionTabsSpacer />
    </div>
  );
}

/** Show each currency separately. Unclaimed places have no personal balance yet. */
function GroupSummary({ trips }: { trips: TripSummary[] }) {
  const t = useT();
  const totals = new Map<string, { incoming: number; outgoing: number }>();
  for (const { currency, balance } of trips) {
    if (balance === null) continue;
    const amounts = totals.get(currency) ?? { incoming: 0, outgoing: 0 };
    const cents = Math.round(balance * 100);
    if (cents > 0) amounts.incoming += cents;
    if (cents < 0) amounts.outgoing -= cents;
    totals.set(currency, amounts);
  }
  if (!totals.size) return null;
  return <dl className="tu-summary">
    {(["incoming", "outgoing"] as const).map(key => <div key={key} className={key}>
      <dt>{key === "incoming" ? <ArrowDownLeft/> : <ArrowUpRight/>}
        {key === "incoming" ? t("trip.youAreOwed") : t("trip.youOwe")}
      </dt>
      {[...totals].map(([currency,amounts]) => <dd key={currency}>
        <Money currency={currency} amount={amounts[key]/100}/>{totals.size > 1 && <small>{currency}</small>}
      </dd>)}
    </div>)}
  </dl>;
}

function TripRow({ trip }: { trip: TripSummary }) {
  const t = useT();
  const plural = usePlural();
  const kindName = useKindName();
  return (
    <Link href={`/trip/${trip.id}`} className="tb-trip-card" data-kind={trip.kind}>
      <div className="tu-card-label">
        <span className="tb-trip-icon"><TripKindIcon kind={trip.kind} className="size-5"/></span>
        {kindName(trip.kind)}
        {trip.owned === false && <Badge variant="outline">{t("home.shared")}</Badge>}
        <ArrowRight size={18} />
      </div>
      <h2>{trip.name}</h2>
      <div className="tu-counts">
        <span><Users size={15}/>{plural("trip.nPeople", trip.memberCount)}</span>
        <span><Receipt size={15}/>{plural("trip.nExpenses", trip.expenseCount)}</span>
      </div>
      <TripBalance balance={trip.balance} currency={trip.currency} />
    </Link>
  );
}

function TripBalance({ balance, currency }: { balance: number | null; currency: string }) {
  const t = useT();
  if (balance === null) return <span className="tu-row-balance">{t("claim.title")}</span>;
  if (Math.abs(balance) < 0.01)
    return <span className="tu-row-balance">{t("trip.youAreSettled")}<CircleCheck size={20}/></span>;
  return <span className="tu-row-balance">
    {balance > 0 ? t("trip.youAreOwed") : t("trip.youOwe")}
    <Money amount={Math.abs(balance)} currency={currency} className={balance > 0 ? "text-success" : "text-destructive"}/>
  </span>;
}

function EmptyState({ signedIn }: { signedIn: boolean }) {
  const t = useT();
  return (
    <div className="rounded-2xl border border-dashed border-border px-6 py-14 text-center">
      <div className="mx-auto mb-4 flex size-12 items-center justify-center rounded-2xl bg-secondary">
        <Compass className="size-6 text-muted-foreground" />
      </div>
      <p className="font-medium">{t("home.noTrips")}</p>
      <p className="mx-auto mt-1.5 max-w-[15rem] text-sm text-muted-foreground">
        {t("home.noTripsHint")}
      </p>
      {!signedIn && (
        <p className="mt-5 text-sm text-muted-foreground">
          <Link href="/login" prefetch={false} className="text-primary underline-offset-4 hover:underline">
            {t("auth.signIn")}
          </Link>{" "}
          {t("home.signInToKeep")}
        </p>
      )}
    </div>
  );
}

function CreateTripForm({
  tripName,
  setTripName,
  kind,
  setKind,
  currency,
  setCurrency,
  userName,
  members,
  addMember,
  removeMember,
  updateMember,
  canCreate,
  creating,
  error,
  onCancel,
  onSubmit,
}: {
  tripName: string;
  setTripName: (v: string) => void;
  kind: TripKind;
  setKind: (v: TripKind) => void;
  currency: string;
  setCurrency: (v: string) => void;
  /** Shown as the first participant: the owner is always in their own trip. */
  userName: string;
  members: string[];
  addMember: () => void;
  removeMember: (i: number) => void;
  updateMember: (i: number, v: string) => void;
  canCreate: boolean;
  creating: boolean;
  error: string | null;
  onCancel: () => void;
  onSubmit: () => void;
}) {
  const t = useT();
  const currencyNames = new Intl.DisplayNames(useIntlLocale(), { type: "currency" });

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit();
      }}
      className="tu-create space-y-6"
    >
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">{t("createTrip.title")}</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          {t("createTrip.subtitle")}
        </p>
      </div>

      <div className="space-y-2">
        <Label htmlFor="trip-name">{t("createTrip.name")}</Label>
        <Input
          id="trip-name"
          autoFocus
          value={tripName}
          onChange={(e) => setTripName(e.target.value)}
          placeholder={t("createTrip.namePlaceholder")}
          className="h-11"
        />
      </div>

      {/* Asked once, right after the name, because it decides what the thing is called
          everywhere else. Four choices on one row: it is a label, not a decision. */}
      <div className="space-y-2">
        <Label>{t("kind.label")}</Label>
        <TripKindPicker value={kind} onChange={setKind} />
      </div>

      <div className="space-y-2">
        <Label htmlFor="currency">{t("createTrip.currency")}</Label>
        <Select value={currency} onValueChange={(v) => setCurrency(String(v))}>
          <SelectTrigger id="currency" className="h-11 w-full">
            {/* SelectValue renders the raw value, so the symbol and name are spelled
                out here rather than being silently dropped from the trigger. */}
            <SelectValue>
              {(value) => {
                const c = CURRENCIES.find((x) => x.code === value);
                return c ? `${c.symbol}  ${c.code} — ${currencyNames.of(c.code) ?? c.name}` : String(value ?? "");
              }}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            {CURRENCIES.map((c) => (
              <SelectItem key={c.code} value={c.code}>
                <span className="tabular text-muted-foreground">{c.symbol}</span>{" "}
                <span className="font-medium">{c.code}</span>{" "}
                <span className="text-muted-foreground">— {currencyNames.of(c.code) ?? c.name}</span>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="space-y-2">
        <div className="flex items-baseline justify-between">
          <Label>{t("createTrip.people")}</Label>
          <span className="text-xs text-muted-foreground">{t("createTrip.inviteLater")}</span>
        </div>

        <div className="space-y-2">
          {/* You are in it before anyone else is added, which is what the server does
              too — and what makes a trip of one perfectly valid. */}
          <div className="flex items-center gap-2 rounded-xl bg-secondary/40 px-2 py-1.5">
            <MemberAvatar emoji={EMOJIS[0]} size="lg" />
            <span className="min-w-0 flex-1 truncate text-sm">{userName}</span>
            <span className="shrink-0 pr-1 text-xs text-muted-foreground">
              {t("manage.you")}
            </span>
          </div>

          {members.map((member, i) => (
            <div key={i} className="flex items-center gap-2">
              <MemberAvatar emoji={EMOJIS[(i + 1) % EMOJIS.length]} size="lg" />
              <Input
                value={member}
                onChange={(e) => updateMember(i, e.target.value)}
                aria-label={t("createTrip.person", { n: i + 2 })}
                placeholder={t("createTrip.person", { n: i + 2 })}
                className="h-11 flex-1"
              />
              <Button
                type="button"
                variant="ghost"
                size="icon"
                onClick={() => removeMember(i)}
                aria-label={t("createTrip.person", { n: i + 2 })}
                className="shrink-0 text-muted-foreground hover:text-destructive disabled:opacity-30"
              >
                <X className="size-4" />
              </Button>
            </div>
          ))}
        </div>

        {members.length < 10 && (
          <Button type="button" variant="ghost" size="sm" onClick={addMember} className="mt-1">
            <Plus className="size-4" />
            {t("createTrip.addMember")}
          </Button>
        )}
      </div>

      {error && (
        <p
          role="alert"
          className="rounded-xl border border-destructive/25 bg-destructive/10 px-4 py-2.5 text-sm text-destructive"
        >
          {error}
        </p>
      )}

      <div className="flex gap-3 pt-1">
        <Button type="button" variant="outline" className="h-11 flex-1" onClick={onCancel}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" className="h-11 flex-1" disabled={!canCreate || creating}>
          {creating ? <Loader2 className="size-4 animate-spin" /> : t("createTrip.create")}
        </Button>
      </div>
    </form>
  );
}
