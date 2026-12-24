import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  type ReactNode,
} from "react";
import {
  ArrowDownLeft,
  ArrowUpRight,
  CircleCheck,
  Clock3,
  House,
  Heart,
  Plane,
  Shapes,
  Receipt,
  ArrowLeft,
  X,
  Utensils,
  BedDouble,
  Bus,
  UserRoundSearch,
  ShoppingBag,
  HeartPulse,
  ArrowLeftRight,
  Theater,
  ChevronRight,
} from "lucide-react";
import { useLang, useT } from "./i18n";
import {
  formatMoney,
  initials,
  type Group,
  type Row,
  type Entry,
  ages,
} from "./model";
import type { TripKind } from "@/lib/types";
import { toCents } from "@/lib/balances";
export const CurrentTime = createContext(0);
export const HideAmounts = createContext(false);
export function Money({
  value,
  code,
  symbol = true,
  sign = false,
}: {
  value: number;
  code: string;
  symbol?: boolean;
  sign?: boolean;
}) {
  const hidden = useContext(HideAmounts),
    lang = useLang(),
    t = useT();
  const text = formatMoney(Math.abs(value), code, lang, symbol);
  return (
    <bdi
      className="money"
      data-wide={!hidden && text.length > 10 ? "yes" : undefined}
      dir="ltr"
    >
      {hidden ? (
        <>
          <span aria-hidden="true" className="dots">
            ••••
          </span>
          <span className="sr">{t("hidden")}</span>
        </>
      ) : (
        <>
          {sign && value !== 0 ? (value < 0 ? "−" : "+") : ""}
          {text}
        </>
      )}
    </bdi>
  );
}
export function Flag({ code }: { code: string }) {
  if (!["EUR", "JPY", "GBP", "USD"].includes(code))
    return (
      <span aria-hidden className="flag other-code">
        {code.slice(0, 1)}
      </span>
    );
  return (
    <svg aria-hidden="true" viewBox="0 0 30 30" className="flag">
      {code === "EUR" ? (
        <>
          <rect width={30} height={30} fill="#2956b8" />
          {Array.from({ length: 12 }, (_, i) => (
            <path
              key={i}
              transform={`rotate(${i * 30} 15 15) translate(15 6)`}
              fill="#ffe077"
              d="M0-1.55.45-.48 1.55-.43.69.33 1 1.49 0 .8-1 1.49-.7.33-1.55-.43-.45-.48Z"
            />
          ))}
        </>
      ) : code === "JPY" ? (
        <>
          <rect width={30} height={30} fill="#fff" />
          <circle fill="#dc3048" cx={15} cy={15} r={7} />
        </>
      ) : code === "GBP" ? (
        <>
          <rect width={30} height={30} fill="#174077" />
          <path d="M-2 3L32 27 M-2 27L32 3" stroke="#fff" strokeWidth="6" />
          <path d="M-2 3L32 27 M-2 27L32 3" stroke="#dd3646" strokeWidth="2" />
          <path d="M15 0V30M0 15H30" stroke="#fff" strokeWidth="10" />
          <path d="M15 0V30M0 15H30" stroke="#dd3646" strokeWidth="6" />
        </>
      ) : (
        <>
          <rect width={30} height={30} fill="#fff" />
          {Array.from({ length: 7 }, (_, i) => (
            <rect
              key={i}
              width={30}
              height={2.32}
              y={i * 4.61}
              fill="#db4257"
            />
          ))}
          <rect width={16} height={16} fill="#294682" />
          {Array.from({ length: 16 }, (_, i) => (
            <circle
              key={i}
              cx={(i % 4) * 3.65 + 2.1}
              cy={Math.floor(i / 4) * 3.4 + 3.05}
              r=".89"
              fill="#fff"
            />
          ))}
        </>
      )}
    </svg>
  );
}
const palette = [
  "#9de9ce",
  "#d4b7ff",
  "#ffc770",
  "#ffbc9e",
  "#94c7ff",
  "#ffbc82",
  "#fba8c4",
  "#c4cefb",
  "#ffe490",
  "#72c9d9",
  "#e8b546",
];
export function Avatar({ name }: { name: string }) {
  const i = Array.from(name).reduce(
    (a, v) => (a * 31 + v.charCodeAt(0)) | 0,
    0,
  );
  const tone = palette[Math.abs(i % palette.length)];
  return (
    <span
      aria-hidden
      className="avatar"
      data-initials={initials(name)}
      style={{ backgroundColor: tone }}
    />
  );
}
export function Stack({ g }: { g: Group }) {
  return (
    <span className="pile" title={g.people.join(", ")}>
      <span className="sr">{g.people.join(", ")}</span>
      {g.people.slice(0, 3).map((s, i) => (
        <Avatar name={s} key={i} />
      ))}
      {g.people.length > 3 && (
        <span className="avatar extra" aria-hidden>
          +{g.people.length - 3}
        </span>
      )}
    </span>
  );
}
export const types: TripKind[] = ["trip", "home", "couple", "other"];
export const kinds = { trip: Plane, home: House, couple: Heart, other: Shapes };
export const direction = {
  incoming: ArrowDownLeft,
  outgoing: ArrowUpRight,
  even: CircleCheck,
  emptyBalance: Receipt,
  unclaimed: UserRoundSearch,
};
export function Due({
  row,
  pending,
}: {
  row: Row;
  pending?: "ratePending" | "syncPending";
}) {
  const t = useT(),
    Icon = direction[row.state];
  if (pending && !row.left && row.state !== "unclaimed") {
    return (
      <span className="due awaiting">
        <span>
          <Clock3 size={16} />
          {t(pending)}
        </span>
      </span>
    );
  }
  return (
    <span className={"due " + row.state}>
      <span>
        <Icon size={16} strokeWidth={2.2} />
        {row.state === "even" && row.g.groupOpen ? t("mineEven") : t(row.state)}
      </span>
      {row.g.estimated && (
        <abbr title={t("estimated")} aria-label={t("estimated")}>
          ≈
        </abbr>
      )}
      {!!row.left && <Money value={row.left} code={row.g.currency} />}
    </span>
  );
}

