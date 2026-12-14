"use client";

import { UserCheck } from "lucide-react";
import { SignIn, useNavigation } from "../suite/ToolHeader";
import { KaiCorpAccountMenu, KaiCorpMenuItem } from "@/components/kaicorp-account-menu";
import { clearSessionCache } from "@/lib/session-cache";

export interface SessionUser {
  id: string;
  email: string;
  name: string;
  plan: string;
  admin?: boolean;
  /** Del perfil: con la que se abre el formulario de crear grupo. Ver /settings. */
  defaultCurrency?: string;
  /** Del perfil: la cara elegida, que también se lleva puesta en la cabecera. */
  emoji?: string | null;
}

export function AccountMenu({
  user,
  pendingApprovals = 0,
  accountUrl = null,
}: {
  user: SessionUser | null;
  pendingApprovals?: number;
  /** La página de la cuenta en el proveedor, cuando quien despliega la publica. */
  accountUrl?: string | null;
}) {
  const { text, labels } = useNavigation();
  if (!user) return <SignIn href="/login" />;

  return (
    <KaiCorpAccountMenu
      email={user.email}
      name={user.name}
      emoji={user.emoji}
      settingsHref="/settings"
      accountUrl={accountUrl}
      beforeSignOut={clearSessionCache}
      labels={labels}
      extra={
        user.admin ? (
          <KaiCorpMenuItem href="/admin">
            <UserCheck className="size-4" />
            {text("admin")}
            {pendingApprovals > 0 && (
              <span
                className="ml-auto flex size-5 items-center justify-center rounded-full text-[11px] font-semibold"
                style={{ background: "var(--kc-accent)", color: "var(--kc-accent-ink)" }}
              >
                {pendingApprovals}
              </span>
            )}
          </KaiCorpMenuItem>
        ) : null
      }
    />
  );
}
