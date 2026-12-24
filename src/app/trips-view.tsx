import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { Archive, Loader2, RefreshCw } from "lucide-react";
import { toast } from "sonner";
import { ErrorBoundary } from "@/app/error-page";
import { useSession } from "@/app/session";
import type { SessionUser } from "@/components/account-menu";
import { useT as useMessages } from "@/i18n/provider";
import {
  Workspace,
  NewButton,
  useAmountMask,
  useDisplay,
} from "./groups/workspace";
import {
  Balances,
  Breakdown,
  Card,
  Empty,
  FilterForm,
  HistoryCard,
  Toolbar,
  type CardAction,
  type FilterClick,
} from "./groups/board";
import { CoverPicker, NewGroup } from "./groups/forms";
import { useOverview } from "./groups/use-overview";
import { useLang, useT } from "./groups/i18n";
import {
  countLabel,
  byMoney,
  describe,
  match,
  none,
  recentFor,
  type Filter,
  type Group,
  type Row,
} from "./groups/model";
import { Dialog, LedgerItem } from "./groups/ui";

const GroupDrawer = lazy(() => import("./groups/group-drawer"));
const layouts = ["grid", "list"] as const;
const section = () =>
  new URLSearchParams(location.search).get("section") === "archive"
    ? ("archive" as const)
    : ("groups" as const);
type Layer =
  | { type: "filters" | "activity" | "breakdown" | "newGroup" }
  | { type: "cover"; id: string }
  | { type: "group"; id: string; transactions: boolean };

export function TripsView() {
  const { user } = useSession();
  return user ? <Groups key={user.id} user={user} /> : null;
}

