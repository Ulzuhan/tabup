import { useState } from "react";
import { JoinCard } from "@/components/trip/ledger/join-card";
import { toCents } from "@/lib/balances";
import { useLocale as useWords } from "@/components/trip/ledger/ui";
import "@/components/trip/ledger/style.css";
import Link from "@/components/link";
import type { Invite } from "@/app/config";
import { MESSAGES } from "@/i18n/messages";
import { useLocale } from "@/i18n/provider";
import { JoinButton, LocalJoinForm } from "./join-client";

/**
 * Dónde aterriza un enlace de invitación.
 *
 * Lo decide EL SERVIDOR: Go lee la invitación y pinta esta misma página en el HTML —el
 * nombre del grupo y el del sitio llegan sin esperar a un `fetch`, y sin JavaScript se
 * sigue viendo a qué te invitan—. Aquí React la vuelve a dibujar con lo que Go dejó en
 * `#app`, para que el botón y el formulario funcionen.
 *
 *   con sesión      un botón: unirse al grupo.
 *   con proveedor   entrar en el proveedor volviendo aquí, y —si la instancia lo
 *                   publica— dónde pedir una cuenta.
 *   sin proveedor   el formulario de siempre, que en ese modo sí funciona: una
 *                   invitación válida es permiso para registrarse.
 *
 * Una invitación caducada se trata como si nunca hubiera existido, igual que en la API:
 * quien tiene el enlace no averigua por la respuesta si el grupo existe.
 */

export function JoinPage({
  token,
  invite,
  userName,
  provider,
  enrollUrl,
}: {
  token: string;
  invite: Invite | null;
  /** Quien tiene la sesión abierta, si alguien la tiene. */
  userName: string | null;
  provider: boolean;
  /** Sin `TABUP_ENROLL_URL` no hay botón de alta. */
  enrollUrl: string | null;
}) {
  const locale = useLocale();
  const auth = MESSAGES[locale].join;
  const { t } = useWords();
  const [wrong, cancel] = useState(false);
  return (
    <main className="tu-trip-ledger">
      <div className="workspace as-join">
        <JoinCard
          group={invite?.tripName}
          name={invite?.memberName}
          account={userName}
          balance={invite?.balance == null ? undefined : toCents(invite.balance)}
          currency={invite?.currency}
          expires={invite?.expiresAt}
          blocked={invite?.alreadySeated}
        >
          {!invite || invite.alreadySeated || wrong ? (
            <>
              {wrong && <p role="status">{t("wrongHint")}</p>}
              <Link href="/" className="btn wide">
                {MESSAGES[locale].trip.goHome}
              </Link>
            </>
          ) : (
            <>
              {userName !== null ? (
                <JoinButton token={token} userName={userName} />
              ) : provider ? (
                <>
                  <a
                    className="btn wide"
                    href={`/api/auth/oidc?next=${encodeURIComponent(`/join/${token}`)}`}
                  >
                    {auth.signInToJoin}
                  </a>
                  {enrollUrl && (
                    <>
                      <a className="link" href={enrollUrl}>
                        {auth.askAccount}
                      </a>
                      <p>{auth.askAccountHint}</p>
                    </>
                  )}
                </>
              ) : (
                <div className="join-local">
                  <LocalJoinForm token={token} />
                </div>
              )}
              {invite.memberName && (
                <button className="link muted" onClick={() => cancel(true)}>
                  {t("wrongPerson", { name: invite.memberName })}
                </button>
              )}
            </>
          )}
        </JoinCard>
      </div>
    </main>
  );
}
