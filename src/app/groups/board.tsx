import {
  useSyncExternalStore,
  useEffect,
  useRef,
  useState,
  useContext,
} from "react";
import {
  Pin,
  UsersRound,
  PinOff,
  Ellipsis,
  Archive,
  ArchiveRestore,
  Eye,
  EyeOff,
  ArrowUpRight,
  ArrowDownLeft,
  Search,
  SlidersHorizontal,
  List,
  LayoutGrid,
  Clock3,
  WalletCards,
  X,
  ArrowRight,
  Image,
  History,
  SlidersVertical,
  Check,
  SearchX,
  Inbox,
  ChevronRight,
} from "lucide-react";
import { useLang, useT } from "./i18n";
import {
  none,
  type Filter,
  type Layout,
  formatMoney,
  type CurrencyRow,
  type State,
  type Row,
  type Group,
  personCount,
  expenseLabel,
  art,
  type Recent,
} from "./model";
import {
  Stack,
  Due,
  kinds,
  Money,
  Flag,
  LedgerItem,
  HideAmounts,
  types,
  TitleButton,
  direction,
} from "./ui";
import type { TripKind } from "@/lib/types";
export type CardAction = "open" | "pin" | "archive" | "cover";
export type FilterClick = (
  code: string,
  scope: "incoming" | "outgoing" | "open",
) => void;
export function Card({
  row,
  onAction,
  busy,
  pending,
}: {
  row: Row;
  pending: boolean;
  onAction: (action: CardAction, g: Group) => void;
  busy: boolean;
}) {
  const { g, name } = row,
    t = useT(),
    Icon = kinds[g.kind];
  const d = useRef<HTMLDetailsElement>(null);
  const close = () => {
    if (d.current) d.current.open = false;
  };
  useEffect(() => {
    const wrapper = d.current!;
    const outside = (ev: Event) => {
      if (!wrapper.contains(ev.target as Node)) close();
    };
    const escape = (ev: KeyboardEvent) => {
      if (ev.key === "Escape" && wrapper.open) {
        close();
        wrapper.querySelector("summary")?.focus();
      }
    };
    function unbind() {
      document.removeEventListener("focusin", outside);
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("keydown", escape);
    }
    function onToggle() {
      unbind();
      if (!wrapper.open) return;
      const menu = wrapper.querySelector<HTMLElement>(".card-menu")!;
      const room = innerHeight - wrapper.getBoundingClientRect().bottom;
      const bottomBar =
        document.querySelector(".tu-groups .bottom-nav")?.clientHeight ?? 0;
      menu.classList.toggle(
        "up",
        room < menu.offsetHeight + 16 + bottomBar &&
          wrapper.getBoundingClientRect().top > menu.offsetHeight + 18,
      );
      document.addEventListener("focusin", outside);
      document.addEventListener("pointerdown", outside);
      document.addEventListener("keydown", escape);
    }
    wrapper.addEventListener("toggle", onToggle);
    return () => {
      wrapper.removeEventListener("toggle", onToggle);
      unbind();
    };
  }, []);
  function run(k: CardAction) {
    close();
    d.current?.querySelector("summary")?.focus({ preventScroll: true });
    onAction(k, g);
  }
  return (
    <li data-card={g.id} data-state={row.state} className="group-card">
      <button
        type="button"
        className="open-group"
        onClick={() => onAction("open", g)}
      >
        <span className="cover">
          <img src={art(g.cover)} alt="" width="720" height="216" />
          {g.archived ? (
            <span className="cover-tag">
              <Archive size={13} />
              {t("archivedTag")}
            </span>
          ) : null}
        </span>
        <span className="card-meta">
          <span className="card-description">
            <span className="card-name">
              {g.pinned && (
                <Pin className="pinned" size={15} aria-label={t("pinned")} />
              )}
              <span className="name-value">{name}</span>
              {!g.owned && (
                <span title={t("shared")} className="shared-indicator">
                  <UsersRound aria-label={t("shared")} size={15} />
                </span>
              )}
            </span>
            <span className="card-info">
              <Icon aria-hidden size={14} />
              <span>{t(g.closedAt?"closedGroup":g.kind)}</span>
              <span className="dot" aria-hidden>
                ·
              </span>
              <span>{personCount(g.people.length, t)}</span>
            </span>
          </span>
          <Stack g={g} />
        </span>
        <span className="list-data">{expenseLabel(g.expenseCount, t)}</span>
        <Due row={row} pending={pending ? "syncPending" : undefined} />
      </button>
      <details className="card-opts" ref={d}>
        <summary aria-label={t("more", { name })}>
          <Ellipsis size={20} strokeWidth={2.45} />
        </summary>
        <div className="card-menu">
          {!g.archived && (
            <button
              disabled={busy}
              data-action="pin"
              onClick={() => run("pin")}
            >
              {g.pinned ? <PinOff /> : <Pin />}
              {t(g.pinned ? "unpin" : "pin")}
            </button>
          )}
          <button
            disabled={busy}
            data-action="cover"
            onClick={() => run("cover")}
          >
            <Image />
            {t("changeCover")}
          </button>
          <button
            disabled={busy}
            data-action="archive"
            onClick={() => run("archive")}
          >
            {g.archived ? <ArchiveRestore /> : <Archive />}
            {t(g.archived ? "restore" : "archiveIt")}
          </button>
        </div>
      </details>
    </li>
  );
}
type ToolsProps = {
  query: string;
  filter: Filter;
  active: boolean;
  layout: Layout;
  change: (x: Partial<Filter>) => void;
  setQuery: (s: string) => void;
  setLayout: (s: Layout) => void;
  showFilters: () => void;
  clear: () => void;
};
const compact = matchMedia("(max-width: 480px)");
const narrow = matchMedia("(max-width: 370px)");
function observeWidth(onChange: () => void) {
  const sizes = [compact, narrow];
  sizes.forEach((x) => x.addEventListener("change", onChange));
  return () => sizes.forEach((x) => x.removeEventListener("change", onChange));
}
const promptKey = () =>
  narrow.matches
    ? ("quickSearch" as const)
    : compact.matches
      ? ("briefSearch" as const)
      : ("search" as const);
