import type { Role as Agent } from "@brand/atlas/data.ts";

/** The four roles of `brand/roles.json`. */
export type Role = Exclude<Agent, "explorer">;

/**
 * Every word of the page: the header, the hero, the figures' labels and the footer here, the eight sections in
 * `copy-sections.ts`. The sections and parts hold none, so a change of wording touches these two files only, and the
 * gate reads the words from the built page. A `Rich` text is plain strings, `{ code }` runs, `{ strong }` runs and
 * `{ role }` runs (a role's square and its name, `brand/roles.json`'s).
 */
export type Rich = readonly (string | { code: string } | { role: Role } | { strong: string })[];

/** The page's harnesses in the order of the switch: first the one that shows until a reader chooses. */
export const HARNESSES = ["opencode", "claude-code"] as const;

export const copy = {
  /** The page for an address that the site does not have (404.html), in both of its parts. */
  missing: {
    title: "Page not found",
    text: "There is nothing at this address. The page may have moved.",
    home: "Go to the home page",
    docs: "Read the docs",
  },
  title: "abox \u00b7 Give your agents a box.",
  /** The social card's line (brand/voice.md, "Taglines"), under the wordmark when the build draws the card. */
  card: "Issue in. Draft pull request out.",
  description: "abox brings the coding agents you already use, Claude or OpenCode, to any computer or VM running Ubuntu or Debian. Hand over an issue, or drive the harness yourself.",
  skip: "Skip to content",
  home: "abox, to the top",
  menu: "Menu",
  nav: { main: "Main", footer: "Footer" },
  theme: { system: "Theme: system", light: "Theme: light", dark: "Theme: dark" },
  /** The switch of the harness that the page shows. */
  harness: { label: "Your harness" },
  copyButton: { copy: "Copy", copied: "Copied" },
  hero: {
    headline: "Give your agents a box.",
    sub: [
      "Bring the harness you already use, Claude or OpenCode, to any computer or VM running Ubuntu or Debian. Comment ",
      { code: "/abox" },
      " on a GitHub issue and get a draft pull request, or open the same harness on the box and work there yourself.",
    ] as Rich,
    install: "Install a box",
    docs: "Read the docs",
  },
  /** The eight sections after the hero: their anchors and names (their words: `copy-sections.ts`). */
  sections: [
    { id: "how", name: "How it works" },
    { id: "autonomous", name: "Autonomous run" },
    { id: "direct", name: "Direct mode" },
    { id: "boxes", name: "Your boxes" },
    { id: "why", name: "Why now" },
    { id: "control", name: "Security & Control" },
    { id: "quickstart", name: "Quickstart" },
    { id: "faq", name: "FAQ" },
  ],
  /** What each figure shows, for a reader who does not see it. */
  figures: {
    hero: "A box with a lane for each run. In each lane is the code of one repository, at the agent that works on it: the triager, the lead, the builder or the reviewer. One run waits and one is blocked. Issues come in from GitHub on one side, and draft pull requests go out to it on the other. A person's session is apart from the lanes.",
    autonomous: "Autonomous mode. A comment on a GitHub issue starts a run in its lane on the box. The agents work on the code one after the other, and a draft pull request goes to GitHub.",
    direct: "Direct mode. A laptop is joined to a terminal on the box, where the harness works on the code. A request goes to an outside service through the secrets proxy.",
    how: "One run in its lane. The code moves from the triager to the lead, who hands a note to a fresh lead, then to the builder and the reviewer. agentd runs the tests and scans the change for secrets, and a draft pull request goes to GitHub.",
    session: "A person's own session, on one line. The laptop is joined to a terminal on the box, where the harness works on the code. A request leaves with an empty place for a secret. The secrets proxy puts the secret in and sends the request to its service. The answer comes back with no secret.",
    boxes: "A laptop in the middle, joined by a line to each of three boxes: a VM on the laptop, a PC on the local network and a virtual server in the cloud. Each box shows its projects and repositories, and the agent that works on each.",
    control: "The builder's request leaves its lane with an empty place for a secret. The secrets proxy, at the end of the lane, puts the secret in and sends the request to its service. The answer comes back with no secret.",
  },
  footer: {
    tagline: "Give your agents a box.",
    docs: ["The docs ship with abox. Run ", { code: "abox docs" }, " to read them on your computer."] as Rich,
    /** After the status (config.status: the label and the release) when it is shown. */
    status: "Self-hosted. No telemetry. Open source, under the Apache License 2.0.",
    /** The footnote, last on the page. */
    footnote: "abox is not made or endorsed by the makers of Claude, Codex, DeepSeek Harness or OpenCode. Their names are theirs. The same is true of GitHub.",
    fonts: {
      before: "The fonts are ",
      after: ", under the SIL Open Font License 1.1.",
      families: [
        { name: "Geist", licence: "/licenses/OFL-geist.txt" },
        { name: "Geist Mono", licence: "/licenses/OFL-geist-mono.txt" },
      ],
    },
  },
} as const;
