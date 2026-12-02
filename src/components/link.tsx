/**
 * The link the shared KaiCorp chrome and the pages import.
 *
 * Under Next this was `next/link`; with Go serving every page there is no client router
 * to hand a navigation to, so it is a plain anchor. `prefetch` is accepted and dropped
 * so call sites written for Next keep compiling — the import line is the only thing that
 * differs between the Next and the React+Vite copies of the generated components.
 */
type LinkProps = React.ComponentPropsWithRef<"a"> & { href: string; prefetch?: boolean };

export default function Link({ prefetch: _prefetch, ...props }: LinkProps) {
  return <a {...props} />;
}
