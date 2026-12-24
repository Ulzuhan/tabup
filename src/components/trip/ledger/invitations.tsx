import { useEffect, useState, useRef, useCallback } from "react";
import {
  Check,
  Unlink,
  Clock3,
  ChevronRight,
  UserRoundCheck,
  UserRoundPlus,
  UsersRound,
  ShieldCheck,
  Link2,
  Eye,
  Copy,
  ArrowRight,
  Info,
  Settings,
  Share2,
} from "lucide-react";
import { toast } from "sonner";
import { memberName, normalize } from "./model";
import { usePanel } from "./panel";
import { useLocale, Modal, Avatar, color } from "./ui";
import { PersonName } from "./expenses";
import { useT, useServerError } from "@/i18n/provider";
import { writeHeaders } from "@/lib/write-queue";
import { JoinCard } from "./join-card";

type Invitation = { token: string; memberId: string; expiresAt: number };
type Reservations = { invites: Invitation[]; available: string[] };
type Action =
  | { action: "issue"; memberId?: string; name?: string }
  | { action: "revoke"; token: string }
  | { action: "list" };

async function request<T>(
  group: string,
  account: string | null,
  body: Action,
  signal?: AbortSignal,
): Promise<T> {
  const res = await fetch(`/api/trips/${group}/invite`, {
    method: "POST",
    headers: writeHeaders(account),
    body: JSON.stringify(body),
    cache: "no-store",
    signal,
  });
  const value = await res.json().catch(() => null);
  if (!res.ok || !value) throw value;
  return value;
}
export function Invitations({
  version,
  account,
  invite,
  onManage,
  onShare,
  refresh,
}: {
  version: number;
  account: string | null;
  invite?: { id?: string };
  onManage: () => void;
  onShare: () => void;
  refresh: () => Promise<void>;
}) {
  const { g, owner: ownsGroup, page, pop } = usePanel(),
    owner = ownsGroup && !g.closedAt,
    { t } = useLocale(),
    serverError = useServerError();
  const [links, setLinks] = useState<Reservations>(),
    [error, fail] = useState(""),
    [attempt, retry] = useState(0);
  const reload = useCallback(() => retry((i) => i + 1), []);
  useEffect(() => {
    if (!owner) return;
    const listener = new AbortController();
    void request<Reservations>(g.id, account, { action: "list" }, listener.signal)
      .then((data) => {
        if (!listener.signal.aborted) {
          setLinks(data);
          fail("");
        }
      })
      .catch((e) => {
        if (!listener.signal.aborted) {
          fail(serverError(e, "common.serverUnreachable"));
          setLinks(undefined);
        }
      });
    const sync = () => {
      reload();
      void refresh();
    };
    window.addEventListener("focus", sync);
    window.addEventListener("online", sync);
    return () => {
      listener.abort();
      window.removeEventListener("focus", sync);
      window.removeEventListener("online", sync);
    };
  }, [owner, g.id, account, version, attempt, serverError, reload, refresh]);
  useEffect(() => {
    if (!links?.invites.length) return;
    const until = Math.min(...links.invites.map((i) => i.expiresAt)) - Date.now();
    const timer = setTimeout(reload, Math.max(1000, until + 100));
    return () => clearTimeout(timer);
  }, [links, reload]);
  const retryLink = error && (
    <p role="alert" className="hint alert">
      {error}{" "}
      <button className="link" onClick={reload}>
        {t("tryAgain")}
      </button>
    </p>
  );
  return (
    <>
      {page.tab === "members" && (
        <>
          {retryLink}
          <People links={links} onManage={onManage} onShare={onShare} />
        </>
      )}
      {owner &&
        invite &&
        (links ? (
          <InviteDialog
            id={invite.id}
            links={links}
            account={account}
            refresh={async () => {
              await refresh();
              reload();
            }}
          />
        ) : (
          <Modal title={t("inviteNow")} close={() => pop(null)}>
            <div className="modal-body">{retryLink || <p role="status">{t("loading")}</p>}</div>
          </Modal>
        ))}
    </>
  );
}
const pending = (links: Reservations | undefined, id: string) =>
  links?.invites.find((link) => link.memberId === id);

