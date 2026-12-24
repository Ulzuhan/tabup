import { DEFAULT_LOCALE, isLocale, type Locale } from "@/i18n/config";
import type { SessionUser } from "@/components/account-menu";

/**
 * What a page knows before it has asked the API anything, as Go wrote it on `#app`.
 *
 * Under Next these were server components reading cookies and the database; here the
 * same answers arrive as data attributes, resolved by Go for this request. Nothing in
 * them is secret from the person who loads the page: it is their own session and what
 * the page would otherwise have rendered.
 */
export type PageName =
  | "landing"
  | "trips"
  | "login"
  | "settings"
  | "admin"
  | "recurring"
  | "trip"
  | "print"
  | "join"
  | "reset"
  | "notfound";

export interface Session {
  user: (SessionUser & ProfileFields) | null;
  pendingApprovals: number;
}

/** The rest of `publicUser`, which the settings form starts from. */
export interface ProfileFields {
  emoji: string | null;
  defaultCurrency: string;
  payTo: string | null;
  notifyExpenses: boolean;
  notifyComments: boolean;
  notifySettlements: boolean;
}

export interface Invite {
  tripName: string;
  memberName: string | null;
  expiresAt?: number;
  balance?: number;
  currency?: string;
  alreadySeated?: boolean;
}

export interface PageConfig {
  page: PageName;
  locale: Locale;
  session: Session;
  /** The provider's account page, when the deployment publishes one. */
  accountUrl: string | null;
  /** The provider's session probe, for the landing; only with a provider. */
  sessionUrl: string | null;
  /** Where to ask for an account at the provider; only with a provider. */
  enrollUrl: string | null;
  /** Whether accounts belong to an identity provider. */
  provider: boolean;
  /** KAICORP_FOOTER_LINKS: the app switcher and the footer's links. */
  footerLinks: boolean;
  tripId: string;
  token: string;
  invite: Invite | null;
}

const PAGES: readonly PageName[] = [
  "landing",
  "trips",
  "login",
  "settings",
  "admin",
  "recurring",
  "trip",
  "print",
  "join",
  "reset",
  "notfound",
];

function json<T>(raw: string | undefined, fallback: T): T {
  if (!raw) return fallback;
  try {
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

export function readPageConfig(root: HTMLElement): PageConfig {
  const d = root.dataset;
  const page = PAGES.includes(d.page as PageName) ? (d.page as PageName) : "notfound";
  const lang = document.documentElement.lang;
  const session = json<Session>(d.session, { user: null, pendingApprovals: 0 });
  return {
    page,
    locale: isLocale(lang) ? lang : DEFAULT_LOCALE,
    session: { user: session.user ?? null, pendingApprovals: session.pendingApprovals ?? 0 },
    accountUrl: d.accountUrl || null,
    sessionUrl: d.sessionUrl || null,
    enrollUrl: d.enrollUrl || null,
    provider: d.provider === "on",
    footerLinks: d.footerLinks === "on",
    tripId: d.tripId ?? "",
    token: d.token ?? "",
    invite: json<Invite | null>(d.invite, null),
  };
}
