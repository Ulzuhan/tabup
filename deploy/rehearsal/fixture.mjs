#!/usr/bin/env node
/**
 * One stage of the previous → candidate → previous return test, run inside the container
 * (`docker exec … node /fixture/fixture.mjs <stage>`) against the server it is testing.
 *
 * Synthetic accounts and money only. What it proves: a group written by the previous release
 * survives the candidate's boot migrations, and the previous release can still read and write
 * the database the candidate left behind. State between stages lives in /fixture-state, never
 * in /data, so the test cannot change what the app finds in its own directory.
 */
import { readFileSync, writeFileSync } from "fs";

const STAGE = process.argv[2];
// Overridable only to try the fixture against a local `next start`; the container uses the defaults.
const BASE = process.env.TABUP_FIXTURE_BASE || "http://127.0.0.1:3457";
const STATE = process.env.TABUP_FIXTURE_STATE || "/fixture-state/state.json";
const PASSWORD = "a long enough synthetic password";

function die(message) {
  console.error(`TABUP_PAIR_FAIL stage=${STAGE} ${message}`);
  process.exit(1);
}

function client() {
  let cookie = "";
  return async (path, options = {}) => {
    const res = await fetch(`${BASE}${path}`, {
      ...options,
      redirect: "manual",
      headers: { "Content-Type": "application/json", ...(cookie ? { cookie } : {}), ...(options.headers || {}) },
    });
    const setCookie = res.headers.get("set-cookie");
    if (setCookie) cookie = setCookie.split(";")[0];
    return { status: res.status, body: await res.json().catch(() => ({})) };
  };
}

async function ok(promise, what) {
  const res = await promise;
  if (res.status !== 200) die(`${what}: HTTP ${res.status}`);
  return res.body;
}

const cents = (n) => Math.round(n * 100);

/** What must not change across a restart into another version: counts and money, in cents. */
function summary(trip) {
  return {
    members: trip.members.length,
    expenses: trip.expenses.length,
    spent: trip.expenses.reduce((sum, e) => sum + cents(e.amount), 0),
    payments: trip.payments.length,
    paid: trip.payments.reduce((sum, p) => sum + cents(p.amount), 0),
  };
}

function same(actual, expected, what) {
  if (JSON.stringify(actual) !== JSON.stringify(expected)) {
    die(`${what}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
}

async function signIn(state) {
  const alice = client();
  const bob = client();
  await ok(alice("/api/auth/login", { method: "POST", body: JSON.stringify({ email: state.alice, password: PASSWORD }) }), "alice signs in");
  await ok(bob("/api/auth/login", { method: "POST", body: JSON.stringify({ email: state.bob, password: PASSWORD }) }), "bob signs in");
  return { alice, bob };
}

async function expense(api, tripId, description, amount, paidBy) {
  await ok(api(`/api/trips/${tripId}/expense`, {
    method: "POST",
    body: JSON.stringify({ description, amount, paidBy, category: "food" }),
  }), `expense ${description}`);
}

async function prior() {
  const tag = Math.random().toString(36).slice(2, 10);
  const state = { alice: `alice-${tag}@example.com`, bob: `bob-${tag}@example.com` };
  const alice = client();
  const bob = client();
  await ok(alice("/api/auth/register", { method: "POST", body: JSON.stringify({ email: state.alice, name: "Alice", password: PASSWORD }) }), "alice registers");
  await ok(bob("/api/auth/register", { method: "POST", body: JSON.stringify({ email: state.bob, name: "Bob", password: PASSWORD }) }), "bob registers");

  const trip = await ok(alice("/api/trips", {
    method: "POST",
    body: JSON.stringify({ name: "Return test", currency: "EUR", members: [] }),
  }), "alice creates a group");
  state.trip = trip.id;
  await ok(alice(`/api/trips/${trip.id}`, { method: "PATCH", body: JSON.stringify({ addByEmail: state.bob }) }), "alice adds bob");
  state.aliceSeat = (await ok(alice(`/api/trips/${trip.id}`), "alice reads the group")).you;
  state.bobSeat = (await ok(bob(`/api/trips/${trip.id}`), "bob reads the group")).you;
  if (!state.aliceSeat || !state.bobSeat) die("both accounts need a seat");

  await expense(alice, trip.id, "Dinner", 30, state.aliceSeat);
  await expense(bob, trip.id, "Taxi", 20.5, state.bobSeat);
  await ok(bob(`/api/trips/${trip.id}/payment`, {
    method: "POST",
    body: JSON.stringify({ from: state.bobSeat, to: state.aliceSeat, amount: 5 }),
  }), "bob pays alice back");

  state.summary = summary(await ok(alice(`/api/trips/${trip.id}`), "alice reads the totals"));
  same(state.summary, { members: 2, expenses: 2, spent: 5050, payments: 1, paid: 500 }, "what the previous release wrote");
  writeFileSync(STATE, JSON.stringify(state));
}

async function after(label, write) {
  const state = JSON.parse(readFileSync(STATE, "utf-8"));
  const { alice, bob } = await signIn(state);
  same(summary(await ok(alice(`/api/trips/${state.trip}`), "alice reads the group")), state.summary, `${label} reads what was written`);
  same(summary(await ok(bob(`/api/trips/${state.trip}`), "bob reads the group")), state.summary, `${label} shows bob the same`);
  const trips = await ok(alice("/api/trips"), "alice lists her groups");
  const list = Array.isArray(trips) ? trips : trips.trips;
  if (!Array.isArray(list) || !list.some((t) => t.id === state.trip)) die(`${label} lost the group from the list`);

  await expense(write === "alice" ? alice : bob, state.trip, `${label} write`, 10, write === "alice" ? state.aliceSeat : state.bobSeat);
  const next = summary(await ok(alice(`/api/trips/${state.trip}`), "alice reads the new totals"));
  same(next, { ...state.summary, expenses: state.summary.expenses + 1, spent: state.summary.spent + 1000 }, `${label} writes`);
  state.summary = next;
  writeFileSync(STATE, JSON.stringify(state));
}

async function healthz() {
  const res = await fetch(`${BASE}/healthz`, { redirect: "manual" });
  const body = await res.json().catch(() => ({}));
  if (res.status !== 200 || body.ok !== true) die(`/healthz: HTTP ${res.status}`);
}

const stages = {
  prior,
  candidate: async () => { await healthz(); await after("candidate", "bob"); },
  return: () => after("return", "alice"),
};
if (!stages[STAGE]) die("usage: fixture.mjs prior|candidate|return");
stages[STAGE]()
  .then(() => console.log(`TABUP_PAIR_STAGE_OK stage=${STAGE}`))
  .catch((error) => die(error?.message || String(error)));
