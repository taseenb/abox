import type { HARNESSES, Rich } from "./copy.ts";

/**
 * The eight sections' words: "What is abox" is the lede of "How
 * it works", "Problems solved" the table of "Why now", "Philosophy" and "Security" one section, "Security & Control". A role is a
 * `{ role }` run, its square and its name (`brand/roles.json`'s), with the article in the sentence. A section's `label`
 * is its name, shown small above the headline; a section with no headline of its own has none, and its name is the
 * headline.
 */
export interface Point {
  lead: string;
  text: Rich;
}

/** The boxes that one laptop reaches. */
export const boxes = {
  label: "Your boxes",
  title: "One laptop. As many boxes as you need.",
  body: [
    ["A box can be a VM on your laptop, a PC on your LAN or a virtual server in the cloud. Each one has its own projects, repositories, keys and limits, and you reach them all from the same CLI or web client. Close the laptop, and a box on your LAN or in the cloud keeps working."],
  ] as Rich[],
};

export const why = {
  label: "Why now",
  title: "The agents got good. The hard part moved.",
  body: [
    ["Coding agents can take real issues now. Running them is the work that is left. They need a computer that stays on, a distance from your credentials, a limit on what they spend and a record of what they did."],
    ["On your own laptop, an agent has your files and keys in reach. abox gives it a place of its own, in both modes."],
  ] as Rich[],
  /** "Problems solved": the problem and what abox does. */
  problems: {
    title: "Problems solved",
    head: ["The problem", "What abox does"],
    rows: [
      [["An agent on your laptop has access to your user folder and terminal."], ["The agent works on the box, away from your user folder. Its own account has no GitHub credential."]],
      [["An agent with your GitHub access can push to any branch."], ["The agents cannot push. agentd, the box's daemon, tests and scans the change, then opens a draft pull request."]],
      [["A long run can spend without limit."], ["A limit per run and a limit per day, 2 and 15 US dollars by default. A run's comments show what the task has cost so far."]],
      [["A stuck agent holds everything up."], ["A turn that is silent for 10 minutes is interrupted and nudged once. Then the run is blocked, and the comment says why."]],
      [["Setting this up by hand takes days."], ["One command installs the box. ", { code: "abox doctor" }, " proves that it works."]],
    ] as Rich[][],
  },
};

/** A step of "Autonomous run". */
export interface Step {
  text: Rich;
}

/** A step of "Direct mode": what it does, and its command, the same for every harness or one for each. */
export type DirectStep = Point & ({ code: readonly string[] } | { byHarness: Record<(typeof HARNESSES)[number], readonly string[]> });

export const how = {
  label: "How it works",
  title: "Your coding agents, on a computer of their own.",
  /** For a reader who has never heard of abox: what it is, then what it solves, how easy it is and how it bends (the points). */
  lede: [
    ["abox turns a computer or a VM running Ubuntu or Debian into a box for coding agents. Claude, OpenCode or both work there, on your GitHub repositories."],
  ] as Rich[],
  points: [
    { lead: "Away from your files.", text: ["On your laptop, an agent can reach everything that you can. On a box, it works away from your files and your logins."] },
    { lead: "At work while you are not.", text: ["Hand over a few issues and close the laptop. A box on your LAN or in the cloud keeps working."] },
    { lead: "Easy to start.", text: ["One command on your laptop installs a box. After that, a comment on an issue starts the work."] },
    { lead: "Yours to shape.", text: ["Bring your own harness, with API keys or a subscription that you already pay for. Run one box or several. Hand over a task, or take the keyboard."] },
  ] as Point[],
  /** The two modes, side by side at the same weight: the same three points for each (brand/voice.md, "The two modes"). */
  modes: [
    {
      figure: "autonomous",
      title: "Autonomous mode",
      text: ["You hand over a task, or ten. Your harness works on several at the same time, with nobody at the keyboard."],
      points: [
        { lead: "Starts with", text: [{ code: "/abox" }, " on a GitHub issue."] },
        { lead: "Ends with", text: ["a draft pull request, tested and scanned by the box."] },
        { lead: "Good for", text: ["work that you can describe and leave."] },
      ],
    },
    {
      figure: "direct",
      title: "Direct mode (aka vibe coding)",
      text: ["You drive the same harness yourself, in your terminal. It works on the box."],
      points: [
        { lead: "Starts with", text: [{ code: "abox opencode" }, " or ", { code: "abox claude" }, "."] },
        { lead: "Ends with", text: [{ code: "abox push --pr" }, " and a draft pull request."] },
        { lead: "Good for", text: ["work that you want to shape as you go."] },
      ],
    },
  ] as { figure: "autonomous" | "direct"; title: string; text: Rich; points: Point[] }[],
};

