import type { ReactNode } from "react";
import { Clock3, Unlink, UsersRound } from "lucide-react";
import { art } from "@/app/groups/model";
import { CurrencyContext } from "./model";
import { Balance, useLocale } from "./ui";

/** Used for the owner's preview and the signed-in guest. No other
 * participant names, movements or account details are needed. */
export function JoinCard({
  group,
  name,
  account,
  balance,
  currency,
  expires,
  blocked,
  children,
}: {
  group?: string;
  name?: string | null;
  account?: string | null;
  balance?: number;
  currency?: string;
  expires?: number;
  blocked?: boolean;
  children: ReactNode;
}) {
  const { t, lang } = useLocale();
  return (
    <CurrencyContext.Provider value={currency || "EUR"}>
      <div className="join-wrap">
        <article className="card join">
          <div className="join-sky">
            <img src={art("tram")} alt="" />
            <span className="join-icon">{group ? <UsersRound /> : <Unlink />}</span>
          </div>
          <div className="join-body">
            <h1>{group ? t("joining", { group }) : t("inactive")}</h1>
            {group && name && (
              <div className="join-id">
                <span aria-hidden="true" className="avatar mint">
                  {Array.from(name)[0]?.toUpperCase()}
                </span>
                <div className="grow">
                  <strong>{name}</strong>
                  <small>{account ? t("signedAs", { name: account }) : t("inviteWhoLabel")}</small>
                </div>
                {!blocked && balance !== undefined && currency && <Balance n={balance} />}
              </div>
            )}
            <p>
              {blocked
                ? t("alreadySeated")
                : !group
                  ? t("requestAgain")
                  : name
                    ? t("joinDetail")
                    : t("groupJoin")}
            </p>
            {expires && (
              <small>
                <Clock3 size={15} />
                {t("expires", {
                  date: new Date(expires).toLocaleString(lang, {
                    dateStyle: "long",
                    timeStyle: "short",
                  }),
                })}
              </small>
            )}
            {children}
          </div>
        </article>
      </div>
    </CurrencyContext.Provider>
  );
}
