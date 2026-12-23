import { divideCents, toAmount, toCents } from "./balances";

// Grouping separators would make "1,000" ambiguous. Both decimal keyboards
// work, but partial strings, exponents and hidden fractions of a cent do not.
export function parseMoney(raw: string): number {
  const text = raw.trim();
  if (!/^(?:\d+(?:[.,]\d{1,2})?|[.,]\d{1,2})$/.test(text)) return NaN;
  const value = Number(text.replace(",", "."));
  return value <= 1e9 ? value : NaN;
}

type Split = {
  splitAmong: string[];
  splitMode: "equal" | "amount" | "percent";
  splitValues: Record<string, string>;
  savedWeights?: Record<string, number>;
};

export function splitWeights(draft: Split): [string, number][] {
  return draft.splitAmong.map((id) => [
    id, draft.splitMode === "equal" ? 1 :
      draft.savedWeights?.[id] ?? parseMoney(draft.splitValues[id] ?? ""),
  ]);
}

export function splitInfo(draft: Split, total: number) {
  const selected = splitWeights(draft);
  const equal = draft.splitMode === "equal";
  const target = draft.splitMode === "amount" ? toCents(total) : 10000;
  const invalid = selected.some(([, w]) => !Number.isFinite(w));
  // Store new input as whole cents or hundredths of a percent. The
  // proportions are unchanged, including when read by an older client.
  // Preserve original weights verbatim on a note-only edit.
  const positive = selected.filter(([, w]) => w > 0).map(([id, w]): [string, number] =>
    [id, equal || draft.savedWeights ? w : toCents(w)]);
  const sum = selected.reduce((n, [, w]) => n + (Number.isFinite(w) ? toCents(w) : 0), 0);
  const balanced = positive.length > 0 && !invalid &&
    (equal || !!draft.savedWeights || sum === target);
  // Stored weights may be in any units. Percentages are for display only
  // until the person edits the split. Zero shares are left out on save.
  const portions = balanced ? divideCents(toCents(total), positive, "ledger") : {};
  return {
    positive, invalid, balanced, portions,
    sum: toAmount(draft.savedWeights ? target : sum),
    off: toAmount(draft.savedWeights ? 0 : sum - target),
  };
}

export function splitValues(ids: string[], weights: [string, number][], target: number) {
  const cents = divideCents(target, weights.filter(([, w]) => w > 0));
  return Object.fromEntries(ids.map(id => [id, String(toAmount(cents[id] ?? 0))]));
}

export function savedPercent(ids: string[], shares?: Record<string, number>) {
  return shares ? splitValues(ids, ids.map(id => [id, shares[id] ?? 1]), 10000) : {};
}
