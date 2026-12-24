import { useEffect, useState } from "react";
import {
  Plane,
  FileText,
  LockKeyhole,
  House,
  Heart,
  UsersRound,
  NotepadText,
  PieChart,
  ReceiptText,
  UserRoundPlus,
  ImagePlus,
  Plus,
  ChevronDown,
  Check,
  ArrowLeft,
  Download,
  MoreVertical,
  Settings,
  Share2,
  Trash2,
  ChartColumn,
  Wallet,
  History,
} from "lucide-react";
import { art, fallbackCover, type Overview } from "@/app/groups/model";
import { download } from "./ledger/export";
import { consistent } from "./ledger/settlement";
import { useT } from "@/i18n/provider";
import { useLocale, Stack, Modal, Next } from "./ledger/ui";
import { usePanel, tabs } from "./ledger/panel";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

export function GroupSelect({ account }: { account: string | null }) {
  const { g, pop, page } = usePanel(),
    { t, names } = useLocale();
  const [rows, set] = useState<Overview["groups"]>();
  useEffect(() => {
    const ac = new AbortController();
    void fetch("/api/groups", {
      headers: account ? { "X-TabUp-Account": account } : undefined,
      signal: ac.signal,
    })
      .then((r) => {
        if (!r.ok || !account || r.headers.get("X-TabUp-Account") !== account) throw new Error();
        return r.json() as Promise<Overview>;
      })
      .then((data) => set(data.groups))
      .catch(() => {
        if (!ac.signal.aborted) set([]);
      });
    return () => ac.abort();
  }, [account]);
  return (
    <Modal title={t("myGroups")} close={() => pop(null)}>
      <div className="choice-list groups">
        <button onClick={() => location.assign("/")}>
          <ArrowLeft size={18} />
          {t("browse")}
        </button>
        {!rows && <p role="status">{t("loading")}</p>}
        {rows?.map((row) => (
          <button
            key={row.id}
            onClick={() =>
              row.id === g.id
                ? pop(null)
                : location.assign(
                    "/trip/" + row.id + (page.tab === "payments" ? "?tab=payments" : ""),
                  )
            }
          >
            <img src={art(row.cover || fallbackCover(row))} alt="" />
            <span className="grow">
              <b>{row.name}</b>
              <small>
                {names(row.people.length)} · {row.currency}
                {row.closedAt && " · " + t("isClosed")}
              </small>
            </span>
            {row.id === g.id ? <Check size={18} className="plus" /> : <Next />}
          </button>
        ))}
      </div>
    </Modal>
  );
}
const coverIcons = { trip: Plane, home: House, couple: Heart, other: UsersRound },
  icons = {
    expenses: NotepadText,
    splits: PieChart,
    payments: Wallet,
    receipts: ReceiptText,
    members: UsersRound,
  };