/** One run from the issue to the draft pull request (its headline is about the agents, never about abox), then many runs at the same time. */
export const autonomous = {
  label: "Autonomous run",
  title: "Follow your agents from issue to pull request.",
  body: [
    ["One issue, one run. Your harness, Claude or OpenCode, does the work, and abox gives each of its agents a role."],
    ["Watch it in the web UI (", { code: "abox web" }, ") or follow it with ", { code: "abox status" }, "."],
  ] as Rich[],
  /** Before a step's number, the name of the button that takes the figure to it. */
  show: "Show step",
  steps: [
    { text: [{ strong: "You" }, " comment ", { code: "/abox" }, " on an issue. Only a person on the box's people list can start work."] },
    { text: ["The ", { role: "triage" }, " reads the issue and touches nothing. It returns a plan, or questions for you."] },
    { text: ["The ", { role: "lead" }, " has no editing tool. It hands the work to the ", { role: "builder" }, ", who edits the code and runs the tests."] },
    { text: ["The ", { role: "reviewer" }, ' reads the diff and edits nothing. On "changes requested", the ', { role: "builder" }, " goes again."] },
    { text: [{ strong: "agentd" }, " runs your tests, scans the added lines for secrets, pushes the branch and opens the draft pull request."] },
    { text: [{ strong: "You" }, " review and merge. A new ", { code: "/abox" }, " comment on the pull request starts a correction: one more commit, never a force-push."] },
  ] as Step[],
  /** The two numbers are the code's (tests/website.test.sh). */
  parallel: {
    title: "Parallel runs",
    points: [
      { lead: "Start several at once.", text: ["Comment ", { code: "/abox" }, " on one issue or on ten. Each one gets a run of its own, in any of your repositories."] },
      { lead: "As many as the box can carry.", text: ["abox reads the box's cores, memory and disk space, and sets how many runs go at the same time, up to 16. A larger box carries more."] },
      { lead: "Each on its own.", text: ["Each run has its own branch and its own copy of the code. A repository has one run at a time, or up to 4 when you allow it and they change different files."] },
      { lead: "The rest wait in line.", text: ["When the box is full, a new task waits. It starts by itself as soon as there is room."] },
    ] as Point[],
  },
  /** One task over several sessions. The number is the code's (tests/website.test.sh). */
  long: {
    title: "Multi-session runs for your longest tasks",
    points: [
      { lead: "It hands off.", text: ["Before its session is too full, the ", { role: "lead" }, " writes down what is done, what comes next and what to avoid. A fresh session goes on from there."] },
      { lead: "Your tests run in between.", text: ["A fresh session starts with their result."] },
      { lead: "It stays one task.", text: ["One branch and one budget, over up to 50 sessions."] },
      { lead: "You can step in.", text: [{ code: "/abox pause" }, " hands off and stops. ", { code: "/abox resume" }, " goes on, or takes a new direction."] },
    ] as Point[],
  },
};

export const quickstart = {
  label: "Quickstart",
  title: "From nothing to a box at work.",
  /** What you need, a point each: who the box's user is (sudo, not root) is what `abox install` checks. */
  needs: "You need:",
  need: [
    { lead: "A laptop", text: ["with macOS or Linux."] },
    { lead: "A box:", text: ["any computer or VM running Ubuntu or Debian. You log in over SSH, as a user with sudo, not as root."] },
    { lead: "A model:", text: ["an API key or a subscription."] },
    { lead: "A GitHub repository.", text: ["The installer connects it."] },
  ] as Point[],
  /**
   * The commands, each under a comment on what it does; the first goes when `quickstart.clientInstall` is off. The install
   * itself offers to connect GitHub and to add a repository, so neither has a command here, and it takes the client's release.
   */
  client: ["# Install abox on your laptop", "curl -fsSL https://github.com/taseenb/abox/releases/latest/download/install-client.sh | sh"],
  code: [
    ["# Install abox on your box, over SSH", "# you: a user with sudo, not root", "abox install you@your-box"],
    ["# Check that the box is healthy", "abox doctor"],
    ["# Let the box start work", "abox standby off"],
  ],
  /** The box is ready: a start in each mode, side by side, each over its own command. A session's is the first of `direct.steps`. */
  start: {
    title: "The box is ready. Start in either mode.",
    autonomous: { title: "Autonomous mode", text: ["Comment on an issue in the repository:"] as Rich, code: ["/abox"] },
    direct: { title: "Direct mode", text: ["Open a session in your repository:"] as Rich },
  },
};

/** Direct mode: a person's own session, with its picture, then its three steps, each beside its command. */
export const direct = {
  label: "Direct mode",
  title: "Take the keyboard. The work stays on the box.",
  body: [
    ["Open your harness on the box and drive it from your own terminal, as you do on your laptop."],
  ] as Rich[],
  caption: ["You type on your laptop. Everything up to the proxy is on the box."] as Rich,
  /** A session holds the terminal, so nothing follows its command in a block. `byHarness`: one for each harness, in a tab of its own. */
  steps: [
    { lead: "Open a session.", text: ["It starts in your repository or your project, in the terminal you already use."], byHarness: { "claude-code": ["abox claude acme/web"], opencode: ["abox opencode acme/web"] } },
    { lead: "Come back to it.", text: ["Close the window or lose the connection, and the conversation is kept. ", { code: "-c" }, " continues it."], byHarness: { "claude-code": ["abox claude acme/web -c"], opencode: ["abox opencode acme/web -c"] } },
    { lead: "Push the work.", text: [{ code: "--pr" }, " opens a draft pull request. No push reaches a default branch or a tag."], code: ['abox push acme/web -m "Fix the login page" --pr'] },
  ] as DirectStep[],
};

