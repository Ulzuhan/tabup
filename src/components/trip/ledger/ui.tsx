import { useContext, useId, useEffect, useRef, type ReactNode } from "react";
import {
  X,
  Utensils,
  TramFront,
  House,
  ShoppingBag,
  Ticket,
  HeartPulse,
  Shapes,
  ArrowUpRight,
  ArrowDownLeft,
  Check,
  ChevronDown,
  Equal,
  CalendarDays,
  ChevronRight,
} from "lucide-react";
import { cash, dateText, dictionary, locale, type Key } from "./words";
import { afterDay, type Group, type Category, memberName, type Item } from "./model";
import { useLocale as useLanguage } from "@/i18n/provider";
import { CurrencyContext } from "./model";
export function useLocale() {
  const lang = useLanguage(),
    base = useContext(CurrencyContext),
    t = dictionary(lang);
  return {
    lang,
    base,
    t,
    money: (n: number, code = base, signed = false) => cash(lang, n, code, signed),
    day: (s: string) =>
      s === afterDay() ? t("today") : s === afterDay(-1) ? t("yesterday") : dateText(lang, s),
    names: (n: number) => (n === 1 ? t("peopleOne") : t("peopleCount", { n })),
  };
}
export type Notice = (k: Key) => void;
export function Modal({
  title,
  close,
  children,
  kind = "",
  header,
  locked = false,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  kind?: string;
  header?: ReactNode;
  locked?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null),
    id = useId();
  const { t } = useLocale();
  useEffect(() => {
    const d = ref.current!;
    if (!d.open) d.showModal();
    const scroll = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      d.close();
      document.body.style.overflow = scroll;
    };
  }, []);
  return (
    <dialog
      aria-labelledby={id}
      ref={ref}
      className={"modal " + kind}
      onCancel={(e) => {
        e.preventDefault();
        if (!locked) close();
      }}
      onClick={(e) => {
        if (e.target === ref.current && !locked) {
          const r = e.currentTarget.getBoundingClientRect();
          if (
            e.clientX < r.left ||
            e.clientX > r.right ||
            e.clientY < r.top ||
            e.clientY > r.bottom
          )
            close();
        }
      }}
    >
      <div className="modal-wrap">
        <div className="modal-head">
          {header}
          <h2 id={id}>{title}</h2>
          <button className="icon-only" aria-label={t("close")} disabled={locked} onClick={close}>
            <X />
          </button>
        </div>
        {children}
      </div>
    </dialog>
  );
}
export function Prompt({
  title,
  body,
  onCancel,
  onConfirm,
  ok = "discard",
  dismiss = "cancel",
}: {
  title: Key;
  body?: string;
  onCancel: () => void;
  onConfirm: () => void;
  ok?: Key;
  dismiss?: Key;
}) {
  const { t } = useLocale();
  return (
    <Modal kind="question" title={t(title)} close={onCancel}>
      {body && (
        <div className="modal-body">
          <p className="hint">{body}</p>
        </div>
      )}
      <div className="modal-foot">
        <button className="btn outline" onClick={onCancel}>
          {t(dismiss)}
        </button>
        <button className="btn destructive" onClick={onConfirm}>
          {t(ok)}
        </button>
      </div>
    </Modal>
  );
}
const cats = {
  food: Utensils,
  transport: TramFront,
  accommodation: House,
  activity: Ticket,
  shopping: ShoppingBag,
  health: HeartPulse,
  other: Shapes,
};
export const categoryIds = Object.keys(cats) as Category[];
export function Badge({ cat }: { cat: Category }) {
  const Icon = cats[cat];
  return (
    <span className={"badge cat-" + cat} aria-hidden="true">
      <Icon />
    </span>
  );
}
export const tones = ["pink", "yellow", "mint", "blue", "peach", "lilac", "sky"] as const;
export function tone(g: Group, id: string) {
  const n = g.people.findIndex((p) => p.id === id);
  return tones[(n >= 0 ? n : 0) % tones.length];
}
export function Avatar({ g, id, size = 34 }: { g: Group; id: string; size?: number }) {
  const name = memberName(g, id);
  return (
    <span
      aria-hidden="true"
      className={"avatar " + tone(g, id)}
      style={{
        width: size,
        height: size,
        fontSize: Math.max(11, Math.round(size * 0.39)),
      }}
    >
      {Array.from(name.trim())[0]?.toUpperCase()}
    </span>
  );
}
export function Stack({
  g,
  ids = g.people.map((m) => m.id),
  limit = 4,
  size = 27,
}: {
  g: Group;
  ids?: string[];
  limit?: number;
  size?: number;
}) {
  return (
    <span className="stack" aria-hidden="true">
      {ids.slice(0, limit).map((id) => (
        <Avatar key={id} g={g} id={id} size={size} />
      ))}
      {ids.length > limit && (
        <span className="avatar more" style={{ width: size, height: size }}>
          +{ids.length - limit}
        </span>
      )}
    </span>
  );
}
export const color = (n: number) => (n > 0 ? "plus" : n < 0 ? "minus" : "");
export function Balance({ n, first = true }: { n: number; first?: boolean }) {
  const { t, money } = useLocale();
  const Icon = n > 0 ? ArrowDownLeft : n < 0 ? ArrowUpRight : Check;
  return (
    <div className={"balance-value " + color(n)}>
      <span>
        <Icon size={15} />
        {t(n === 0 ? "even" : n > 0 ? (first ? "credit" : "credit3") : first ? "debit" : "debit3")}
      </span>
      <b className="num">{money(Math.abs(n))}</b>
    </div>
  );
}
export function Bar({ g, parts }: { g: Group; parts: [string, number][] }) {
  return (
    <div className="split-bar" aria-hidden="true">
      {parts.map(
        ([id, w]) => w > 0 && <span key={id} className={tone(g, id)} style={{ flexGrow: w }} />,
      )}
    </div>
  );
}
export function Rounding({ g, ids, base }: { g: Group; ids: string[]; base: number }) {
  const { t } = useLocale();
  const r = base % ids.length;
  if (!r || ids.length < 2) return null;
  return (
    <span className="round-hint">
      <Equal size={15} />
      {r === 1 ? t("extraCent", { name: memberName(g, ids[0]) }) : t("centMany")}
    </span>
  );
}
export function Converted({ quote, currency }: { quote: number; currency: Item["currency"] }) {
  const { lang, base } = useLocale();
  const n = new Intl.NumberFormat(locale[lang], {
    maximumFractionDigits: 6,
    minimumFractionDigits: 2,
  });
  if (!Number.isFinite(quote) || quote <= 0) return null;
  const value = 1 / quote;
  return (
    <span className="conversion">
      1 {currency} {value === Number(value.toFixed(6)) ? "=" : "≈"} {n.format(value)} {base}
    </span>
  );
}
export function Picker<T extends string>({
  title,
  value,
  items,
  set,
  icon,
  styleClass = "",
}: {
  title: string;
  value: T;
  items: { key: T; text: string }[];
  set: (k: T) => void;
  icon?: ReactNode;
  styleClass?: string;
}) {
  return (
    <label className={"picker " + styleClass}>
      {icon}
      <span>{items.find((a) => a.key === value)?.text}</span>
      <ChevronDown size={16} />
      <select aria-label={title} value={value} onChange={(e) => set(e.currentTarget.value as T)}>
        {items.map((x) => (
          <option key={x.key} value={x.key}>
            {x.text}
          </option>
        ))}
      </select>
    </label>
  );
}
export function DateField({ s, set }: { s: string; set: (s: string) => void }) {
  const { lang, t } = useLocale();
  return (
    <label className="picker datebox">
      <CalendarDays size={18} />
      <span className="date-long">{s ? dateText(lang, s, true) : t("date")}</span>
      <span className="date-short">
        {s
          ? new Intl.DateTimeFormat(locale[lang], {
              day: "numeric",
              month: "short",
              year: "numeric",
            }).format(new Date(s + "T12:00:00"))
          : t("date")}
      </span>
      <ChevronDown size={16} />
      <input
        type="date"
        min="1900-01-01"
        max="2100-12-31"
        aria-label={t("date")}
        value={s}
        onClick={(e) => {
          try {
            e.currentTarget.showPicker();
          } catch {
            /* native fallback */
          }
        }}
        onChange={(e) => set(e.currentTarget.value)}
      />
    </label>
  );
}
export function Next() {
  return <ChevronRight aria-hidden="true" className="next" size={18} />;
}
