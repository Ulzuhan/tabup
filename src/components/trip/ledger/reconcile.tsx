import { useState } from "react";
import { ArrowRight, Check, Download, GitMerge } from "lucide-react";
import { useCategoryName } from "@/components/category-icon";
import { saveCopy } from "@/components/sync/status";
import { useSyncText } from "@/components/sync/words";
import type { Expense } from "@/lib/types";
import { asItem, hNumber, memberName, type Group } from "./model";
import { draft, type Draft } from "./editor";
import { useLocale } from "./ui";
import type { TripData } from "../types";

// An amount and its split cannot be merged independently. The same
// applies to currency, date and payer when a conversion is involved.
const fields = ["concept", "amount", "category", "notes", "receipt"] as const;
type Part = (typeof fields)[number];
type Choice = "localEdit" | "theirs";
function signature(d: Draft, key: Part) {
  switch (key) {
    case "concept":
      return d.text.trim();
    case "notes":
      return d.note.trim();
    case "category":
      return d.cat;
    case "receipt":
      return d.ticket?.photo ?? d.ticket?.file;
    case "amount":
      return JSON.stringify([
        hNumber(d.amount),
        d.currency,
        d.day,
        d.who,
        d.mode,
        d.ids.map((id) => [id, d.mode === "equal" ? 1 : hNumber(d.weights[id] || "")]),
      ]);
  }
}
function select(d: Draft, key: Part): Partial<Draft> {
  switch (key) {
    case "concept":
      return { text: d.text, titleChanged: d.titleChanged };
    case "notes":
      return { note: d.note, noteChanged: d.noteChanged };
    case "category":
      return { cat: d.cat };
    case "receipt":
      return { ticket: d.ticket };
    case "amount":
      return {
        amount: d.amount,
        currency: d.currency,
        day: d.day,
        who: d.who,
        mode: d.mode,
        ids: d.ids,
        weights: d.weights,
        autoExact: d.autoExact,
      };
  }
}
export function reconcile(
  before: Draft,
  mine: Draft,
  now: Draft,
  picks: Partial<Record<Part, Choice>>,
) {
  const both: Part[] = [],
    updated: Part[] = [];
  const next = { ...now, dirty: mine.dirty };
  for (const part of fields) {
    const was = signature(before, part),
      ours = signature(mine, part),
      theirs = signature(now, part);
    if (theirs !== was) {
      updated.push(part);
      if (ours !== was && ours !== theirs) both.push(part);
    }
    if (picks[part] === "localEdit" || (theirs === was && ours !== was))
      Object.assign(next, select(mine, part));
  }
  return { next, both, updated, ready: both.every((k) => !!picks[k]) };
}

export function ExpenseConflict({
  g,
  trip,
  editing,
  mine,
  busy,
  apply,
}: {
  g: Group;
  trip: TripData;
  editing?: boolean;
  mine: Draft;
  busy: boolean;
  apply: (d: Draft, latest?: Expense) => void;
}) {
  const say = useSyncText(),
    { t, lang } = useLocale(),
    category = useCategoryName();
  const [picks, pick] = useState<Partial<Record<Part, Choice>>>({});
  const latest =
    editing && mine.original ? trip.expenses.find((e) => e.id === mine.original!.id) : undefined;
  const before = draft(g, mine.who, lang, mine.original);
  const current = latest ? draft(g, mine.who, lang, asItem(g.id, latest)) : mine;
  const { both, ready, next, updated } = reconcile(before, mine, current, picks);
  const present = (id: string) => g.people.some((p) => p.id === id);
  const missing = !present(mine.who) || mine.ids.some((id) => !present(id));
  const unavailable = editing && (!latest || latest.mine === false);
  const allow = !trip.closedAt && !unavailable;
  const split = (d: Draft) =>
    t(d.mode) +
    " · " +
    d.ids
      .map((id) => memberName(g, id) + (d.mode === "equal" ? "" : " × " + (d.weights[id] || "—")))
      .join(", ");
  function value(d: Draft, key: Part, full = false): string {
    if (key === "amount") {
      const date =
        /^\d{4}-\d{2}-\d{2}$/.test(d.day) && Number.isFinite(Date.parse(d.day))
          ? new Date(d.day).toLocaleDateString(lang, {
              day: "numeric",
              month: "short",
              year: "numeric",
              timeZone: "UTC",
            })
          : d.day;
      return [
        d.amount + " " + d.currency,
        (full || mine.day !== current.day) && date,
        (full || mine.who !== current.who) && t("payer") + " · " + memberName(g, d.who),
        (full || split(mine) !== split(current)) && split(d),
      ]
        .filter(Boolean)
        .join(" · ");
    }
    if (key === "receipt") return d.ticket ? t("receipt") : t("noReceipt");
    if (key === "category") return category(d.cat);
    return (key === "notes" ? d.note : d.text) || "—";
  }
  const reason = trip.closedAt
    ? "closed"
    : unavailable
      ? "unavailableEdit"
      : missing
        ? "selectAgain"
        : both.length
          ? "choose"
          : updated.length
            ? "combine"
            : "changeAgain";
  function merge() {
    const result = editing ? next : mine;
    apply(
      { ...result, who: present(result.who) ? result.who : "", ids: result.ids.filter(present) },
      latest,
    );
  }
  return (
    <section className="tu-sync sync-compare" data-mode="review" aria-label={say("recent")}>
      <h2>
        <GitMerge size={19} />
        {say("recent")}
      </h2>
      <p role="alert">{say(reason)}</p>
      {allow &&
        both.map((part) => (
          <fieldset key={part} disabled={busy} data-conflict={part}>
            <legend>{t(part)}</legend>
            <div>
              {(["localEdit", "theirs"] as const).map((source) => (
                <button
                  key={source}
                  type="button"
                  aria-pressed={picks[part] === source}
                  onClick={() => pick({ ...picks, [part]: source })}
                  data-choice={source}
                >
                  <strong>
                    {say(source)}
                    {picks[part] === source && <Check size={16} />}
                  </strong>
                  <span>{value(source === "localEdit" ? mine : current, part)}</span>
                </button>
              ))}
            </div>
          </fieldset>
        ))}
      {allow &&
        updated
          .filter((part) => !both.includes(part))
          .map((part) => (
            <p key={part} className="sync-new-value">
              <b>{t(part)}</b> · {value(current, part)}
            </p>
          ))}
      <div className="sync-actions">
        <button
          type="button"
          data-action="copy-edit"
          onClick={() =>
            saveCopy([
              "TabUp",
              say("localEdit"),
              ...fields.map((k) => t(k) + " · " + value(mine, k, true)),
            ])
          }
        >
          <Download />
          {say("download")}
        </button>
        {allow && (
          <button
            className="action"
            type="button"
            data-action="rebase"
            disabled={!ready || busy}
            onClick={merge}
          >
            {say(updated.length ? "combined" : "continueEdit")}
            <ArrowRight />
          </button>
        )}
      </div>
    </section>
  );
}