export function TripHeader({
  sync,
  onManage,
  onShare,
  onDelete,
}: {
  sync?: React.ReactNode;
  onManage: () => void;
  onShare: () => void;
  onDelete: () => void;
}) {
  const legacy = useT();
  const { g, page, pop, go, owner, edit, ledger } = usePanel(),
    { names, t, lang } = useLocale();
  const Icon = coverIcons[g.kind];
  const invite = () => pop({ type: "invite" });
  const showReport = () =>
    go({
      tab: "payments",
      step: "report",
      expense: undefined,
      member: undefined,
    });
  const smallLabels = {
    expenses: "expenses",
    splits: "smallSplits",
    payments: "payments",
    receipts: "smallReceipts",
    members: "smallMembers",
  } as const;
  const members = () => go({ tab: "members", expense: undefined, member: undefined });
  return (
    <>
      <section className={"landscape " + g.kind} aria-label={t("group")}>
        <img className="landscape-art" alt="" src={art(g.cover)} fetchPriority="high" />
        <div className="cover-text">
          <span className="kind">
            <Icon />
            {t(g.kind === "other" ? "group" : g.kind)}
            <i /> {g.currency}
          </span>
          <h1>
            <button
              aria-label={g.name + " · " + t("selectGroup")}
              data-action="groups"
              onClick={() => pop({ type: "groups" })}
            >
              {g.name}
              <ChevronDown />
            </button>
          </h1>
          <div className="under-title">
            <button className="heads" onClick={members}>
              <Stack g={g} />
              <span>{names(g.people.length)}</span>
            </button>
            {g.closedAt ? (
              <button className="invite-new" onClick={showReport}>
                <LockKeyhole size={14} />
                {t("isClosed")}
              </button>
            ) : (
              owner &&
              page.tab !== "members" && (
                <button className="invite-new" onClick={invite} data-action="invite">
                  <UserRoundPlus size={15} />
                  {t("invite")}
                </button>
              )
            )}
          </div>
        </div>
        <div className="ledger-tools">
          {sync}
          <button
            className="icon-only"
            onClick={onShare}
            title={legacy("common.share")}
            aria-label={legacy("common.share")}
          >
            <Share2 />
          </button>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <button
                  className="icon-only"
                  aria-label={legacy("trip.settings")}
                  data-action="group-options"
                >
                  <MoreVertical />
                </button>
              }
            />
            <DropdownMenuContent align="end">
              <DropdownMenuItem render={<a href="/" />}>
                <ArrowLeft />
                {t("myGroups")}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={showReport}>
                <FileText />
                {t("seeReport")}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => pop({ type: "summary" })}>
                <ChartColumn />
                {t("stats")}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => pop({ type: "activity" })}>
                <History />
                {t("activityLog")}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              {!g.closedAt && (
                <DropdownMenuItem onClick={onManage}>
                  <Settings />
                  {legacy("trip.settings")}
                </DropdownMenuItem>
              )}
              <DropdownMenuItem
                disabled={g.syncing || ledger.pendingRate || !consistent(g)}
                onClick={() => download(g, lang)}
              >
                <Download />
                {legacy("trip.exportCsv")}
              </DropdownMenuItem>
              {owner && !g.closedAt && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem variant="destructive" onClick={onDelete}>
                    <Trash2 />
                    {legacy("trip.deleteTrip")}
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </section>
      <div className="tabline">
        <nav aria-label={t("detailNav")}>
          {tabs.map((id) => {
            const Glyph = icons[id];
            return (
              <button
                key={id}
                data-tab={id}
                aria-current={page.tab === id ? "page" : undefined}
                onClick={() => go({ tab: id, expense: undefined, member: undefined })}
              >
                <Glyph size={18} />
                <span className="tab-full">{t(id)}</span>
                <span className="tab-short">{t(smallLabels[id])}</span>
              </button>
            );
          })}
        </nav>
        <div
          className={"quick" + (page.tab === "payments" && !ledger.due.length ? " no-action" : "")}
        >
          {page.tab === "payments" || g.closedAt ? (
            <button className="btn report-button" data-action="report" onClick={showReport}>
              <FileText />
              {t(g.closedAt || !owner ? "seeReport" : "reportAction")}
            </button>
          ) : page.tab === "splits" ? (
            <button className="btn" data-action="payments" onClick={() => go({ tab: "payments" })}>
              <Wallet />
              {t("payments")}
            </button>
          ) : page.tab === "members" ? (
            owner ? (
              <button className="btn" data-action="invite" onClick={invite}>
                <UserRoundPlus />
                {t("inviteNow")}
              </button>
            ) : null
          ) : page.tab === "receipts" ? (
            <button className="btn" data-action="attach" onClick={() => pop({ type: "attach" })}>
              <ImagePlus />
              {t("attach")}
            </button>
          ) : (
            <button className="btn" data-action="add" onClick={() => edit()}>
              <Plus strokeWidth={2.25} />
              {t("add")}
            </button>
          )}
        </div>
      </div>
    </>
  );
}
