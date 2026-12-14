import { useState } from "react";
import { ArrowRight, ArrowRightLeft, CheckCheck, Coins, CloudOff, RotateCcw, Split, BedDouble, Utensils, TramFront, MapPin } from "lucide-react";
import { calculateBalances, calculateSettlements } from "@/lib/balances";
import type { Trip } from "@/lib/types";
import type { Locale } from "@/i18n/config";
import { MESSAGES } from "@/i18n/messages";
import { useIntlLocale, usePlural } from "@/i18n/provider";
import { LandingSession } from "./landing-session";

const people = ["Alex", "Bea", "Cris"];
const example: Trip = {
  id: "lisbon", name: "Lisboa", createdAt: 0, kind: "trip", currency: "EUR", payments: [],
  members: people.map(name => ({ id: name, name, emoji: "" })),
  expenses: [160, 64.8, 22].map((amount, index) => ({
    id: String(index), description: "", category: ["accommodation", "food", "transport"][index],
    amount, amountBase: amount, currency: "EUR", date: 0, paidBy: people[index], splitAmong: people,
  })),
};
const transfers = calculateSettlements(example);
const balances = calculateBalances(example);
const total = example.expenses.reduce((sum, item) => sum + item.amount, 0);

function Person({ name }: { name: string }) {
  return <span className="tu-person"><b aria-hidden data-initial={name[0]}>{name[0]}</b>{name}</span>;
}

function Example({ locale }: { locale: Locale }) {
  const { landing, demo, trip } = MESSAGES[locale];
  const [split, setSplit] = useState(false);
  const [settled, setSettled] = useState(false);
  const plural = usePlural();
  const fmt = new Intl.NumberFormat(useIntlLocale(), { style: "currency", currency: "EUR" });
  const titles = [demo.lodging, demo.dinner, demo.tram];
  return <section className="tu-ticket" aria-label={landing.demoTitle}>
    <div className="tu-scene">
      <div><span className="tu-tag">{demo.badge}</span></div>
      <h2><MapPin size={17} />{landing.demoTitle}</h2>
      <strong>{fmt.format(total)}</strong>
      <p>{plural("trip.nExpenses", example.expenses.length)} · {plural("trip.nPeople", people.length)}</p>
    </div>
    <div className="tu-ledger">
      <div className="tu-heading">
        <h3>{split ? trip.expenses : landing.demoSettle}</h3>
        <button type="button" aria-controls="tu-example" aria-pressed={split} onClick={() => setSplit(!split)}>
          <ArrowRightLeft size={15} />{split ? demo.return : demo.split}
        </button>
      </div>
      <div className="tu-lines" id="tu-example" aria-live="polite">
        {split ? example.expenses.map((e, i) => {
          const Icon = [BedDouble, Utensils, TramFront][i];
          return <div className="tu-item" key={e.id}>
            <span><Icon size={16}/>{titles[i]}</span><span>{e.paidBy}</span><strong>{fmt.format(e.amount)}</strong>
          </div>;
        }) : settled ?
          <div className="tu-done"><CheckCheck size={26}/><strong>{trip.allSettled}</strong><span>{trip.allSettledHint}</span></div> :
          transfers.map(s => <div className="tu-transfer" key={s.from}>
            <Person name={s.from}/><ArrowRight size={17}/><Person name={s.to}/>
            <strong>{fmt.format(s.amount)}</strong>
          </div>)}
      </div>
      {split ? <div className="tu-shares">
        <span>{demo.share}</span>
        {balances.map(b => <span key={b.memberId}>{b.memberId} <strong>{fmt.format(b.totalShare)}</strong></span>)}
      </div> :
        <button className="tu-settle" type="button" onClick={() => setSettled(!settled)}>
          {settled ? <RotateCcw size={17}/> : <CheckCheck size={18}/>}{settled ? demo.undo : demo.simulate}
        </button>}
    </div>
  </section>;
}

export function Landing({ locale, enrollUrl, accountSessionUrl }: {
  locale: Locale; enrollUrl?: string | null; accountSessionUrl?: string | null;
}) {
  const { landing: t, session } = MESSAGES[locale];
  const features = [
    { Icon: Split, title: t.f2Title, body: t.f2Body },
    { Icon: Coins, title: t.f1Title, body: t.f1Body },
    { Icon: CloudOff, title: t.f3Title, body: t.f3Body },
  ];
  return <main className="tu-wrap tu-landing">
    <section className="tu-hero">
      <div className="tu-pitch">
        <p className="tu-kicker">KaiCorp Labs / TabUp</p>
        <h1>{t.headline}<br/><span>{t.second}</span></h1>
        <p className="tu-lead">{t.sub}</p>
        <LandingSession sessionUrl={accountSessionUrl ?? null} loginHref="/api/auth/oidc" labels={session}>
          <div className="tu-actions">
            <a className="tu-start" href="/login">{t.signIn}<ArrowRight size={18}/></a>
            {enrollUrl && <a href={enrollUrl}>{t.getStarted}</a>}
          </div>
          {enrollUrl && /^https?:/.test(enrollUrl) && <p className="tu-hint">{t.accountHint}</p>}
        </LandingSession>
      </div>
      <Example locale={locale} />
    </section>
    <section className="tu-benefits" aria-label={t.features}>
      {features.map(({ Icon, title, body }) => <div key={title}>
        <span><Icon size={19}/></span><h2>{title}</h2><p>{body}</p>
      </div>)}
    </section>
  </main>;
}
