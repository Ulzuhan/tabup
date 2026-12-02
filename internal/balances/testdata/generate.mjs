// Regenerates golden.json from src/lib/balances.ts, the browser's and the Node
// server's copy of the maths. The Go port (internal/balances) is tested
// against the file this writes, and a TS test can read the same cases.
//
//   node internal/balances/testdata/generate.mjs
//
// Needs a Node that strips TypeScript types (22.18+, 24).
import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { calculateBalances, calculateSettlements, expenseShares } from "../../../src/lib/balances.ts";

const m = (...ids) => ids.map((id) => ({ id, name: id, emoji: "" }));
const e = (amountBase, paidBy, splitAmong, splitShares) => ({
  amountBase,
  paidBy,
  splitAmong,
  ...(splitShares ? { splitShares } : {}),
});
const p = (from, to, amountBase) => ({ from, to, amountBase });

const cases = [
  ["ten between three", m("a", "b", "c"), [e(10, "a", ["a", "b", "c"])], []],
  ["uneven three to one", m("a", "b"), [e(100, "a", ["a", "b"], { a: 3, b: 1 })], []],
  ["fractional weights", m("a", "b", "c"), [e(77.77, "b", ["a", "b", "c"], { a: 0.5, b: 1.5, c: 2 })], []],
  ["a zero weight is not a weight", m("a", "b", "c"), [e(50, "a", ["a", "b", "c"], { a: 0, b: 2, c: 1 })], []],
  ["all weights zero splits evenly", m("a", "b"), [e(9.99, "a", ["a", "b"], { a: 0, b: 0 })], []],
  ["weights for nobody in the split", m("a", "b"), [e(10, "a", ["a", "b"], { z: 4 })], []],
  ["a removed member keeps their cents out", m("a", "b"), [e(30, "a", ["a", "b", "gone"])], []],
  ["the payer may be outside the split", m("a", "b", "c"), [e(45.5, "a", ["b", "c"])], []],
  ["a payer nobody knows", m("a", "b"), [e(20, "ghost", ["a", "b"])], []],
  [
    "payments move the balance",
    m("a", "b", "c"),
    [e(90, "a", ["a", "b", "c"]), e(15.01, "b", ["a", "b", "c"])],
    [p("c", "a", 30), p("b", "a", 10.5)],
  ],
  ["settled to zero", m("a", "b"), [e(20, "a", ["a", "b"])], [p("b", "a", 10)]],
  ["overpaid flips the debt", m("a", "b"), [e(20, "a", ["a", "b"])], [p("b", "a", 25)]],
  ["seven ways", m("a", "b", "c", "d", "e", "f", "g"), [e(100.01, "c", ["a", "b", "c", "d", "e", "f", "g"])], []],
  ["half a cent rounds up", m("a", "b"), [e(0.005, "a", ["a", "b"]), e(1.005, "b", ["a", "b"])], []],
  ["negative halves round towards +infinity", m("a", "b"), [e(1, "a", ["a", "b"])], [p("b", "a", -0.125)]],
  ["a tiny amount", m("a", "b", "c"), [e(0.01, "a", ["a", "b", "c"])], []],
  ["nothing at all", m("a", "b"), [e(0.004, "a", ["a", "b"])], []],
  ["the largest amount", m("a", "b", "c"), [e(999999999.99, "a", ["a", "b", "c"])], []],
  ["the same member twice in a split", m("a", "b"), [e(10, "a", ["a", "a", "b"])], []],
  [
    "equal credits break ties by id",
    m("d", "c", "b", "a"),
    [e(40, "d", ["a", "b", "c", "d"]), e(40, "c", ["a", "b", "c", "d"])],
    [],
  ],
  [
    "hex ids, digits before letters",
    m("f0aa0000000000000000000000000001", "0faa0000000000000000000000000002", "9baa0000000000000000000000000003"),
    [
      e(30, "f0aa0000000000000000000000000001", ["f0aa0000000000000000000000000001", "0faa0000000000000000000000000002", "9baa0000000000000000000000000003"]),
      e(30, "0faa0000000000000000000000000002", ["f0aa0000000000000000000000000001", "0faa0000000000000000000000000002", "9baa0000000000000000000000000003"]),
    ],
    [],
  ],
  [
    "a busy trip",
    m("ana", "bea", "cris", "dani"),
    [
      e(123.45, "ana", ["ana", "bea", "cris", "dani"]),
      e(67.8, "bea", ["ana", "bea"], { ana: 1, bea: 2 }),
      e(15.33, "cris", ["bea", "cris", "dani"]),
      e(200, "dani", ["ana", "bea", "cris", "dani"], { ana: 1, bea: 1, cris: 1, dani: 0.5 }),
      e(9.99, "ana", ["dani"]),
    ],
    [p("bea", "ana", 20), p("cris", "dani", 33.33)],
  ],
];

const out = cases.map(([name, members, expenses, payments]) => {
  const trip = { id: "t", name, kind: "trip", currency: "EUR", createdAt: 0, members, expenses, payments };
  return {
    name,
    trip: {
      members: members.map((x) => x.id),
      expenses,
      payments,
    },
    balances: calculateBalances(trip),
    settlements: calculateSettlements(trip),
    shares: expenses.map((x) => expenseShares(x)),
  };
});

const target = fileURLToPath(new URL("./golden.json", import.meta.url));
writeFileSync(target, JSON.stringify(out, null, 2) + "\n");
console.log(`wrote ${out.length} cases to ${target}`);
