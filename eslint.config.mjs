import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";

/**
 * Lint for what Node still does here: the browser app, the build config and the HTTP
 * suites. The server is Go (`go vet` in CI).
 */
export default tseslint.config(
  {
    ignores: [
      "node_modules/**",
      "internal/web/dist/**",
      "build/**",
      ".next/**",
      "docs/**",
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
