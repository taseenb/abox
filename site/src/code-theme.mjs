// The code blocks' colours: the tokens' two greys and a weight, for each theme. Only a diff's lines take a state's
// colour. Every one has 4.5:1 or more on the block's ground (tests/site.test.sh), so Expressive Code changes none.
import { readFileSync } from "node:fs";
import { SOURCE, hex } from "../../web/scripts/tokens.mjs";

const { themes } = JSON.parse(readFileSync(SOURCE, "utf8"));

/** The ground Starlight gives a block (gray-6 in the dark theme, gray-7 in the light one: theme.mjs). */
export const GROUND = { dark: "raised", light: "surface" };

function codeTheme(type) {
  const c = Object.fromEntries(Object.entries(themes[type]).map(([k, v]) => [k, hex(v)]));
  const rule = (scope, foreground, fontStyle = "") => ({ scope, settings: { foreground, fontStyle } });
  return {
    name: `abox-${type}`,
    type,
    colors: { "editor.background": c[GROUND[type]], "editor.foreground": c.ink },
    settings: [
      { settings: { foreground: c.ink, background: c[GROUND[type]] } },
      rule(["comment", "punctuation.definition.comment"], c.muted, "italic"),
      rule(["string", "punctuation", "keyword.operator", "meta.separator"], c.muted),
      rule(["keyword", "storage", "entity.name.function", "support.function", "entity.name.tag", "support.type.property-name", "punctuation.support.type.property-name"], c.ink, "bold"),
      rule(["keyword.operator"], c.muted),
      rule(["markup.inserted"], c.ok),
      rule(["markup.deleted"], c.error),
    ],
  };
}

export const expressiveCode = { themes: [codeTheme("dark"), codeTheme("light")], useStarlightUiThemeColors: true, minSyntaxHighlightingColorContrast: 0 };
