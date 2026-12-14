"use client";

import { Monitor, Moon, Sun } from "lucide-react";
import { useT } from "@/i18n/provider";
import {
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
} from "@/components/ui/dropdown-menu";
import type { Theme } from "@/lib/theme";

// The shared navigation synchronizes the cookie, theme classes and system setting.
export function setTheme(theme: Theme) {
  document.dispatchEvent(new CustomEvent("kc:set-theme", { detail: theme }));
}

/** The picker, dropped into whichever menu is to hand — same shape as the language one. */
export function ThemeItems() {
  const t = useT();

  const options = [
    { value: "system", label: t("theme.system"), icon: Monitor },
    { value: "light", label: t("theme.light"), icon: Sun },
    { value: "dark", label: t("theme.dark"), icon: Moon },
  ] as const;

  // Wrapped in a group because the label *is* a group label: Base UI refuses to render
  // one outside a group, and does it as a production error code rather than a sentence.
  return (
    <DropdownMenuGroup>
      <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
        {t("theme.title")}
      </DropdownMenuLabel>
      {options.map((option) => (
        <DropdownMenuItem key={option.value} onClick={() => setTheme(option.value)}>
          <option.icon className="size-4" />
          {option.label}
        </DropdownMenuItem>
      ))}
    </DropdownMenuGroup>
  );
}
