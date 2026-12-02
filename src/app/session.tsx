import { createContext, useCallback, useContext, useMemo, useState } from "react";
import type { Session } from "@/app/config";

/**
 * Who is signed in, for the header and the settings page.
 *
 * Go resolves it with the page, so the first paint already carries the name. It only
 * changes when somebody edits their own profile: under Next that was `router.refresh()`
 * re-rendering the layout on the server; here `refresh` asks `/api/auth/me` for the same
 * answer and the header follows.
 */
interface SessionContextValue extends Session {
  refresh: () => Promise<void>;
}

const SessionContext = createContext<SessionContextValue>({
  user: null,
  pendingApprovals: 0,
  refresh: async () => {},
});

export function SessionProvider({ initial, children }: { initial: Session; children: React.ReactNode }) {
  const [session, setSession] = useState<Session>(initial);

  const refresh = useCallback(async () => {
    try {
      const res = await fetch("/api/auth/me");
      if (!res.ok) return;
      const data = await res.json();
      setSession({ user: data.user ?? null, pendingApprovals: data.pendingApprovals ?? 0 });
    } catch {
      // Offline: the header keeps what it had, which is what a failed refresh did.
    }
  }, []);

  const value = useMemo(() => ({ ...session, refresh }), [session, refresh]);
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionContextValue {
  return useContext(SessionContext);
}
