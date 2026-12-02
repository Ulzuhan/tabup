import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { defineConfig, type Plugin } from "vite";
import { MESSAGES } from "./src/i18n/messages";

const here = (path: string) => fileURLToPath(new URL(path, import.meta.url));

/**
 * The strings of the pages Go renders by itself, from the one table there is.
 *
 * Go writes the landing, the invitation page and the not-found page without React —
 * the landing has to work with no JavaScript at all, and the invitation has to name the
 * group in the HTML — and those pages speak both languages. Copying the sentences into
 * Go would be a second table that drifts; this writes the first one where Go embeds it.
 * The file is committed, so the binary builds without Node, and CI fails if a build
 * would change it.
 */
function messagesForGo(): Plugin {
  return {
    name: "tabup:messages-for-go",
    buildStart() {
      const path = here("./internal/web/messages.json");
      const json = `${JSON.stringify(MESSAGES, null, 2)}\n`;
      let current = "";
      try {
        current = readFileSync(path, "utf8");
      } catch {
        // First build: there is nothing to compare with.
      }
      if (current !== json) writeFileSync(path, json);
    },
  };
}

/**
 * `go:embed all:dist` needs the directory to exist even before the first build, so the
 * placeholder that keeps it in git is put back after `emptyOutDir` removes it.
 */
function keepPlaceholder(): Plugin {
  return {
    name: "tabup:keep-dist-placeholder",
    closeBundle() {
      writeFileSync(here("./internal/web/dist/.gitkeep"), "");
    },
  };
}

// Go owns the HTML and the routes; Vite only compiles what the browser loads. The page
// to mount and what it needs from the deployment arrive as data attributes on `#app`,
// written by Go at request time.
export default defineConfig({
  publicDir: "public",
  resolve: { alias: { "@": here("./src") } },
  plugins: [messagesForGo(), keepPlaceholder()],
  build: {
    outDir: "internal/web/dist",
    emptyOutDir: true,
    // Go reads the hashed names from here instead of guessing them.
    manifest: true,
    // Fonts and images stay files: a `data:` URL would be one more thing the CSP has to
    // allow, and would make every stylesheet heavier for nothing.
    assetsInlineLimit: 0,
    rollupOptions: {
      input: "src/main.tsx",
      // `"use client"` at the top of the shared components (and of some libraries) meant
      // something to Next; to a plain bundle it is an inert string, which is all this says.
      onwarn(warning, warn) {
        if (warning.code === "MODULE_LEVEL_DIRECTIVE") return;
        warn(warning);
      },
    },
  },
});
