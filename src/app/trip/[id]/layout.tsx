import type { Metadata } from "next";

/**
 * Never in a search index: A trip belongs to its members and to nobody else.
 * `robots.txt` disallows this prefix as well — two layers, because a crawler
 * that indexes one of these publishes something private.
 *
 * It lives in a layout because the page itself is a client component, and those
 * cannot export metadata.
 */
export const metadata: Metadata = {
  robots: { index: false, follow: false },
};

export default function TripLayout({ children }: { children: React.ReactNode }) {
  return children;
}
