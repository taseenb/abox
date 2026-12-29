// The types of tokens.mjs, for the test that renders the tokens again (src/look/tokens.test.ts).
export declare const SOURCE: string;
export declare const CSS_OUT: string;
export declare const TS_OUT: string;
export declare const THEME_KEYS: readonly string[];
export declare const AGENT_ROLES: readonly string[];
export declare function hex(value: string): string;
export declare function render(json: string): { css: string; ts: string };
