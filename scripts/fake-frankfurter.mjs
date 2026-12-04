#!/usr/bin/env node
/**
 * A Frankfurter of our own, for CI: the two routes TabUp calls, with fixed tables.
 *
 *   node scripts/fake-frankfurter.mjs 18765 &
 *   TABUP_RATES_URL=http://127.0.0.1:18765/v1 ./scripts/run-suites.sh
 *
 * The suites assert shapes, not figures: a euro expense in a peso trip comes out as
 * plausible pesos, and the same amount on two different days converts to two different
 * figures. Against the public API that second one failed now and then: when the past
 * day's table did not arrive in time, the server fell back to today's — as it should,
 * marking it approximate — and both figures came out the same. That was a fact about
 * the network, not about TabUp. Here every past day has a table of its own, always.
 *
 * Routes: GET /v1/latest and GET /v1/YYYY-MM-DD, both with ?from=EUR. The body has the
 * shape of Frankfurter's (`amount`, `base`, `date`, `rates`); the server reads `rates`.
 */
import http from "node:http";

const PORT = Number(process.argv[2] || process.env.FAKE_FRANKFURTER_PORT || 18765);

// Euro reference rates of the order of late 2026, one per currency TabUp offers
// (internal/model/catalog.go). Only their order of magnitude matters.
const LATEST = {
  USD: 1.16, GBP: 0.87, JPY: 180.5, CNY: 8.24, KRW: 1702, MXN: 21.1, BRL: 6.31,
  THB: 37.6, PHP: 68.2, TRY: 49.3, SEK: 10.92, CHF: 0.931, CAD: 1.621, AUD: 1.764,
  NZD: 2.021, SGD: 1.503, HKD: 9.03, NOK: 11.71, DKK: 7.462, PLN: 4.231, CZK: 24.18,
  HUF: 385.4, ILS: 3.81, ISK: 147.2, INR: 103.4, IDR: 19410, MYR: 4.83, RON: 5.083,
  ZAR: 20.12,
};

const DAY_MS = 24 * 60 * 60 * 1000;
const isoDay = (ms) => new Date(ms).toISOString().slice(0, 10);

// A past day's table: today's scaled by one part in ten thousand per day back (up to
// 3000 days), so no two days share a figure and a year ago is about 3.6% away.
function table(day) {
  const today = isoDay(Date.now());
  if (day === "latest" || day >= today) return { date: today, rates: LATEST };
  const back = Math.min(3000, Math.round((Date.parse(today) - Date.parse(day)) / DAY_MS));
  const factor = 1 - back / 10_000;
  const rates = Object.fromEntries(
    Object.entries(LATEST).map(([code, rate]) => [code, Number((rate * factor).toPrecision(8))])
  );
  return { date: day, rates };
}

const ROUTE = /^\/v1\/(latest|\d{4}-\d{2}-\d{2})$/;

const server = http.createServer((req, res) => {
  const url = new URL(req.url, "http://localhost");
  const match = req.method === "GET" && ROUTE.exec(url.pathname);
  const from = url.searchParams.get("from") || "EUR";
  if (!match || from !== "EUR" || (match[1] !== "latest" && Number.isNaN(Date.parse(match[1])))) {
    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ message: "not found" }));
    return;
  }
  const { date, rates } = table(match[1]);
  res.writeHead(200, { "Content-Type": "application/json" });
  res.end(JSON.stringify({ amount: 1, base: "EUR", date, rates }));
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`fake Frankfurter on http://127.0.0.1:${PORT}/v1`);
});

for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => server.close(() => process.exit(0)));
}
