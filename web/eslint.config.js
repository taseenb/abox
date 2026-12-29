import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

export default tseslint.config(
  { ignores: ["dist", "node_modules", ".dev"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ["src/**/*.{ts,tsx}", "boxes/**/*.ts", "vite.config.ts", "boxes.config.ts"],
    languageOptions: { globals: { ...globals.browser, ...globals.node } },
    plugins: { "react-hooks": reactHooks },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "@typescript-eslint/consistent-type-imports": ["error", { fixStyle: "inline-type-imports" }],
      // the API contract is a file of the runner: types only, never a value
      "@typescript-eslint/no-restricted-imports": ["error", { paths: [{ name: "@api/types", allowTypeImports: true, message: "import it with `import type`" }] }],
    },
  },
  { files: ["scripts/**/*.mjs", "dev/**/*.mjs", "eslint.config.js"], languageOptions: { globals: globals.node } },
  // the page kit: a classic script an extension's page loads, no build
  { files: ["public/kit/**/*.js"], languageOptions: { sourceType: "script", globals: globals.browser } },
  // the page kit's stub: a module a page's tests import in Node (vitest); a rest sibling drops the fields it names
  {
    files: ["kit/**/*.js"],
    languageOptions: { globals: globals.node },
    rules: { "@typescript-eslint/no-unused-vars": ["error", { ignoreRestSiblings: true }] },
  },
);