export function Toolbar({
  query,
  filter,
  layout,
  active,
  change,
  setQuery,
  setLayout,
  showFilters,
  clear,
}: ToolsProps) {
  const t = useT(),
    input = useRef<HTMLInputElement>(null);
  const hint = useSyncExternalStore(observeWidth, promptKey);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        e.key === "/" &&
        !e.altKey &&
        !e.metaKey &&
        !e.ctrlKey &&
        !(
          e.target instanceof Element &&
          e.target.closest("input,textarea,select,dialog,[contenteditable]")
        ) &&
        !document.querySelector("dialog[open]")
      ) {
        e.preventDefault();
        input.current?.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);
  const chips: [string, Partial<Filter>][] = [];
  if (filter.state !== "all") chips.push([t(filter.state), { state: "all" }]);
  if (filter.kind !== "all") chips.push([t(filter.kind), { kind: "all" }]);
  if (filter.code !== "all") chips.push([filter.code, { code: "all" }]);
  if (filter.include) chips.push([t("include"), { include: false }]);
  if (filter.sort !== "recent") chips.push([t("nameSort"), { sort: "recent" }]);
  return (
    <>
      <div className="toolbar">
        <div className="search">
          <Search size={18} />
          <input
            type="search"
            placeholder={t(hint)}
            aria-label={t("search")}
            maxLength={75}
            ref={input}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                if (query) setQuery("");
                else input.current?.blur();
              }
            }}
          />
          {query ? (
            <button
              type="button"
              onClick={(e) => {
                e.preventDefault();
                setQuery("");
                input.current?.focus();
              }}
              aria-label={t("clearSearch")}
            >
              <X size={16} />
            </button>
          ) : (
            <kbd>/</kbd>
          )}
        </div>
        <button
          className={"secondary filter-action" + (active ? " selected" : "")}
          aria-label={t("filters")}
          onClick={showFilters}
          data-action="filters"
        >
          <SlidersHorizontal size={17} />
          <span>{t("filters")}</span>
          {active && <b>{chips.length}</b>}
        </button>
        <div role="group" aria-label={t("layout")} className="layout-controls">
          {(["grid", "list"] as const).map((k) => (
            <button
              key={k}
              aria-label={t(k)}
              title={t(k)}
              data-layout={k}
              aria-pressed={layout === k}
              onClick={() => setLayout(k)}
            >
              {k === "list" ? <List size={18} /> : <LayoutGrid size={17} />}
            </button>
          ))}
        </div>
      </div>
      {!!chips.length && (
        <div className="applied">
          {chips.map(([x, val]) => (
            <button
              key={x}
              className="chip"
              onClick={() => change(val)}
              aria-label={t("remove", { name: x })}
            >
              {x} <X size={14} />
            </button>
          ))}
          {chips.length > 1 && (
            <button onClick={clear} className="text-btn">
              {t("clear")}
            </button>
          )}
        </div>
      )}
    </>
  );
}
export function FilterForm({
  filter,
  available,
  apply,
  archived,
  unassigned,
}: {
  filter: Filter;
  available: string[];
  unassigned: boolean;
  apply: (f: Filter) => void;
  archived: boolean;
}) {
  const [temp, set] = useState(filter),
    t = useT();
  const currencies = Array.from(new Set(available)).sort();
  const choices: (State | "all" | "open")[] = [
    "all",
    "incoming",
    "outgoing",
    "open",
    "even",
    "emptyBalance",
  ];
  if (unassigned || temp.state === "unclaimed") choices.push("unclaimed");
  return (
    <form
      className="stack form-body"
      onSubmit={(e) => {
        e.preventDefault();
        apply(temp);
      }}
    >
      <fieldset>
        <legend>{t("state")}</legend>
        <div className="filter-states">
          {choices.map((s) => {
            const Icon =
              s === "all"
                ? SlidersVertical
                : s === "open"
                  ? Clock3
                  : direction[s];
            return (
              <button
                type="button"
                key={s}
                data-status={s}
                aria-pressed={temp.state === s}
                onClick={() => set({ ...temp, state: s })}
              >
                <Icon size={16} />
                {t(s === "all" ? "any" : s)}
              </button>
            );
          })}
        </div>
      </fieldset>
      <fieldset>
        <legend>{t("currency")}</legend>
        <div className="filter-codes">
          {["all", ...currencies].map((code) => (
            <button
              key={code}
              type="button"
              data-code={code}
              aria-pressed={temp.code === code}
              onClick={() => set({ ...temp, code })}
            >
              {code === "all" ? (
                t("currencies")
              ) : (
                <>
                  <Flag code={code} />
                  {code}
                </>
              )}
            </button>
          ))}
        </div>
      </fieldset>
      <label>
        {t("type")}
        <select
          name="kind"
          value={temp.kind}
          onChange={(e) =>
            set({ ...temp, kind: e.target.value as TripKind | "all" })
          }
        >
          <option value="all">{t("allTypes")}</option>
          {types.map((s) => (
            <option key={s} value={s}>
              {t(s)}
            </option>
          ))}
        </select>
      </label>
      <label>
        {t("order")}
        <select
          name="sort"
          value={temp.sort}
          onChange={(e) =>
            set({ ...temp, sort: e.target.value as Filter["sort"] })
          }
        >
          <option value="recent">{t("recent")}</option>
          <option value="nameSort">{t("nameSort")}</option>
        </select>
      </label>
      {!archived && (
        <label className="check-line">
          <input
            type="checkbox"
            name="include"
            checked={temp.include}
            onChange={(e) => set({ ...temp, include: e.target.checked })}
          />
          {t("include")}
        </label>
      )}
      <div className="dialog-actions">
        <button type="button" onClick={() => apply(none)} className="secondary">
          {t("clear")}
        </button>
        <button type="submit" className="primary">
          <Check />
          {t("apply")}
        </button>
      </div>
    </form>
  );
}
export function Empty({
  filtered,
  archived,
  clear,
  goArchive,
  first,
  create,
}: {
  filtered: boolean;
  archived: boolean;
  clear: () => void;
  goArchive: () => void;
  first: boolean;
  create: () => void;
}) {
  const t = useT();
  return (
    <div className="empty" role="status">
      {filtered ? <SearchX /> : <Inbox />}
      <h2>
        {t(
          filtered
            ? "noMatches"
            : archived
              ? "noArchived"
              : first
                ? "start"
                : "noActive",
        )}
      </h2>
      <p>
        {t(
          filtered
            ? "noMatchesHelp"
            : archived
              ? "noArchivedHelp"
              : first
                ? "startHelp"
                : "allArchived",
        )}
      </p>
      {(filtered || !archived) && (
        <button
          className="secondary"
          onClick={filtered ? clear : first ? create : goArchive}
        >
          {t(filtered ? "clear" : first ? "newGroup" : "toArchive")}
        </button>
      )}
    </div>
  );
}
function Lines() {
  return (
    <svg
      className="waves"
      aria-hidden="true"
      viewBox="0 0 320 106"
      preserveAspectRatio="none"
    >
      {Array.from({ length: 23 }, (_, i) => (
        <path
          key={i}
          fill="none"
          d={`M-10 ${68 + i * 4} C90 ${148 - i * 3} 190 ${-22 + i * 5} 330 ${-20 + i * 3}`}
        />
      ))}
    </svg>
  );
}
export function Balances({
  sums,
  pending,
  unassigned,
  hide,
  filter,
  view,
  choose,
}: {
  sums: CurrencyRow[];
  pending: boolean;
  unassigned: boolean;
  hide: () => void;
  filter: Filter;
  view: () => void;
  choose: FilterClick;
}) {
  const t = useT(),
    hidden = useContext(HideAmounts);
  const archived = sums.some((s) => s.rows.some((row) => row.g.archived));
  const lang = useLang();
  // On a small screen, switch to one currency per line before two amounts
  // could run together. Keep the comparison columns and full precision.
  const stacked =
    sums.length > 4 ||
    (!hidden &&
      sums.some(({ code, incoming, outgoing }) =>
        [incoming, outgoing].some(
          (v) =>
            formatMoney(v, code, lang, false).length >
            (sums.length === 4 ? 6 : 9),
        ),
      ));
  return (
    <section
      className={
        "sheet balances" +
        (sums.length ? " has-sums" : "") +
        (stacked ? " by-currency" : "")
      }
      aria-labelledby="sum-title"
    >
      <Lines />
      <div className="balance-head">
        <h2 id="sum-title">
          <WalletCards size={20} />
          {t("balances")}
        </h2>
        <button
          type="button"
          className="icon-btn plain"
          data-action="mask"
          title={t(hidden ? "show" : "hide")}
          aria-label={t(hidden ? "show" : "hide")}
          onClick={hide}
        >
          {hidden ? <EyeOff size={17} /> : <Eye size={17} />}
        </button>
      </div>
      {!sums.length ? (
        pending || unassigned ? (
          <div className="no-dues awaiting">
            {pending ? <Clock3 size={17} /> : <UsersRound size={17} />}
            {t(pending ? "syncPending" : "selectSeat")}
          </div>
        ) : (
          <div className="no-dues">
            <Check size={17} />
            {t("noDues")}
          </div>
        )
      ) : (
        <>
          <div
            className="sum-matrix"
            role={sums.length > 4 ? "region" : undefined}
            aria-labelledby={sums.length > 4 ? "sum-title" : undefined}
            tabIndex={sums.length > 4 ? 0 : undefined}
          >
            <div className="sum-table">
              <div className="sum-row legends">
                <span>{t("currency")}</span>
                <span>
                  <ArrowDownLeft />
                  {t("incoming")}
                </span>
                <span>
                  <ArrowUpRight />
                  {t("outgoing")}
                </span>
              </div>
              {sums.map(({ code, incoming, outgoing }) => (
                <div
                  key={code}
                  className={
                    "sum-row" + (filter.code === code ? " chosen" : "")
                  }
                >
                  <button
                    data-sum={code}
                    className="code-link"
                    aria-pressed={
                      filter.code === code && filter.state === "open"
                    }
                    onClick={() => choose(code, "open")}
                  >
                    <Flag code={code} />
                    {code}
                  </button>
                  {(["incoming", "outgoing"] as const).map((dir) => {
                    const v = dir === "incoming" ? incoming : outgoing;
                    return v ? (
                      <button
                        key={dir}
                        data-sum={code + "-" + dir}
                        className={dir}
                        aria-pressed={
                          filter.code === code && filter.state === dir
                        }
                        onClick={() => choose(code, dir)}
                      >
                        <span className="sr">
                          {t(dir)} · {code}{" "}
                        </span>
                        <Money value={v} code={code} symbol={false} />
                      </button>
                    ) : (
                      <span key={dir} className="nothing">
                        —
                      </span>
                    );
                  })}
                </div>
              ))}
            </div>
          </div>
          {sums.some((s) => s.rows.some((r) => r.g.estimated)) && (
            <p className="hint">≈ {t("estimated")}</p>
          )}
          {archived && (
            <button className="has-archive" onClick={view}>
              <Archive size={14} />
              {t("archivedDue")}
            </button>
          )}
          <button
            className="summary-link"
            onClick={view}
            data-action="breakdown"
          >
            {t("showAllBalances")}
            <ArrowRight size={16} />
          </button>
        </>
      )}
    </section>
  );
}
export function HistoryCard({
  items,
  open,
  view,
}: {
  items: Recent[];
  open: (row: Row) => void;
  view: () => void;
}) {
  const t = useT(),
    recent = items.slice(0, 5);
  return (
    <section className="sheet history-card" aria-labelledby="history-title">
      <div className="row-title">
        <h2 id="history-title">
          <History size={19} />
          {t("activity")}
        </h2>
        {!!recent.length && (
          <TitleButton onClick={view}>{t("viewAll")}</TitleButton>
        )}
      </div>
      <div className="entries">
        {!recent.length && <p className="hint">{t("activityEmpty")}</p>}
        {recent.map(({ row, entry }) => (
          <LedgerItem
            key={entry.key}
            row={row}
            entry={entry}
            open={() => open(row)}
          />
        ))}
      </div>
    </section>
  );
}
export function Breakdown({
  sums,
  open,
}: {
  sums: CurrencyRow[];
  open: (row: Row) => void;
}) {
  const t = useT();
  return (
    <div className="stack">
      <p className="hint">{t("global")}</p>
      {sums.map((s) => (
        <section className="currency-block" key={s.code}>
          <h3>
            <Flag code={s.code} />
            {s.code}
          </h3>
          <div className="columns">
            <div>
              <small>{t("incoming")}</small>
              <Money value={s.incoming} code={s.code} />
            </div>
            <div>
              <small>{t("outgoing")}</small>
              <Money value={s.outgoing} code={s.code} />
            </div>
            <div>
              <small>{t("net")}</small>
              <Money value={s.incoming - s.outgoing} code={s.code} sign />
            </div>
          </div>
          {s.rows.map((r) => (
            <button key={r.g.id} className="group-link" onClick={() => open(r)}>
              <img src={art(r.g.cover)} alt="" />
              <span>
                {r.name}
                {r.g.archived && <small>{t("archivedTag")}</small>}
              </span>
              <span className={r.state}>
                <Money value={r.left} code={r.g.currency} sign />
              </span>
              <ChevronRight size={16} />
            </button>
          ))}
        </section>
      ))}
    </div>
  );
}
