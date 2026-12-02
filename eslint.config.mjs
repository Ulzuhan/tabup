import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";

/**
 * Lint for what Node still does here: the browser app, the build config and the HTTP
 * suites. The server is Go (`go vet` in CI).
 *
 * The TypeScript of the retired Next server (`src/db`, the server half of `src/lib`,
 * `src/i18n/server.ts`) is not built or served any more and stays only until the legacy
 * is removed in its own change; it is ignored rather than half-linted.
 */
const LEGACY_SERVER = [
  "src/db/**",
  "src/i18n/server.ts",
  "src/lib/api-error.ts",
  "src/lib/auth.ts",
  "src/lib/authorize.ts",
  "src/lib/backchannel.ts",
  "src/lib/body.ts",
  "src/lib/errors.ts",
  "src/lib/housekeeping.ts",
  "src/lib/oidc.ts",
  "src/lib/push.ts",
  "src/lib/rates.ts",
  "src/lib/receipts.ts",
  "src/lib/request-origin.ts",
  "src/lib/store.ts",
  // Imports that legacy directly, and is replaced by Go tests of the same rule.
  "scripts/test-enlace-correo.mts",
];

export default tseslint.config(
  {
    ignores: [
      "node_modules/**",
      "internal/web/dist/**",
      "build/**",
      ".next/**",
      "docs/**",
      ...LEGACY_SERVER,
    ],
  },
  {
    files: ["src/**/*.{ts,tsx}", "vite.config.mts"],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    plugins: { "react-hooks": reactHooks },
    languageOptions: { globals: { ...globals.browser } },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_", ignoreRestSiblings: true },
      ],
      // `try { sessionStorage… } catch {}`: storage that is not there is not an error.
      "no-empty": ["error", { allowEmptyCatch: true }],
    },
  },
  {
    files: ["scripts/**/*.mjs", "deploy/**/*.mjs"],
    extends: [js.configs.recommended],
    languageOptions: { globals: { ...globals.node } },
  },
  {
    files: ["scripts/**/*.mts"],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    languageOptions: { globals: { ...globals.node } },
  },
  {
    files: ["public/sw.js"],
    extends: [js.configs.recommended],
    languageOptions: { globals: { ...globals.serviceworker } },
  }
);
