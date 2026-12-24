import { ToolHeader, useNavigation } from "../suite/ToolHeader";
import { Footer } from "@/components/footer";
import { MESSAGES } from "@/i18n/messages";
import { AccountMenu } from "@/components/account-menu";
import { Toaster } from "@/components/ui/sonner";
import { ServiceWorkerRegistrar } from "@/components/offline";
import { useEffect, useState } from "react";
import { guardSession } from "@/lib/session-cache";
import { SessionEnded } from "@/components/sync/status";
import { LOCALE_COOKIE, isLocale } from "@/i18n/config";
import { I18nProvider } from "@/i18n/provider";
import { SessionProvider, useSession } from "@/app/session";
import type { PageConfig } from "@/app/config";
import type { PageComponent } from "@/app/routes";
import { ErrorBoundary, GlobalError, PageError } from "@/app/error-page";

/**
 * The frame every page shares: what `app/layout.tsx` was under Next.
 *
 * The language, the theme and the session are resolved by Go with the request — the
 * same answers the server layout used to compute — so the header comes out with the
 * right name and the right language on the first paint, without a request of its own.
 */
export function App({ config, Page }: { config: PageConfig; Page: PageComponent }) {
  const { lang } = useNavigation();
  const locale = isLocale(lang) ? lang : "en";
  useEffect(() => {
    document.documentElement.lang = locale;
    document.title = "TabUp — " + MESSAGES[locale].demo.title;
    document.querySelector('meta[name="description"]')?.setAttribute("content", MESSAGES[locale].landing.sub);
    if (isLocale(lang)) document.cookie = LOCALE_COOKIE + "=" + lang + "; path=/; max-age=31536000; samesite=lax";
  }, [lang, locale]);
  return (
    <ErrorBoundary fallback={(reset) => <GlobalError reset={reset} />}>
      <SessionProvider initial={config.session}>
        <I18nProvider locale={locale}>
          <Frame config={{ ...config, locale }} Page={Page} />
        </I18nProvider>
      </SessionProvider>
    </ErrorBoundary>
  );
}

function Frame({ config, Page }: { config: PageConfig; Page: PageComponent }) {
  const session = useSession();
  const [ended, setEnded] = useState(false);
  const account = session.user?.id;
  useEffect(() => (account ? guardSession(account, () => setEnded(true)) : undefined), [account]);
  if (ended) return <SessionEnded />;
  return (
    <>
      <ToolHeader
        current="tabup"
        languageNote=""
        showSwitcher={config.footerLinks}
        signedIn={Boolean(session.user)}
      >
        <AccountMenu
          user={session.user}
          pendingApprovals={session.pendingApprovals}
          accountUrl={config.accountUrl}
        />
      </ToolHeader>
      <ErrorBoundary fallback={(reset) => <PageError reset={reset} />}>
        <Page config={config} />
      </ErrorBoundary>
      <Footer showLinks={config.footerLinks} />
      <Toaster position="top-center" />
      <ServiceWorkerRegistrar account={account} />
    </>
  );
}
