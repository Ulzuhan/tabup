import { Compass } from "lucide-react";
import Link from "@/components/link";
import type { Invite } from "@/app/config";
import { MESSAGES } from "@/i18n/messages";
import { useLocale } from "@/i18n/provider";
import { Button } from "@/components/ui/button";
import { Wordmark } from "@/components/wordmark";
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

/** Sustituye `{trip}` y `{name}`, como el `t()` del cliente. */
function fill(text: string, vars: Record<string, string>): string {
  return text.replace(/\{(\w+)\}/g, (_, key) => vars[key] ?? `{${key}}`);
}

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
  const t = MESSAGES[locale].join;

  if (!invite) {
    return (
      <div className="flex flex-1 items-center justify-center px-4">
        <div className="text-center">
          <div className="mx-auto mb-4 flex size-12 items-center justify-center rounded-2xl bg-secondary">
            <Compass className="size-6 text-muted-foreground" />
          </div>
          <h1 className="text-lg font-medium">{t.expired}</h1>
          <p className="mt-1.5 max-w-xs text-sm text-muted-foreground">{t.expiredHint}</p>
          <Button
            variant="outline"
            className="mt-6"
            render={<Link href="/">{MESSAGES[locale].trip.goHome}</Link>}
          />
        </div>
      </div>
    );
  }

  const vars = { trip: invite.tripName, name: invite.memberName ?? "" };
  const subtitle =
    userName !== null
      ? fill(invite.memberName ? t.subtitleInSeat : t.subtitleIn, vars)
      : fill(invite.memberName ? t.subtitleSeat : t.subtitle, vars);

  return (
    <main className="mx-auto flex w-full max-w-sm flex-1 flex-col justify-center px-4 py-10">
      <div className="mb-7 text-center">
        <p className="text-2xl font-semibold tracking-tight">
          <Wordmark />
        </p>
        <h1 className="mt-4 text-lg font-medium">{t.title}</h1>
        {/* Cuando el enlace se hizo para una persona, decir de quién es el sitio: la
            metieron en el reparto antes de que tuviera cuenta, y caer directamente en
            su columna es el sentido de invitar por correo. */}
        <p className="mt-1 text-sm text-muted-foreground">{subtitle}</p>
      </div>

      {userName !== null ? (
        <JoinButton token={token} userName={userName} />
      ) : provider ? (
        <>
          {/* Un enlace, no un formulario: la sesión la abre el proveedor y `next`
              trae de vuelta a esta misma invitación, ya con sesión. */}
          <Button
            className="h-11 w-full"
            render={
              <a href={`/api/auth/oidc?next=${encodeURIComponent(`/join/${token}`)}`}>
                {t.signInToJoin}
              </a>
            }
          />
          {enrollUrl && (
            <>
              <Button
                variant="outline"
                className="mt-3 h-11 w-full"
                render={<a href={enrollUrl}>{t.askAccount}</a>}
              />
              <p className="mt-3 text-center text-xs text-muted-foreground">
                {t.askAccountHint}
              </p>
            </>
          )}
        </>
      ) : (
        <LocalJoinForm token={token} />
      )}
    </main>
  );
}
