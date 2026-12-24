import type { Trip, Expense, Balance, Settlement } from "./types";

// The same cent arithmetic is used in Go, the split preview and the
// browser queue. Historical rows already contain their converted amount.
/** Cents in, cents out. Already priced and rounded by the authoring path. */
export const toCents = (amount: number) => Math.round(amount * 100);
export const toAmount = (cents: number) => cents / 100;

// Integer weights with a common decimal scale. Number.toString and
// strconv.FormatFloat(..., -1, ...) describe the same stored decimal.
function decimal(value: number): [bigint, number] {
  const [mantissa, exponent] = String(value).split("e");
  const [whole, fraction = ""] = mantissa.split(".");
  return [BigInt(whole + fraction), fraction.length - Number(exponent || 0)];
}
const pow10 = (n: number) => 10n ** BigInt(n);

// Multiply by the destination quote and divide by the source quote before
// rounding once. Work with the original cents and the actual decimal rates.
export function convertCents(cents: number, from: number, to: number): number | null {
  if (!Number.isSafeInteger(cents) || cents < 0 ||
      ![from, to].every((v) => Number.isFinite(v) && v > 0)) return null;
  const [a, f] = decimal(from), [b, t] = decimal(to);
  const numerator = BigInt(cents) * b * pow10(Math.max(0, f - t));
  const denominator = a * pow10(Math.max(0, t - f));
  const rounded = Number((numerator * 2n + denominator) / (2n * denominator));
  return Number.isSafeInteger(rounded) ? rounded : null;
}

// Largest remainders first. New uncommitted ratios (e.g. displayed percentages)
// use selection order. Expense entries must also honour earlier settlements.
export function divideCents(totalCents: number, weights: [string, number][], order: "input" | "ledger" = "input"): Record<string, number> {
  const result: Record<string, number> = {};
  if (!Number.isSafeInteger(totalCents) || weights.length === 0 ||
      weights.some(([, w]) => !Number.isFinite(w) || w <= 0)) return result;

  if (weights.every(([, w]) => w === weights[0][1])) {
    const whole = Math.floor(totalCents / weights.length);
    for (const [id] of weights) result[id] = whole;
    for (let i = 0; i < totalCents - whole * weights.length; i++) result[weights[i][0]]++;
    return result;
  }
  const parts = weights.map(([, w]) => decimal(w));
  const scale = parts.reduce((n, [, digits]) => Math.max(n, digits), 0);
  const units = parts.map(([value, digits]) => value * pow10(scale - digits));
  const sum = units.reduce((a, b) => a + b, 0n);
  let left = BigInt(totalCents);
  // Only break mathematically exact ties with the 0.9.6 priority. Old
  // amounts are reconstructed from the stored proportions on every read.
  const originalSum = weights.reduce((s, [, w]) => s + w, 0);
  const ranked = weights.map(([id, weight], index) => {
    const n = BigInt(totalCents) * units[index];
    const remainder = ((n % sum) + sum) % sum;
    const whole = (n - remainder) / sum;
    result[id] = Number(whole);
    left -= whole;
    const raw = order === "ledger" ? (totalCents * weight) / originalSum : 0;
    const priority = Number.isFinite(raw) ? raw - Math.floor(raw) : 0;
    return { id, remainder, priority };
  });
  ranked.sort((a, b) => a.remainder > b.remainder ? -1 :
    a.remainder < b.remainder ? 1 : b.priority - a.priority);
  for (let i = 0; i < Number(left); i++) result[ranked[i].id]++;
  return result;
}

export function paymentDelta(balance: number, original?: Pick<Balance, "balance">) {
  return toAmount(toCents(balance) - toCents(original?.balance ?? 0));
}

export function expenseTotal(expenses: Pick<Expense, "amountBase">[]): number {
  return toAmount(expenses.reduce((n, e) => n + toCents(e.amountBase), 0));
}

/** The weights an expense splits by: its own if uneven, otherwise one each. */
function splitWeights(expense: Expense): [string, number][] {
  const shares = expense.splitShares;
  if (shares && Object.keys(shares).length > 0) {
    const named = expense.splitAmong.filter((id) => shares[id]);
    if (named.length > 0) return named.map((id): [string, number] => [id, shares[id]]);
  }
  return expense.splitAmong.map((id): [string, number] => [id, 1]);
}

