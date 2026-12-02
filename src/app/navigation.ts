import { useMemo } from "react";
import { useSession } from "@/app/session";

/**
 * What `next/navigation` gave the pages, without a client router.
 *
 * Every route is a page Go serves, so moving somewhere is a real navigation. `refresh`
 * meant "re-render what the server knows": the only server-side piece left is the
 * session in the header, so that is what it reloads — and not at all when the page is
 * already on its way out, since the next page will bring a fresh one anyway.
 */
let leaving = false;

export function useRouter() {
  const { refresh } = useSession();
  return useMemo(
    () => ({
      push(href: string) {
        leaving = true;
        window.location.assign(href);
      },
      replace(href: string) {
        leaving = true;
        window.location.replace(href);
      },
      refresh() {
        if (!leaving) void refresh();
      },
    }),
    [refresh]
  );
}

/** `useSearchParams().get(name)`, read once: the query cannot change without a reload. */
export function searchParam(name: string): string | null {
  return new URLSearchParams(window.location.search).get(name);
}