export const control = {
  label: "Security & Control",
  title: "Give your agents the work, not the keys.",
  lede: ["abox does not ask you to trust the model. It limits what the agents can reach, and nothing merges without you."] as Rich,
  /** Under the figure: what it shows. */
  secrets: ["The secrets proxy at work: the agent makes the call and never sees the key."] as Rich,
  /**
   * One list, the secrets proxy first: for many readers it is the reason to install abox. Each is
   * what the code does: the accounts (docs/security.md), the seal (`KeyMode` in cli/internal/sys/credstore.go: TPM2 only
   * when systemd can use one, else the host's key), the files that wait for a person's approval (`CORE_PROTECTED` in
   * runner/src/run/policy.ts: not every CI's), and the listeners (the box still needs SSH).
   */
  points: [
    { lead: "Secrets proxy.", text: ["In both modes, the agents call your services without ever seeing your project's keys. They get a placeholder, and the proxy on the box swaps in the real key on the way out, only for the hosts you choose."] },
    { lead: "Sealed keys.", text: ["The keys you give abox are encrypted on the box, with its TPM2 chip if it has one that works. They are never on a command line or in a log. The harness needs your model's key or sign-in, so the agents can read that one."] },
    { lead: "Separate accounts.", text: ["The agents have one account on the box, your own sessions another. Neither holds a GitHub credential."] },
    { lead: "Checks before the push.", text: ["abox runs your tests on a run's change and looks for secrets in it. A change to a CI file, such as a GitHub workflow, waits until you approve it."] },
    { lead: "Humans merge.", text: ["A run ends in a draft pull request. abox never merges it, and never pushes to your default branch."] },
    { lead: "No abox cloud.", text: ["Your computer, your harness, your keys, and no telemetry. The web UI has no open port: you reach it through an SSH tunnel."] },
  ] as Point[],
};

export const faq = {
  title: "FAQ",
  items: [
    { q: "What do I need?", a: ["A laptop with macOS or Linux, a computer or a VM running Ubuntu 24.04 or 26.04 or Debian 12 or 13, with SSH and sudo, a GitHub repository, and an API key or a subscription for your models. Claude takes your own subscription sign-in. OpenCode takes the key of a subscription plan, not a sign-in."] },
    { q: "Which harnesses and models can I use?", a: ["Claude and OpenCode today. Support for Codex and DeepSeek Harness is coming soon. abox has no harness of its own: both modes use yours, with your models and your keys or subscription. Claude runs Anthropic's models. OpenCode runs the models of any provider that it knows, and of your own endpoints. For a run, abox adds the roles, the prompts, the limits, the tests and the draft pull request."] },
    { q: "Does abox merge my pull requests?", a: ["No. abox opens draft pull requests. It never merges and never pushes to your default branch."] },
    { q: "Can the agents read my GitHub token?", a: ["No. The agents' account holds no GitHub credential, and it cannot open the socket where the ", { code: "github" }, " extension answers."] },
    { q: "What does it cost?", a: ["You pay your model provider. abox has no cloud of its own. Two limits cap what runs spend: 2 US dollars per run and 15 per day by default. A run that the harness cannot price, such as Claude on your own sign-in, is not counted. Your own sessions have no limit."] },
    { q: "Can I use my Claude subscription?", a: ["Yes, when the box is yours alone. Run ", { code: "abox claude login" }, " after the install. A subscription is one person's own. Every run that anyone starts on the box spends it, so use an API key for a box that other people give work to."] },
    { q: "Can I use abox only in direct mode?", a: ["Yes. Leave the box on standby, and it starts no run. Your sessions work all the same. The box still needs its connection to GitHub, to clone your repositories and push your work."] },
    { q: "Does abox send telemetry?", a: ["No. abox reports nothing about you or your box, and it turns the harnesses' telemetry off: ", { code: "abox doctor" }, " checks this. One request goes out on its own: OpenCode fetches its public list of models, which shows the box's IP address."] },
    { q: "What happens when a run goes wrong?", a: ["The run is blocked, and its comment says what failed and what to do. Comment ", { code: "/abox" }, " to retry, or ", { code: "/abox stop" }, " to stop a run."] },
    { q: "Is it ready?", a: ["abox is in early alpha. It runs on real computers and VMs today. Expect breaking changes."] },
  ] as { q: string; a: Rich }[],
};