const entryIcons = {
  food: [Utensils, "eat"],
  transport: [Bus, "bus"],
  accommodation: [BedDouble, "house"],
  activity: [Theater, "art"],
  shopping: [ShoppingBag, "book"],
  health: [HeartPulse, "cup"],
  payment: [ArrowLeftRight, "transfer"],
  other: [Receipt, "house"],
} as const;
export function EntryIcon({ category }: { category: string }) {
  const [Icon, style] = Object.hasOwn(entryIcons, category)
    ? entryIcons[category as keyof typeof entryIcons]
    : entryIcons.other;
  return (
    <span className={"entry-icon " + style}>
      <Icon size={18} />
    </span>
  );
}
export function LedgerItem({
  row,
  entry,
  open,
}: {
  row: Row;
  entry: Entry;
  open?: () => void;
}) {
  const t = useT(),
    lang = useLang();
  const relative = ages(entry.date, useContext(CurrentTime), lang, t);
  const content = (
    <>
      <EntryIcon category={entry.payment ? "payment" : entry.category} />
      <span className="caption">
        <strong>{entry.label}</strong>
        <small>
          {open
            ? row.name
            : entry.payment
              ? t("payment")
              : t("paidBy", { person: entry.payer ?? "" })}{" "}
          <span>·</span>{" "}
          <time dateTime={new Date(entry.date).toISOString()}>{relative}</time>
        </small>
      </span>
      <span className="tx-money">
        <Money value={toCents(entry.amount)} code={entry.currency} />
        {entry.awaitingRate ? (
          <small>{t("ratePending")}</small>
        ) : (
          entry.amountBase != null &&
          entry.currency !== row.g.currency && (
            <small>
              {entry.estimated ? "≈ " : ""}
              <Money value={toCents(entry.amountBase)} code={row.g.currency} />
            </small>
          )
        )}
      </span>
    </>
  );
  return open ? (
    <button type="button" className="ledger-item clickable" onClick={open}>
      {content}
    </button>
  ) : (
    <div className="ledger-item">{content}</div>
  );
}
export function Dialog({
  title,
  children,
  close,
  back,
  kind = "",
  testid,
}: {
  title: string;
  children: ReactNode;
  close: () => void;
  back?: () => void;
  kind?: string;
  testid: string;
}) {
  const d = useRef<HTMLDialogElement>(null),
    t = useT();
  useLayoutEffect(() => {
    const el = d.current!,
      from = document.activeElement;
    el.showModal();
    const firstField = matchMedia("(pointer:fine)").matches
      ? el.querySelector<HTMLElement>("input[name=name], input[name=amount]")
      : null;
    (firstField ?? el.querySelector<HTMLElement>("#dialog-label"))?.focus({
      preventScroll: true,
    });
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === "Escape" && el.open) {
        ev.preventDefault();
        ev.stopPropagation();
        (el.querySelector("[data-escape]") as HTMLElement | null)?.click();
      }
    };
    el.addEventListener("keydown", onKey);
    return () => {
      el.removeEventListener("keydown", onKey);
      el.close();
      if (from instanceof HTMLElement && from.isConnected)
        from.focus({ preventScroll: true });
    };
  }, []);
  const pointer = useRef(false);
  return (
    <dialog
      className={"window " + kind}
      ref={d}
      data-dialog={testid}
      aria-labelledby="dialog-label"
      onCancel={(e) => {
        e.preventDefault();
        (back || close)();
      }}
      onPointerDown={(e) => {
        pointer.current = e.target === d.current;
      }}
      onClick={(e) => {
        if (pointer.current && e.target === d.current) close();
      }}
    >
      <div className="window-box">
        <header className="window-head">
          {back && (
            <button
              className="plain icon-btn"
              type="button"
              aria-label={t("back")}
              data-escape=""
              onClick={back}
            >
              <ArrowLeft />
            </button>
          )}
          <h2 id="dialog-label" tabIndex={-1}>
            {title}
          </h2>
          <button
            className="plain icon-btn"
            type="button"
            aria-label={t("close")}
            data-escape={back ? undefined : ""}
            onClick={close}
          >
            <X />
          </button>
        </header>
        <div className="window-body">{children}</div>
      </div>
    </dialog>
  );
}
export function Actions({
  cancel,
  children,
}: {
  cancel: () => void;
  children: ReactNode;
}) {
  const t = useT();
  return (
    <div className="dialog-actions">
      <button type="button" className="secondary" onClick={cancel}>
        {t("cancel")}
      </button>
      {children}
    </div>
  );
}
export function TitleButton({
  children,
  onClick,
}: {
  children: ReactNode;
  onClick: () => void;
}) {
  return (
    <button type="button" className="jump" onClick={onClick}>
      {children}
      <ChevronRight size={16} />
    </button>
  );
}
