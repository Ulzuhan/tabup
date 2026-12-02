import { Component, useEffect } from "react";
import { AlertTriangle, RotateCcw } from "lucide-react";
import Link from "@/components/link";
import { useLocale } from "@/i18n/provider";
import { Button } from "@/components/ui/button";

/**
 * What Next's `error.tsx` and `global-error.tsx` did, for a React app with no framework
 * around it: a boundary per level. A page that throws gets the 500 screen inside the
 * header and footer; if the frame itself throws, the bare one below, styled inline
 * because by then nothing else can be trusted to have loaded.
 */
interface BoundaryProps {
  fallback: (reset: () => void, error: Error) => React.ReactNode;
  children: React.ReactNode;
}

export class ErrorBoundary extends Component<BoundaryProps, { error: Error | null }> {
  state: { error: Error | null } = { error: null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  reset = () => this.setState({ error: null });

  render() {
    if (this.state.error) return this.props.fallback(this.reset, this.state.error);
    return this.props.children;
  }
}

export function PageError({ reset }: { reset: () => void }) {
  const locale = useLocale();
  const isEs = locale === "es";

  useEffect(() => {
    console.error("TabUp error: a page failed to render");
  }, []);

  return (
    <div className="flex flex-1 items-center justify-center px-4 py-16">
      <div className="text-center">
        <div className="mx-auto mb-5 flex size-14 items-center justify-center rounded-2xl bg-secondary">
          <AlertTriangle className="size-7 text-muted-foreground" aria-hidden="true" />
        </div>

        <p className="text-sm font-medium tracking-wider text-muted-foreground uppercase">500</p>
        <h1 className="mt-1 text-xl font-semibold tracking-tight">
          {isEs ? "Algo ha fallado" : "Something went wrong"}
        </h1>
        <p className="mx-auto mt-2 max-w-xs text-sm text-muted-foreground">
          {isEs
            ? "No se ha podido cargar esta página ahora mismo."
            : "This page could not be loaded right now."}
        </p>

        <div className="mt-7 flex justify-center gap-3">
          <Button onClick={reset}>
            <RotateCcw className="size-4" />
            {isEs ? "Reintentar" : "Try again"}
          </Button>
          <Button variant="outline" render={<Link href="/">{isEs ? "Ir al inicio" : "Go home"}</Link>} />
        </div>
      </div>
    </div>
  );
}

export function GlobalError({ reset }: { reset: () => void }) {
  return (
    <div
      style={{
        position: "fixed",
        inset: 0,
        minHeight: "100vh",
        display: "grid",
        placeItems: "center",
        background: "#141520",
        color: "#f4f6fb",
        fontFamily: "system-ui, sans-serif",
        padding: "2rem",
      }}
    >
      <main style={{ maxWidth: "24rem", textAlign: "center" }}>
        <p style={{ fontSize: "0.85rem", letterSpacing: "0.08em", textTransform: "uppercase", opacity: 0.65 }}>
          500
        </p>
        <h1 style={{ fontSize: "1.35rem", fontWeight: 600, margin: "0.4rem 0 0.6rem" }}>
          Something went wrong
        </h1>
        <p style={{ fontSize: "0.95rem", opacity: 0.78, margin: "0 0 1.5rem" }}>
          An unexpected error occurred while loading TabUp.
        </p>
        <div style={{ display: "flex", gap: "0.75rem", justifyContent: "center" }}>
          <button
            type="button"
            onClick={reset}
            style={{
              padding: "0.6rem 1.1rem",
              borderRadius: "0.6rem",
              border: "none",
              background: "#45e0f5",
              color: "#05070d",
              fontWeight: 600,
              cursor: "pointer",
            }}
          >
            Try again
          </button>
          <a
            href="/"
            style={{
              padding: "0.6rem 1.1rem",
              borderRadius: "0.6rem",
              border: "1px solid rgba(255,255,255,0.2)",
              color: "#f4f6fb",
              textDecoration: "none",
            }}
          >
            Go home
          </a>
        </div>
      </main>
    </div>
  );
}