function People({
  links,
  onManage,
  onShare,
}: {
  links?: Reservations;
  onManage: () => void;
  onShare: () => void;
}) {
  const legacy = useT();
  const { g, ledger, me, owner, pop, go } = usePanel();
  const { t, money, names } = useLocale();

  return (
    <div className="columns people-pane">
      <section className="card roster">
        <div className="ledger-title">
          <h2>{t("seats")}</h2>
          <span className="muted">{names(g.people.length)}</span>
        </div>
        {ledger.info.map((p) => {
          const waiting = pending(links, p.id),
            isOwner = owner && p.id === me;
          return (
            <div className="roster-person" key={p.id}>
              <button className="identity" onClick={() => go({ tab: "splits", member: p.id })}>
                <Avatar g={g} id={p.id} size={39} />
                <span className="grow">
                  <PersonName id={p.id} />
                  <small>
                    {isOwner ? (
                      <ShieldCheck />
                    ) : p.linked ? (
                      <UserRoundCheck />
                    ) : waiting ? (
                      <Clock3 />
                    ) : (
                      <Unlink />
                    )}
                    {t(
                      isOwner
                        ? "roleOwner"
                        : p.removed
                          ? "removedSeat"
                          : p.linked
                            ? "linked"
                            : waiting
                              ? "pending"
                              : "unlinked",
                    )}
                  </small>
                </span>
                <strong className={"num " + color(p.balance)}>
                  {ledger.rateOnly ? "—" : money(p.balance, g.currency, true)}
                </strong>
              </button>
              {owner && !g.closedAt && (waiting || links?.available.includes(p.id)) ? (
                <button
                  className="btn outline slim"
                  onClick={() => pop({ type: "invite", id: p.id })}
                  data-for={p.id}
                >
                  {waiting ? <Link2 /> : <UserRoundPlus />}
                  {t(waiting ? "getLink" : "invite")}
                </button>
              ) : (
                <button
                  className="icon-only"
                  aria-label={t("byPerson", { name: p.name })}
                  onClick={() => go({ tab: "splits", member: p.id })}
                >
                  <ChevronRight />
                </button>
              )}
            </div>
          );
        })}
      </section>
      <aside className="card people-help">
        <div className="invite-pattern">
          <span>
            <UsersRound size={29} />
          </span>
        </div>
        {g.closedAt ? (
          <>
            <h2>{t("closedGroup")}</h2>
            <p>{t("closedHint")}</p>
            <button className="link" onClick={() => go({ tab: "payments", step: "report" })}>
              {t("seeReport")}
            </button>
          </>
        ) : (
          <>
            <h2>{t(owner ? "linkGuide" : "permission")}</h2>
            <p>{t(owner ? "linkPolicy" : "noAccount")}</p>
            <div className="support">
              <button className="link" onClick={onManage}>
                <Settings size={16} />
                {legacy("trip.manage")}
              </button>
              {owner && (
                <button className="link muted" onClick={onShare}>
                  <Share2 size={16} />
                  {t("generalLink")}
                </button>
              )}
            </div>
          </>
        )}
      </aside>
    </div>
  );
}

