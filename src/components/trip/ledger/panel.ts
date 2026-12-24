import { createContext, useContext } from "react";
import type { Expense } from "@/lib/types";
import type { Group, Item, Ticket, bookValue } from "./model";

export const tabs = ["expenses", "splits", "payments", "receipts", "members"] as const;
export type Tab = (typeof tabs)[number];
const actions = ["pay", "review", "detail", "correct", "void", "report", "math"] as const;
export type Page = {
  step?: (typeof actions)[number];
  payment?: string;
  from?: string;
  to?: string;
  tab: Tab;
  expense?: string;
  member?: string;
};
export function readPage(): Page {
  const q = new URLSearchParams(location.search);
  const tab = q.get("tab");
  return {
    tab: tabs.find((k) => k === tab) ?? "expenses",
    step: tab === "payments" ? actions.find((k) => k === q.get("step")) : undefined,
    payment: q.get("payment") || undefined,
    from: q.get("from") || undefined,
    to: q.get("to") || undefined,
    expense: q.get("expense") || undefined,
    member: q.get("member") || undefined,
  };
}
export type Pop =
  | { type: "groups" | "attach" | "activity" | "summary" }
  | { type: "invite"; id?: string }
  | { type: "ticket"; item: Item; ticket: Ticket };
export type SettlementRequest =
  | { action: "closeGroup" | "reopen" }
  | {
      action: "register" | "correct" | "void";
      value: import("./model").Recorded;
      reason: import("./settlement").Draft["reason"];
      detail: string;
    };
export type Session = {
  g: Group;
  me: string;
  ledger: ReturnType<typeof bookValue>;
  owner: boolean;
  revision: string;
  review?: import("@/lib/write-queue").PendingWrite;
  discardLocal: () => Promise<void>;
  dirty: (yes: boolean) => void;
  notify: import("./ui").Notice;
  commit: (request: SettlementRequest) => Promise<{ id?: string; queued?: boolean } | undefined>;
  page: Page;
  go: (patch: Partial<Page>, replace?: boolean, force?: boolean) => void;
  pop: (s: Pop | null) => void;
  edit: (x?: Item, focus?: "split" | "receipt") => void;
  inspect: (x: Item) => void;
  canEdit: (x: Item) => boolean;
  comment: (e: Expense) => void;
  duplicate: (e: Expense) => void;
  remove: (e: Expense) => void;
};
export const Panel = createContext<Session | null>(null);
export const usePanel = () => useContext(Panel)!;
export function ordered(items: Item[]) {
  return items
    .slice()
    .reverse()
    .sort((a, b) => b.day.localeCompare(a.day));
}