type Ledger = Pick<Trip, "members" | "expenses" | "payments">;

// A payment changes the outstanding balance, never what someone paid for
// expenses or what their share cost. Use the same cent allocation in both views.
export function expenseTotals({ members, expenses }: Omit<Ledger, "payments">) {
  const original = calculateBalances({ members, expenses, payments: [] });
  return new Map(original.map((b) => [b.memberId, b]));
}

export function calculateBalances(trip: Ledger): Balance[] {
  const balances: Record<string, { paid: number; share: number }> = {};

  for (const member of trip.members) {
    balances[member.id] = { paid: 0, share: 0 };
  }

  for (const expense of trip.expenses) {
    const cents = toCents(expense.amountBase);
    if (balances[expense.paidBy]) {
      balances[expense.paidBy].paid += cents;
    }

    const shares = divideCents(cents, splitWeights(expense), "ledger");
    for (const [memberId, owed] of Object.entries(shares)) {
      // A split naming somebody who has since been removed keeps their cents out of
      // everyone else's share rather than silently redistributing them.
      if (balances[memberId]) balances[memberId].share += owed;
    }
  }

  // Payments: "from" settles part of their debt, "to" is owed less. In the trip's
  // currency like everything else here — a settle-up can be handed over in any currency,
  // and `amountBase` is that amount brought into the unit the balances are kept in.
  for (const payment of trip.payments || []) {
    const cents = toCents(payment.amountBase);
    if (balances[payment.from]) balances[payment.from].share -= cents;
    if (balances[payment.to]) balances[payment.to].paid -= cents;
  }

  return trip.members.map((member) => {
    const b = balances[member.id] || { paid: 0, share: 0 };
    return {
      memberId: member.id,
      totalPaid: toAmount(b.paid),
      totalShare: toAmount(b.share),
      balance: toAmount(b.paid - b.share),
    };
  });
}

/**
 * Suggested transfers that settles everyone up.
 *
 * In cents throughout, so the transfers add up to exactly what is owed. A single cent
 * still counts: it is somebody's, and the alternative is a balance nobody can clear.
 */
export function calculateSettlements(trip: Trip, balances = calculateBalances(trip)): Settlement[] {
  return transfers(balances.map(b => ({ id: b.memberId, balance: toCents(b.balance) })))
    .map(({ from, to, cents }) => ({ from, to, amount: toAmount(cents) }));
}

// The tab, correction preview and legacy views use the same ordering, down to the last cent.
export function transfers(rows: ReadonlyArray<{id: string; balance: number}>) {
  const settlements: {from:string;to:string;cents:number}[] = [];
  const creditors = rows.filter(b => b.balance > 0).map(b => ({ id: b.id, cents: b.balance }));
  const debtors = rows.filter(b => b.balance < 0).map(b => ({ id: b.id, cents: -b.balance }));

  // Biggest first: the largest debt and the largest credit cancel each other out in one
  // transfer, which is what keeps the list short.
  creditors.sort((a, b) => b.cents - a.cents || a.id.localeCompare(b.id));
  debtors.sort((a, b) => b.cents - a.cents || a.id.localeCompare(b.id));

  let i = 0;
  let j = 0;

  while (i < debtors.length && j < creditors.length) {
    const cents = Math.min(debtors[i].cents, creditors[j].cents);
    if (cents > 0) {
      settlements.push({
        from: debtors[i].id,
        to: creditors[j].id,
        cents,
      });
    }
    debtors[i].cents -= cents;
    creditors[j].cents -= cents;
    if (debtors[i].cents === 0) i++;
    if (creditors[j].cents === 0) j++;
  }

  return settlements;
}

/**
 * What each participant owes for a single expense.
 *
 * The same division `calculateBalances` performs, exposed on its own so the CSV and the
 * printable report can show the split per row without recomputing it differently and
 * ending up with columns that do not add to the total.
 */
export function expenseShares(expense: Expense): Record<string, number> {
  const cents = divideCents(toCents(expense.amountBase), splitWeights(expense), "ledger");
  return Object.fromEntries(Object.entries(cents).map(([id, c]) => [id, toAmount(c)]));
}
