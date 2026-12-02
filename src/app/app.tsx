import { KaiCorpFooter } from "@/components/kaicorp-footer";
import { KaiCorpHeader } from "@/components/kaicorp-header";
import { AccountMenu } from "@/components/account-menu";
import { Toaster } from "@/components/ui/sonner";
import { ServiceWorkerRegistrar } from "@/components/offline";
import { I18nProvider } from "@/i18n/provider";
import { ThemeSync } from "@/components/theme";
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
  return (
    <ErrorBoundary fallback={(reset) => <GlobalError reset={reset} />}>
      <SessionProvider initial={config.session}>
        <I18nProvider locale={config.locale}>
          <Frame config={config} Page={Page} />
        </I18nProvider>
      </SessionProvider>
    </ErrorBoundary>
  );
}

function Frame({ config, Page }: { config: PageConfig; Page: PageComponent }) {
  const session = useSession();
  return (
    <>
      <KaiCorpHeader
        app="TabUp"
        current="tabup"
        showSwitcher={config.footerLinks}
        signedIn={Boolean(session.user)}
      >
        <AccountMenu
          user={session.user}
          pendingApprovals={session.pendingApprovals}
          accountUrl={config.accountUrl}
        />
      </KaiCorpHeader>
      <ErrorBoundary fallback={(reset) => <PageError reset={reset} />}>
        <Page config={config} />
      </ErrorBoundary>
      <KaiCorpFooter current="tabup" showLinks={config.footerLinks} />
      <Toaster position="top-center" />
      <ServiceWorkerRegistrar />
      <ThemeSync />
    </>
  );
}
