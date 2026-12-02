import type { ComponentType } from "react";
import type { PageConfig, PageName } from "@/app/config";
import { useSession } from "@/app/session";

/**
 * One explicit page per route Go serves, each in its own chunk.
 *
 * A stranger opening the landing should not download the trip screen, its dialogs and
 * the QR encoder. The chunk is loaded BEFORE React first renders (see main.tsx), so the
 * page Go already painted stays on screen until its replacement is ready — there is no
 * loading state in between.
 */
export type PageComponent = ComponentType<{ config: PageConfig }>;

export async function loadPage(name: PageName): Promise<PageComponent> {
  switch (name) {
    case "landing": {
      const { Landing } = await import("@/components/landing");
      return function LandingPage({ config }) {
        return (
          <Landing
            locale={config.locale}
            enrollUrl={config.provider ? config.enrollUrl : "/login?new=1"}
            accountSessionUrl={config.provider ? config.sessionUrl : null}
          />
        );
      };
    }
    case "trips": {
      const { TripsView } = await import("@/app/trips-view");
      return function TripsPage() {
        return <TripsView />;
      };
    }
    case "login": {
      const { LocalLoginForm } = await import("@/app/login/local-form");
      return function LoginPage() {
        return <LocalLoginForm />;
      };
    }
    case "settings": {
      const { SettingsForm } = await import("@/app/settings/settings-form");
      return function SettingsPage({ config }) {
        const { user } = useSession();
        // Go only serves this page with a session; the guard is for the moment after the
        // account is closed, when there is nobody left to show settings for.
        if (!user) return null;
        return (
          <SettingsForm user={user} accountUrl={config.accountUrl} providerAccounts={config.provider} />
        );
      };
    }
    case "admin": {
      const { AdminPanel } = await import("@/app/admin/admin-panel");
      return function AdminPage() {
        return <AdminPanel />;
      };
    }
    case "recurring": {
      const { default: RecurringPage } = await import("@/app/recurring/recurring-page");
      return function Recurring() {
        return <RecurringPage />;
      };
    }
    case "trip": {
      const { default: TripPage } = await import("@/app/trip/trip-page");
      return function Trip({ config }) {
        return <TripPage id={config.tripId} />;
      };
    }
    case "print": {
      const { default: PrintPage } = await import("@/app/trip/print-page");
      return function Print({ config }) {
        return <PrintPage id={config.tripId} />;
      };
    }
    case "join": {
      const { JoinPage } = await import("@/app/join/join-page");
      return function Join({ config }) {
        const { user } = useSession();
        return (
          <JoinPage
            token={config.token}
            invite={config.invite}
            userName={user?.name ?? null}
            provider={config.provider}
            enrollUrl={config.provider ? config.enrollUrl : null}
          />
        );
      };
    }
    case "reset": {
      const { default: ResetPage } = await import("@/app/reset/reset-page");
      return function Reset({ config }) {
        return <ResetPage token={config.token} />;
      };
    }
    default: {
      const { NotFound } = await import("@/app/not-found");
      return function Missing() {
        return <NotFound />;
      };
    }
  }
}
