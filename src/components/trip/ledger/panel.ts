import { createContext, useContext } from "react";
import type { Expense } from "@/lib/types";
import type { Group, Item, Ticket, bookValue } from "./model";

export const tabs = ["expenses", "splits", "receipts", "members"] as const;
export type Tab = (typeof tabs)[number];
export type Page = { tab: Tab; expense?: string; member?: string };
export function readPage(): Page {
  const q = new URLSearchParams(location.search);
  const tab = q.get("tab");
  return {
    tab: tabs.find((k) => k === tab) ?? "expenses",
    expense: q.get("expense") || undefined,
    member: q.get("member") || undefined,
  };
}
export type Pop =
  | { type: "groups" | "attach" | "activity" | "summary" | "payments" }
  | { type: "invite"; id?: string }
  | { type: "ticket"; item: Item; ticket: Ticket };
export type Session = {
  g: Group;
  me: string;
  ledger: ReturnType<typeof bookValue>;
  owner: boolean;
  page: Page;
  go: (patch: Partial<Page>, replace?: boolean) => void;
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