function Groups({ user }: { user: SessionUser }) {
  const t = useT(),
    lang = useLang(),
    messages = useMessages();
  const { data, status, saving, pending, reload, save, more, loadMore } =
    useOverview(user.id);
  const [tab, setTab] = useState(section);
  const archived = tab === "archive";
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>(none);
  const [layout, setLayout] = useDisplay(user.id, "layout", layouts, "grid");
  const { hidden, toggle } = useAmountMask(user.id);
  const [layers, setLayers] = useState<Layer[]>([]);
  const [failure, setFailure] = useState(false);
  const layer = layers.at(-1);
  const list = useRef<HTMLElement>(null);
  const rows = useMemo(() => data?.groups.map(describe) ?? [], [data]);
  const visible = useMemo(
    () => match(rows, tab, filter, query, lang),
    [rows, tab, filter, query, lang],
  );
  const hasPending = pending.some((id) => rows.some((r) => r.g.id === id));
  const sums = useMemo(() => byMoney(rows), [rows]);
  const recent = useMemo(
    () => (data ? recentFor(rows, data.activity) : []),
    [rows, data],
  );
  const active = Object.keys(none).some(
    (k) => none[k as keyof Filter] !== filter[k as keyof Filter],
  );
  const current =
    layer && "id" in layer ? rows.find((r) => r.g.id === layer.id) : null;
  const title = t(archived ? "archived" : "title");
  const isBusy = !!current && saving.includes(current.g.id);

  // Back closes a panel before navigating away. Search strings, monetary values
  // and draft data never go in the address bar.
  useEffect(() => {
    function onPop(e: PopStateEvent) {
      const next = section();
      if (next !== tab) {
        setQuery("");
        setFilter(none);
        setTab(next);
      }
      setFailure(false);
      setLayers(e.state?.tabupOwner === user.id ? (e.state.layers ?? []) : []);
    }
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, [tab, user.id]);
  function push(item: Layer) {
    const next = [...layers, item];
    history.pushState({ tabupOwner: user.id, layers: next }, "");
    setFailure(false);
    setLayers(next);
  }
  function close() {
    if (history.state?.tabupOwner === user.id && history.state?.layers?.length)
      history.go(-history.state.layers.length);
    setFailure(false);
    setLayers([]);
  }
  function back() {
    history.back();
  }
  const stepBack = layers.length > 1 ? back : undefined;
  function jump(next: "groups" | "archive", select: Filter = none) {
    if (tab !== next) {
      const url = new URL(location.href);
      if (next === "archive") url.searchParams.set("section", "archive");
      else url.searchParams.delete("section");
      history.pushState(null, "", url);
    }
    setTab(next);
    setLayers([]);
    setFilter(select);
    setQuery("");
    window.scrollTo({ top: 0, behavior: "instant" });
  }
  function clear() {
    setQuery("");
    setFilter(none);
  }
  function focusCard(id?: string) {
    requestAnimationFrame(() => {
      const button = id
        ? document.querySelector<HTMLElement>(
            '[data-card="' + CSS.escape(id) + '"] .open-group',
          )
        : null;
      (
        button ??
        list.current?.querySelector<HTMLInputElement>("input[type=search]")
      )?.focus({ preventScroll: true });
    });
  }
  const selectSum: FilterClick = (code, state) => {
    const include = rows.some(
      (r) =>
        r.g.archived &&
        r.g.currency === code &&
        r.left &&
        (state === "open" || r.state === state),
    );
    const same = filter.state === state && filter.code === code;
    jump("groups", same ? none : { ...none, code, state, include });
    requestAnimationFrame(() => {
      if (innerWidth <= 850)
        list.current?.scrollIntoView({ block: "start", behavior: "instant" });
    });
  };
  function showError() {
    if (layer) setFailure(true);
    else toast.error(t("saveFailure"));
  }
  async function action(kind: CardAction, g: Group) {
    if (kind === "open") {
      push({ type: "group", id: g.id, transactions: false });
      return;
    }
    if (kind === "cover") {
      push({ type: "cover", id: g.id });
      return;
    }
    const pin = kind === "pin";
    setFailure(false);
    if (
      !(await save(
        g.id,
        pin ? { pinned: !g.pinned } : { archived: !g.archived },
      ))
    ) {
      showError();
      return;
    }
    if (layer) close();
    if (pin) {
      toast.success(t(g.pinned ? "unpinned" : "pinned"));
      if (!g.pinned) list.current?.scrollIntoView({ block: "start" });
      focusCard(g.id);
      return;
    }
    const at = visible.findIndex((r) => r.g.id === g.id);
    focusCard((visible[at + 1] ?? visible[at - 1])?.g.id);
    const notice =
      t(g.archived ? "restored" : "stored") +
      (!g.archived && g.balance ? " · " + t("archiveReminder") : "");
    toast.success(notice, {
      action: {
        label: t("undo"),
        onClick: async () => {
          if (await save(g.id, { archived: g.archived, pinned: g.pinned }))
            focusCard(g.id);
          else toast.error(t("saveFailure"));
        },
      },
    });
  }
  function open(row: Row, transactions = false) {
    push({ type: "group", id: row.g.id, transactions });
  }
  function create() {
    push({ type: "newGroup" });
  }
  async function created(id: string) {
    await reload();
    // A slow response must not replace the user's next screen.
    if (
      history.state?.tabupOwner !== user.id ||
      history.state?.layers?.at(-1)?.type !== "newGroup"
    )
      return;
    clear();
    history.replaceState(
      {
        tabupOwner: user.id,
        layers: [{ type: "group", id, transactions: false }],
      },
      "",
    );
    setLayers([{ type: "group", id, transactions: false }]);
    toast.success(t("created"));
  }
  const activityView = layer?.type === "activity";
  const drawerLoading = (
    <Dialog
      title={current?.name ?? t("loading")}
      kind="drawer"
      testid="group"
      close={close}
      back={stepBack}
    >
      <p role="status" className="hint">
        {t("loading")}
      </p>
    </Dialog>
  );
  return (
    <Workspace tab={tab} change={jump} hidden={hidden}>
      <main id="main" className="workspace" aria-busy={status === "loading"}>
        <div className="heading">
          <div>
            <h1>{title}</h1>
            {data && (
              <span
                className="count"
                role="status"
                aria-label={countLabel(visible.length, t)}
              >
                {visible.length}
              </span>
            )}
          </div>
          {!archived && data && (
            <div>
              {data.tripLimit != null && (
                <span className="limit">
                  {rows.filter((r) => r.g.owned).length}/{data.tripLimit}
                </span>
              )}
              <NewButton onClick={create} />
            </div>
          )}
        </div>
        {archived && (
          <p className="archive-note">
            <Archive size={17} />
            {t("archiveNote")}
          </p>
        )}
        {status === "loading" && (
          <div className="centered" role="status">
            <Loader2 className="loading" />
            {t("loading")}
          </div>
        )}
        {status === "expired" && (
          <a href="/" className="secondary">
            {messages("trip.goHome")}
          </a>
        )}
        {(status === "offline" || status === "failed") && (
          <div className="status-note" role="alert">
            {t(
              status === "offline"
                ? "offline"
                : data
                  ? "refreshFailed"
                  : "loadFailure",
            )}
            <button className="secondary" onClick={() => void reload()}>
              <RefreshCw size={15} />
              {t("retry")}
            </button>
          </div>
        )}
        {hasPending && (
          <p className="status-note" role="status">
            {t("unsynced")}
          </p>
        )}
        {data && (
          <div className="board">
            <section className="collection" ref={list} aria-label={title}>
              <Toolbar
                query={query}
                filter={filter}
                active={active}
                layout={layout}
                change={(patch) => setFilter({ ...filter, ...patch })}
                setQuery={setQuery}
                setLayout={setLayout}
                showFilters={() => push({ type: "filters" })}
                clear={clear}
              />
              {visible.length ? (
                <ul className={"cards " + layout}>
                  {visible.map((row) => (
                    <Card
                      key={row.g.id}
                      row={row}
                      pending={pending.includes(row.g.id)}
                      busy={saving.includes(row.g.id)}
                      onAction={action}
                    />
                  ))}
                </ul>
              ) : (
                <Empty
                  filtered={!!query.trim() || active}
                  archived={archived}
                  clear={clear}
                  first={!rows.length}
                  goArchive={() => jump("archive")}
                  create={create}
                />
              )}
            </section>
            <Balances
              pending={hasPending}
              unassigned={rows.some((r) => r.state === "unclaimed")}
              sums={sums}
              hide={toggle}
              filter={filter}
              view={() => push({ type: "breakdown" })}
              choose={selectSum}
            />
            <HistoryCard
              items={recent}
              open={(row) => open(row, true)}
              view={() => push({ type: "activity" })}
            />
          </div>
        )}
      </main>
      {layer &&
        data &&
        (layer.type === "group" && current ? (
          <ErrorBoundary
            key={current.g.id}
            fallback={() => (
              <Dialog
                title={current.name}
                kind="drawer"
                testid="group"
                close={close}
                back={stepBack}
              >
                <p role="alert" className="hint">
                  {t("detailFailure")}
                </p>
                <button
                  className="secondary"
                  onClick={() => window.location.reload()}
                >
                  {t("reloadPage")}
                </button>
              </Dialog>
            )}
          >
            <Suspense fallback={drawerLoading}>
              <GroupDrawer
                current={current}
                transactions={layer.transactions}
                close={isBusy ? () => {} : close}
                back={isBusy ? undefined : stepBack}
                archive={() => void action("archive", current.g)}
                saving={isBusy}
                failure={failure}
                toggleMask={toggle}
                refresh={reload}
              />
            </Suspense>
          </ErrorBoundary>
        ) : (
          <Dialog
            key={layer.type}
            title={
              layer.type === "group"
                ? t("loadFailure")
                : layer.type === "cover"
                  ? t("changeCover")
                  : layer.type === "activity"
                    ? t("activityAll")
                    : t(layer.type)
            }
            testid={layer.type}
            kind={activityView || layer.type === "breakdown" ? "drawer" : ""}
            close={isBusy ? () => {} : close}
            back={stepBack}
          >
            {failure && (
              <p className="error" role="alert">
                {t("saveFailure")}
              </p>
            )}
            {layer.type === "filters" && (
              <FilterForm
                filter={filter}
                archived={archived}
                available={rows.map((r) => r.g.currency)}
                unassigned={rows.some((r) => r.state === "unclaimed")}
                apply={(next) => {
                  setFilter(next);
                  close();
                }}
              />
            )}
            {layer.type === "cover" && current && (
              <CoverPicker
                g={current.g}
                busy={isBusy}
                cancel={isBusy ? () => {} : close}
                save={async (cover) => {
                  setFailure(false);
                  if (await save(current.g.id, { cover })) {
                    close();
                    toast.success(t("coverSaved"));
                  } else showError();
                }}
              />
            )}
            {layer.type === "newGroup" && (
              <NewGroup me={user} created={created} cancel={close} />
            )}
            {layer.type === "breakdown" && (
              <Breakdown sums={sums} open={open} />
            )}
            {activityView && (
              <div className="entries">
                {recent.map(({ entry, row }) => (
                  <LedgerItem
                    key={entry.key}
                    row={row}
                    entry={entry}
                    open={() => open(row, true)}
                  />
                ))}
                {more === "error" && (
                  <p role="alert" className="error">
                    {t("movementError")}
                  </p>
                )}
                {data.activity.next && (
                  <button
                    className="secondary"
                    disabled={more === "busy"}
                    onClick={() => void loadMore()}
                  >
                    {t(more === "busy" ? "loading" : "moreActivity")}
                  </button>
                )}
              </div>
            )}
            {"id" in layer && !current && (
              <button className="secondary" onClick={close}>
                {t("back")}
              </button>
            )}
          </Dialog>
        ))}
    </Workspace>
  );
}
