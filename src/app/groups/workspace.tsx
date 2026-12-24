import { useCallback, useEffect, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Users, Archive, Repeat2, LockKeyhole, Plus } from "lucide-react";
import { useT } from "./i18n";
import type { Tab } from "./model";
import { HideAmounts, CurrentTime } from "./ui";
import "./workspace.css";

// Only view settings are stored on this device. Never persist names, searches,
// amounts or a copy of the groups. Each account gets its own display choices.
export function useDisplay<T extends string>(
  userID: string,
  name: string,
  values: readonly T[],
  initial: T,
) {
  const key = "tabup.display." + userID + "." + name;
  const read = useCallback(() => {
    try {
      const value = localStorage.getItem(key) as T | null;
      if (value && values.includes(value)) return value;
    } catch {
      /* Storage can be disabled. */
    }
    return initial;
  }, [key, values, initial]);
  const [value, change] = useState<T>(read);
  useEffect(() => {
    const sync = (e: StorageEvent) => {
      if (e.key === key || e.key === null) change(read());
    };
    window.addEventListener("storage", sync);
    return () => window.removeEventListener("storage", sync);
  }, [key, read]);
  const store = (next: T) => {
    change(next);
    try {
      localStorage.setItem(key, next);
    } catch {
      /* In memory for this visit. */
    }
  };
  return [value, store] as const;
}

const privacy = ["on", "off"] as const;
export function useAmountMask(userID: string) {
  const [mask, set] = useDisplay(userID, "mask", privacy, "off");
  return {
    hidden: mask === "on",
    toggle: () => set(mask === "on" ? "off" : "on"),
  };
}

const destinations = [
  { key: "groups", icon: Users, href: "/" },
  { key: "archive", icon: Archive, href: "/?section=archive" },
  { key: "fixed", icon: Repeat2, href: "/recurring" },
] as const;

type NavProps = { tab: Tab; change?: (tab: "groups" | "archive") => void };
function Sections({ tab, change }: NavProps) {
  const t = useT();
  return (
    <nav className="sections" aria-label={t("actions")}>
      {destinations.map(({ key, icon: Icon, href }) => (
        <a
          key={key}
          data-tab={key}
          href={href}
          aria-current={tab === key ? "page" : undefined}
          onClick={(e) => {
            if (
              key === "fixed" ||
              !change ||
              e.metaKey ||
              e.ctrlKey ||
              e.shiftKey ||
              e.altKey ||
              e.button !== 0
            )
              return;
            e.preventDefault();
            change(key);
          }}
        >
          <Icon aria-hidden size={16} />
          {t(key)}
          {key === "fixed" && (
            <LockKeyhole aria-hidden size={12} className="lock" />
          )}
        </a>
      ))}
    </nav>
  );
}

// The shared KaiCorp header is vendored. Fill its existing middle slot
// without changing its language, appearance or account controls.
export function Workspace({
  tab,
  change,
  hidden,
  children,
}: NavProps & { hidden: boolean; children: ReactNode }) {
  const t = useT();
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60000);
    return () => clearInterval(timer);
  }, []);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const mount = useCallback((root: HTMLDivElement | null) => {
    if (root) setSlot(document.querySelector<HTMLElement>("#app .kn .kn-mid"));
  }, []);
  return (
    <CurrentTime.Provider value={now}>
      <HideAmounts.Provider value={hidden}>
        <div ref={mount} className="tu-groups">
          <a href="#main" className="skip">
            {t("skip")}
          </a>
          {slot &&
            createPortal(
              <div className="tu-sections">
                <Sections tab={tab} change={change} />
              </div>,
              slot,
            )}
          {children}
          <div className="bottom-nav">
            <Sections tab={tab} change={change} />
          </div>
        </div>
      </HideAmounts.Provider>
    </CurrentTime.Provider>
  );
}

export function NewButton({
  onClick,
  fixed = false,
}: {
  onClick: () => void;
  fixed?: boolean;
}) {
  const t = useT();
  const label = t(fixed ? "newFixed" : "newGroup");
  return (
    <button
      type="button"
      className="primary new-button"
      data-action="new"
      title={label}
      onClick={onClick}
    >
      <Plus size={19} strokeWidth={2.3} />
      <span className="create-name">{label}</span>
      <span className="create-short">
        {t("addShort")}
        <span className="sr-only"> · {label}</span>
      </span>
    </button>
  );
}
