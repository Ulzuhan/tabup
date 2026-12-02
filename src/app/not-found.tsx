import { Compass } from "lucide-react";
import Link from "@/components/link";
import { useLocale } from "@/i18n/provider";
import { MESSAGES } from "@/i18n/messages";
import { Button } from "@/components/ui/button";

/**
 * The page for a URL that does not exist.
 *
 * Go answers it with a real 404 and this same markup already in the HTML; React draws it
 * again over that once it loads, so the header gets its menu back.
 */
export function NotFound() {
  const t = MESSAGES[useLocale()];

  return (
    <div className="flex flex-1 items-center justify-center px-4 py-16">
      <div className="text-center">
        <div className="mx-auto mb-5 flex size-14 items-center justify-center rounded-2xl bg-secondary">
          <Compass className="size-7 text-muted-foreground" />
        </div>

        <p className="text-sm font-medium tracking-wider text-muted-foreground uppercase">404</p>
        <h1 className="mt-1 text-xl font-semibold tracking-tight">{t.notFound.title}</h1>
        <p className="mx-auto mt-2 max-w-xs text-sm text-muted-foreground">
          {t.notFound.hint}
        </p>

        <Button className="mt-7" render={<Link href="/">{t.notFound.home}</Link>} />
      </div>
    </div>
  );
}