function InviteDialog({
  id,
  links,
  account,
  refresh,
}: {
  id?: string;
  links: Reservations;
  account: string | null;
  refresh: () => Promise<void>;
}) {
  const { g, pop, ledger } = usePanel(),
    serverError = useServerError();
  const { lang, t, money } = useLocale();
  const [error, setError] = useState(""),
    [preview, see] = useState(false),
    [issued, issue] = useState<{ source: Reservations; link: Invitation }>();
  const seats = g.people.filter((p) => links.available.includes(p.id) || pending(links, p.id));
  const [seat, set] = useState(id ?? seats[0]?.id ?? ""),
    [name, type] = useState(""),
    [busy, wait] = useState(false);
  const [sharing, toggle] = useState(!!id && !!pending(links, id)),
    [copied, mark] = useState(false),
    [failed, fail] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const existing = seat
    ? (pending(links, seat) ??
      (issued?.source === links && issued.link.memberId === seat ? issued.link : undefined))
    : undefined;
  useEffect(() => {
    // Never keep offering a token that another tab revoked or a guest used.
    if (sharing && !existing && !busy) pop(null);
  }, [sharing, existing, busy, pop]);
  const duplicate = g.people.some((p) => normalize(p.name) === normalize(name));
  const valid = seat ? seats.some((p) => p.id === seat) : !duplicate && !!name.trim();
  const close = () => pop(null);
  useEffect(() => {
    if (!copied) return;
    const tid = setTimeout(() => mark(false), 2200);
    return () => clearTimeout(tid);
  }, [copied]);
  async function create() {
    if (!valid || busy) return;
    if (existing) {
      toggle(true);
      return;
    }
    wait(true);
    setError("");
    try {
      const link = await request<Invitation>(g.id, account, {
        action: "issue",
        ...(seat ? { memberId: seat } : { name: name.trim() }),
      });
      issue({ link, source: links });
      set(link.memberId);
      toggle(true);
      await refresh();
    } catch (e) {
      setError(serverError(e, "common.serverUnreachable"));
    } finally {
      wait(false);
    }
  }
  async function revoke() {
    if (!existing || busy) return;
    wait(true);
    setError("");
    try {
      await request(g.id, account, { action: "revoke", token: existing.token });
      close();
      toast.success(t("revoked"));
      await refresh();
    } catch (e) {
      setError(serverError(e, "common.serverUnreachable"));
    } finally {
      wait(false);
    }
  }
  if (existing && sharing) {
    if (preview)
      return (
        <Modal title={t("asGuest")} close={() => see(false)} kind="invite-preview">
          <JoinCard
            group={g.name}
            name={memberName(g, seat)}
            balance={ledger.byId(seat)?.balance}
            currency={g.currency}
            expires={existing.expiresAt}
          >
            <button className="btn wide" onClick={() => see(false)}>
              {t("back")}
            </button>
          </JoinCard>
        </Modal>
      );
    const path = new URL("/join/" + existing.token, location.origin);
    const copy = async () => {
      try {
        await navigator.clipboard.writeText(path.href);
        mark(true);
        fail(false);
      } catch {
        input.current?.focus();
        input.current?.select();
        fail(true);
      }
    };
    return (
      <Modal title={t("inviteLink")} kind="link-dialog" close={close} locked={busy}>
        <div className="modal-body">
          {error && (
            <p role="alert" className="hint alert">
              {error}
            </p>
          )}
          <div className="invitee">
            <Avatar g={g} id={seat} size={47} />
            <div>
              <h3>{t("inviteFor", { name: memberName(g, seat) })}</h3>
              <small>
                {t("expires", {
                  date: new Date(existing.expiresAt).toLocaleString(lang, {
                    dateStyle: "long",
                    timeStyle: "short",
                  }),
                })}
              </small>
            </div>
          </div>
          <label className="link-preview">
            <Link2 size={18} />
            <input
              ref={input}
              type="text"
              readOnly
              aria-label={t("inviteLink")}
              onClick={(e) => e.currentTarget.select()}
              value={path.href}
            />
          </label>
          <button className="btn wide" data-action="copy" onClick={copy}>
            {copied ? <Check /> : <Copy />}
            <span aria-live="polite">{t(copied ? "copied" : "copy")}</span>
          </button>
          {failed && (
            <p className="hint" role="alert">
              {t("copyAlt")}
            </p>
          )}
          <button className="btn outline wide" data-action="as-guest" onClick={() => see(true)}>
            <Eye />
            {t("asGuest")}
          </button>
          <p className="hint link-info">
            <Info size={16} />
            {t("privateLink")}
          </p>
        </div>
        <div className="modal-foot">
          <button className="link danger" disabled={busy} onClick={revoke}>
            <Unlink size={16} />
            {t("revoke")}
          </button>
          <button className="link" onClick={close}>
            {t("done")}
          </button>
        </div>
      </Modal>
    );
  }
  return (
    <Modal title={t("inviteNow")} close={close} locked={busy} kind="invite-dialog">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <div className="modal-body">
          {error && (
            <p role="alert" className="hint alert">
              {error}
            </p>
          )}
          {seats.length > 0 && (
            <>
              <h3>{t("inviteWho")}</h3>
              <p className="hint">{t("chooseWho")}</p>
            </>
          )}
          <div className="invite-options">
            {seats.map((p) => {
              const a = ledger.byId(p.id)?.balance ?? 0;
              return (
                <label className={seat === p.id ? "picked" : ""} key={p.id}>
                  <Avatar g={g} id={p.id} size={37} />
                  <span className="grow">
                    <b>{p.name}</b>
                    <small>
                      {pending(links, p.id)
                        ? t("pending")
                        : t("fullBalance") + " · " + money(a, g.currency, true)}
                    </small>
                  </span>
                  <input
                    type="radio"
                    name="seat"
                    value={p.id}
                    checked={p.id === seat}
                    onChange={() => set(p.id)}
                  />
                </label>
              );
            })}
            <label className={seat === "" ? "picked" : ""}>
              <span className="badge">
                <UserRoundPlus />
              </span>
              <span className="grow">
                <b>{t("newPerson")}</b>
                <small>{t("newPersonHelp")}</small>
              </span>
              <input
                type="radio"
                name="seat"
                value=""
                checked={seat === ""}
                onChange={() => set("")}
              />
            </label>
          </div>
          {seat === "" && (
            <label>
              <span className="control-label">{t("name")}</span>
              <input
                className="text-input"
                autoComplete="off"
                aria-invalid={duplicate}
                placeholder={t("nameHint")}
                maxLength={50}
                value={name}
                onChange={(e) => type(e.currentTarget.value)}
              />
              {duplicate && (
                <span role="alert" className="hint alert">
                  {t("nameUsed")}
                </span>
              )}
            </label>
          )}
          <p className="hint link-info">
            <Info size={16} />
            {t("privateLink")}
          </p>
        </div>
        <div className="modal-foot">
          <button type="button" className="link muted" onClick={close}>
            {t("cancel")}
          </button>
          <button type="submit" data-action="issue" className="btn" disabled={!valid || busy}>
            {t(existing ? "getLink" : "createLink")}
            <ArrowRight />
          </button>
        </div>
      </form>
    </Modal>
  );
}
