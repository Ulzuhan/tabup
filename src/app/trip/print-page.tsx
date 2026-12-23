import { useEffect, useState } from "react";
import { calculateBalances, calculateSettlements, expenseShares, expenseTotals, expenseTotal, paymentDelta } from "@/lib/balances";
import { moneyFormatter } from "@/components/money";
import type { TripData } from "@/components/trip/types";
import { PrintButton } from "./print-button";
import { useIntlLocale, useLocale, useT } from "@/i18n/provider";
import { PRINT_MESSAGES } from "@/i18n/print";
import { NotFound } from "@/app/not-found";

/**
 * The trip as a printable report.
 *
 * There is no PDF library here on purpose: every browser can already turn a page into
 * a PDF, on desktop and on a phone, and it does a better job of typography and page
 * breaks than hand-positioned text ever would. What this needs to be is a page whose
 * print layout is deliberate — which is what the styles below are for.
 *
 * Go has already checked that the reader may see the trip (a 404 otherwise, as before);
 * the figures come from the same `GET /api/trips/[id]` the trip screen reads, and the
 * balances from the same functions the server uses.
 */
export default function PrintPage({ id }: { id: string }) {
  const t = useT();
  const locale = useLocale();
  const intl = useIntlLocale();
  const text = PRINT_MESSAGES[locale];
  const [trip, setTrip] = useState<TripData | null>(null);
  const [missing, setMissing] = useState(false);

  useEffect(() => {
    let cancelled = false;
    fetch(`/api/trips/${id}`)
      .then((res) => (res.ok ? res.json() : Promise.reject(new Error(String(res.status)))))
      .then((data: TripData) => !cancelled && setTrip(data))
      .catch(() => !cancelled && setMissing(true));
    return () => {
      cancelled = true;
    };
  }, [id]);

  if (missing) return <NotFound />;
  if (!trip) return <div className="mx-auto w-full max-w-3xl flex-1 p-8" aria-busy="true" />;

  const balances = calculateBalances(trip);
  const original = expenseTotals(trip);
  const settlements = calculateSettlements(trip, balances);
  const total = expenseTotal(trip.expenses);
  const money = moneyFormatter(intl, trip.currency);
  const day = (ms: number) => new Date(ms).toLocaleDateString(intl);
  const name = (memberId: string) =>
    trip.members.find((m) => m.id === memberId)?.name ?? memberId;

  return (
    <>
      {/*
        Light on paper regardless of the app's dark theme: printing the dark UI wastes
        an enormous amount of ink and reads badly. `print-color-adjust` keeps the few
        deliberate fills from being dropped by the browser.
      */}
      <style>{`
        @media print {
          @page { margin: 16mm; }
          .no-print, .kn, .tu-footer { display: none !important; }
          body { background: #fff !important; }
          .sheet { box-shadow: none !important; margin: 0 !important; padding: 0 !important; }
          table { break-inside: auto; }
          tr { break-inside: avoid; break-after: auto; }
          thead { display: table-header-group; }
          .print-exact { print-color-adjust: exact; -webkit-print-color-adjust: exact; }
        }
        @media screen {
          .sheet .tu-scroll { overflow-x: auto; }
          .sheet header { flex-wrap: wrap; }
          .sheet { min-width: 0; overflow-wrap: anywhere; }
        }
        .sheet { color: #16171d; background: #fff; }
        .sheet h1 { font-size: 26px; font-weight: 650; letter-spacing: -0.02em; }
        .sheet h2 {
          font-size: 12px; font-weight: 600; text-transform: uppercase;
          letter-spacing: 0.08em; color: #6b6f80; margin: 28px 0 8px;
        }
        .sheet table { width: 100%; border-collapse: collapse; font-size: 13px; }
        .sheet th {
          text-align: left; font-weight: 600; color: #6b6f80;
          border-bottom: 1px solid #d9dbe3; padding: 6px 8px;
        }
        .sheet td { padding: 6px 8px; border-bottom: 1px solid #eceef3; }
        .sheet .num { text-align: right; font-variant-numeric: tabular-nums; white-space: nowrap; }
      `}</style>

      <main className="sheet mx-auto w-full max-w-3xl p-4 sm:p-8">
        <div className="no-print mb-6 flex items-center justify-between">
          <a href={`/trip/${id}`} className="text-sm text-[#6b6f80] underline">
            ← {trip.name}
          </a>
          <PrintButton />
        </div>

        <header className="mb-6 flex items-baseline justify-between gap-4 border-b border-[#d9dbe3] pb-4">
          <div>
            <h1>{trip.name}</h1>
            <p className="mt-1 text-[13px] text-[#6b6f80]">
              {trip.members.map((m) => m.name).join(" · ")}
            </p>
          </div>
          <div className="text-right">
            <p className="num text-2xl font-semibold">{money(total)}</p>
            <p className="text-[12px] text-[#6b6f80]">
              {trip.expenses.length} · {trip.currency}
            </p>
          </div>
        </header>

        {trip.budget != null && (
          <p className="text-[13px] text-[#6b6f80]">
            {text.budget} {money(trip.budget)} · {total > trip.budget ? text.exceeded : text.remaining}{" "}
            {money(Math.abs(trip.budget - total))}
          </p>
        )}

        <h2>{text.expenses}</h2>
        <div className="tu-scroll"><table>
          <thead>
            <tr>
              <th>{text.date}</th>
              <th>{text.description}</th>
              <th>{text.paidBy}</th>
              <th className="num">{text.amount}</th>
              {trip.members.map((m) => (
                <th key={m.id} className="num">
                  {m.name}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {[...trip.expenses]
              .sort((a, b) => a.date - b.date)
              .map((e) => {
                const shares = expenseShares(e);
                return (
                  <tr key={e.id}>
                    <td className="whitespace-nowrap">{day(e.date)}</td>
                    <td>
                      {e.description}
                      {e.note && <span className="block text-[11px] text-[#6b6f80]">{e.note}</span>}
                    </td>
                    <td>{name(e.paidBy)}</td>
                    {/* Always the trip's currency, so the column adds up to the total
                        at the top and to the share columns beside it. What was actually
                        paid goes underneath when it was something else — the column used
                        to hold one or the other with only the code to tell them apart. */}
                    <td className="num">
                      {money(e.amountBase)}
                      {e.currency !== trip.currency && (
                        <span className="block text-[11px] text-[#6b6f80]">
                          {moneyFormatter(intl, e.currency)(e.amount)}
                          {e.rateAvailable === false && ` · ${t("ledger.approx")}`}
                        </span>
                      )}
                    </td>
                    {trip.members.map((m) => (
                      <td key={m.id} className="num">
                        {shares[m.id] ? money(shares[m.id]) : ""}
                      </td>
                    ))}
                  </tr>
                );
              })}
          </tbody>
        </table></div>

        {trip.payments.length > 0 && (
          <>
            <h2>{text.payments}</h2>
            <div className="tu-scroll"><table>
              <thead>
                <tr>
                  <th>{text.date}</th>
                  <th>{text.from}</th>
                  <th>{text.to}</th>
                  <th>{text.note}</th>
                  <th className="num">{text.amount}</th>
                </tr>
              </thead>
              <tbody>
                {[...trip.payments]
                  .sort((a, b) => a.date - b.date)
                  .map((p) => (
                    <tr key={p.id}>
                      <td className="whitespace-nowrap">{day(p.date)}</td>
                      <td>{name(p.from)}</td>
                      <td>{name(p.to)}</td>
                      <td>{p.note ?? ""}</td>
                      <td className="num">
                        {money(p.amountBase)}
                        {p.currency && p.currency !== trip.currency && (
                          <span className="block text-[11px] text-[#6b6f80]">
                            {moneyFormatter(intl, p.currency)(p.amount)}
                            {p.rateAvailable === false && ` · ${t("ledger.approx")}`}
                          </span>
                        )}
                      </td>
                    </tr>
                  ))}
              </tbody>
            </table></div>
          </>
        )}

        <h2>{text.balances}</h2>
        <div className="tu-scroll"><table>
          <thead>
            <tr>
              <th>{text.person}</th>
              <th className="num">{text.paid}</th>
              <th className="num">{text.share}</th>
              {trip.payments.length > 0 && <th className="num">{t("ledger.payments")}</th>}
              <th className="num">{text.balance}</th>
            </tr>
          </thead>
          <tbody>
            {balances.map((b) => (
              <tr key={b.memberId}>
                <td>{name(b.memberId)}</td>
                <td className="num">{money(original.get(b.memberId)!.totalPaid)}</td>
                <td className="num">{money(original.get(b.memberId)!.totalShare)}</td>
                {trip.payments.length > 0 && (
                  <td className="num">{money(paymentDelta(b.balance, original.get(b.memberId)))}</td>
                )}
                <td className="num font-medium">
                  {b.balance >= 0.01 ? "+" : b.balance <= -0.01 ? "−" : ""}
                  {money(Math.abs(b.balance))}
                </td>
              </tr>
            ))}
          </tbody>
        </table></div>

        {trip.payments.length > 0 && <p className="mt-2 text-[12px]">{t("ledger.formula")}</p>}

        <h2>{text.settlements}</h2>
        {settlements.length === 0 ? (
          <p className="text-[13px]">{text.settled}</p>
        ) : (
          <div className="tu-scroll"><table>
            <tbody>
              {settlements.map((s, i) => (
                <tr key={i}>
                  <td>
                    {name(s.from)} → {name(s.to)}
                  </td>
                  <td className="num font-medium">{money(s.amount)}</td>
                </tr>
              ))}
            </tbody>
          </table></div>
        )}

        <p className="mt-8 text-[11px] text-[#9a9db0]">
          TabUp · {new Date().toLocaleDateString(intl)}
        </p>
      </main>
    </>
  );
}
