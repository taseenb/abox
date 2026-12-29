# abox's voice

How abox speaks: on the website, in the README's top, on the docs site's home, and in the CLI's and the web UI's words.
[DEVELOPMENT.md](../DEVELOPMENT.md#rules-for-the-words) has the rules for every text; this guide adds the brand's.

## Positioning

**abox is the easy, self-hosted box for AI software development: it brings the coding agents you already use, Claude or
OpenCode, to any computer or VM running Ubuntu or Debian. It has two modes. In autonomous mode, your harness turns a GitHub
issue into a draft pull request. In direct mode, you drive the same harness on the box yourself. In both, your GitHub
credentials and your project's secrets stay out of the agents' reach.**

The promises, each with a fact a reader can check:

- **Easy to start.** One command installs a box, and the box starts slim. Each addition shows its plan first.
- **It fits what you have.** Your GitHub repositories, your harness with its own sign-in or keys, your models, your
  terminal, your own computer or VM. abox joins them; it replaces none.
- **API keys or a subscription.** Name both wherever a text says what models cost or need. Claude takes an API key or your
  own subscription sign-in. OpenCode takes a key for each provider, including the key of a subscription plan, and no
  sign-in. Never say which is cheaper.
- **You stay in charge.** abox opens draft pull requests. It never merges and never pushes to your default branch.
- **The agents are kept apart from your GitHub credentials.** They run as an account that holds none, and so does your own
  session, as another account.
- **Yours, with a ceiling.** Your computer or VM, your keys, no abox cloud, no telemetry, no inbound port, and cost
  limits. Where the limits are named, so is their gap: a run that the harness cannot price, such as Claude on your own
  sign-in, is not counted, and a session has none.

## Voice

| Trait | Do | Don't |
|---|---|---|
| **Plain** | "Comment `/abox` on an issue. Get a draft pull request." | "Unlock autonomous software delivery." |
| **Concrete** | "The agents' account holds no GitHub credential." | "Enterprise-grade security." |
| **Calm** | "abox never merges. A person merges." | "Never worry about your agents again!" |
| **Honest about limits** | "The tests are a quality gate, not a security one." | "Fully secure by design." |

- Write for a developer of any level, in the second person and the present tense. Prefer a command or a number to an
  adjective. When a sentence would work for any product, cut it.
- **Where it shifts.** The website has the full voice, the README's top one step quieter. The docs' home has one warm
  paragraph, and the docs' bodies, the CLI and the web UI are plain. An error says what failed, why if known, and the one
  command that fixes it, with no joke.
- **The name** is `abox`, lowercase everywhere, also at the start of a sentence, and never in a style that uppercases it.
  In a headline, let another word lead when one can. Code font only for the command: `abox doctor`.
- **Capitals.** Sentence case for headlines, buttons and menu items. Role names are lowercase. Product names keep their
  owners' spelling: Claude, GitHub, OpenCode.
- **Numbers and signs.** Digits, each with its unit: 2 US dollars, 10 minutes. Full stops over semicolons, no exclamation
  marks, no emoji, British spelling.

## The two modes

Either mode is a whole way to use abox, and many people will use only one.

| | **Autonomous mode** | **Direct mode** |
|---|---|---|
| In one line | You hand over a task, and agents do it with nobody at the keyboard. | You drive the harness yourself, on the box, in your terminal. |
| Its unit | a **run** | a **session** |
| Starts with | an issue or a comment with `/abox` | `abox claude` or `abox opencode` |
| Who works | your harness, as agents, each in its role | you, with your harness |
| Several at once | many runs in parallel, each in its lane, as many as the box can carry | a session has no lane |
| Checks | agentd runs the tests and scans for secrets | none by agentd: you check your work |
| Cost limits | per run and per day | none |
| Ends with | a draft pull request that agentd opens | `abox push --pr`, a draft pull request through the git gateway |
| Good for | work that you can describe and leave | work that you want to shape as you go |

- **Name both.** A text that says what abox is or does names both modes, near its top. A text on one mode says which one
  it is about, and links to the other where a reader may want it.
- **Rank neither.** Neither is the main mode, the default, advanced, simple or basic. Never "just", "only", "also" or "you
  can even" before one of them. Give both the same kind of words and the same weight. In a list, autonomous mode comes
  first, only so that the order is always the same.
- **Write the names in full, in lower case:** "autonomous mode", "direct mode". "In direct mode, you type."
- **"Vibe coding" is only direct mode's "aka":** developers know the expression, but to some it sounds unprofessional.
  Where a page presents the mode, its first mention may be "direct mode (aka vibe coding)", once. It never stands alone:
  not in a headline, a FAQ, a link, a drawing, a command's output, a button, or the pages on security and reference.
- **Say which one a fact is for.** The tests, the scan, the review, the roles, the lanes and the cost limits belong to
  runs. "agentd decides every push of a run", not "every push".
- **Both modes run on the reader's own harness.** abox has no harness of its own (next to a text on extensions, say "no
  coding agent of its own": each harness is an extension of abox). A page that presents autonomous mode names the harness
  too ("your harness works on it"), before its roles. "The agents" are the harness at work in a run's roles; in a session
  "the harness" works, and "you" drive it.
- **Runs go in parallel.** A page that presents autonomous mode says that many runs go at the same time, that the box's
  cores, memory and disk set how many, and that the rest wait in line. Never "unlimited". A repository has one run at a
  time until its owner allows more.
- **A long task goes on in fresh sessions.** The word is "hands off": the lead hands off to a fresh session, by itself.
  Never "rotates", "restarts" or "context window" outside the internal docs, and never "forever": a task has a budget and a
  number of sessions.
- **A box goes on when the laptop is closed only if it is another computer.** Say which: "a box on your LAN or in the
  cloud keeps working". A VM on the laptop sleeps with it.
- **A session needs its terminal.** Never say that it goes on alone when the terminal is closed. The conversation stays on
  the box, and `-c` continues it.

## Harnesses and the box

- **No harness is favoured.** The brand's words (the website, the README's top, the docs site's home and Get started, the
  web UI's and the CLI's sentences about harnesses) never call one "the default", and never say that one is used "by
  default", "instead of" another, or runs "beside" or "also" next to another. abox keeps one for the runs that name none
  (`abox harness default`): "runs that name no harness use it". The operator docs name it only where a command or a flag
  does.
- **The harnesses are equals, in alphabetical order:** "Claude and OpenCode", in every list, table and question, with the
  same kind of words: what it runs, how it signs in or which keys it takes, how you open it.
- **An example shows one harness.** The two commands never follow each other in a block: a session holds the terminal, so
  what follows it does not run. On the website the reader chooses the harness once, in small tabs in the command's own
  block, OpenCode's first and chosen, and the whole page follows. Its sentence on how direct mode starts names both
  commands, OpenCode's first. Where there are no tabs, the example is OpenCode's, and a sentence names Claude's command.
- **An example names no box.** Its command goes to the reader's default box: `abox doctor`, never `abox -b BOX doctor`. `-b`
  is only in a text on several boxes, in real output, and in `abox -b BOX version`, which is another command without it.
- **More harnesses arrive as extensions.** Never say that a person can add another party's harness: only abox's own
  extensions may provide one. The coming ones are named in the FAQ of the website and in ROADMAP.md alone: Codex and DeepSeek Harness,
  "coming soon", with no date.
- **The box is any computer or VM:** a mini PC at home, a spare desktop, a VM in the cloud. In the CLI, "this machine" is
  your laptop, not the box.
- **Your project's secrets.** Say that the agents never see your project's secrets (a repository's secrets reach them only
  as a placeholder) and that they hold no GitHub credential. Never say that your keys or your credentials are out of their
  reach: the provider keys are the exception, and the security section names it.

## Taglines

- **Give your agents a box.** The main tagline and the website's headline.
- **Issue in. Draft pull request out.** Autonomous mode, for the social card.
- **Your coding agents, on a computer of their own.** What abox is, for "How it works" on the website. Never "one box": a person can have many.
- **Give your agents the work, not the keys.** Security and control: the secrets proxy first, then the limits.

**One line:** abox turns any computer or VM running Ubuntu or Debian into a self-hosted box for Claude or OpenCode: hand
over a GitHub issue and get a draft pull request, or drive the harness yourself.

**Two sentences:** abox brings the coding agents you already use, Claude or OpenCode, to any computer or VM running
Ubuntu or Debian, and the agents never see your project's secrets. Comment `/abox` on a GitHub issue to get a draft
pull request, or open the same harness on the box and work there yourself.

**The GitHub description** (the repository's setting, 123 characters): Self-hosted box for coding agents. Comment
/abox on an issue, or drive the harness yourself. Claude or OpenCode. You merge.

## The roles and the drawings

- **The agents are named by role only:** the triager, the lead, the builder, the reviewer, in lower case. The role ids
  stay `triage`, `lead`, `builder` and `reviewer`. An agent has no other name, no personality, no line of its own and no
  first person. `brand/roles.json` holds the four: `role`, `name` and `colour`.
- A role is shown as its cell: a square in the role's colour, with its name. Under `NO_COLOR` the square is the role's
  letter. The name is always there, so colour is never the only sign.
- A drawing shows abox's runs as lanes, or data: never a scene and never a character. Each mark has one meaning
  (`brand/README.md`, "The atlas"), and colour is for the agents and the states. A figure's label says what it shows,
  plainly.
- **A drawing of invented data says so.** "Example data" is at the right of the figure, at the bottom, on every surface,
  and nothing turns it off. A drawing of a real box shows only what the box says, and leaves out the rest.
- **The words in a drawing** are in one file, `brand/atlas/status.ts`:
  - One fact on a line, with the exact word for the thing: "1 direct mode session", not "1 yours".
  - What needs a person comes first, with its reason: "Blocked: tests failed".
  - The status of what a person looks at is at the bottom left, and it stays there while the drawing moves. It has one
    width. Green is a run at work, amber a run that waits for a person, red a blocked run. Its frame is always neutral.
  - The frame of a lane's caption has the colour of the agent at work, or of a wait or a stop. It is neutral for all else.
  - A line about an agent has the agent's colour, never green: green is for the count of active runs, and for agentd at
    work.
  - A repository's name is `OWNER/REPO`, and it needs no other line for its owner. A branch is its icon and its name,
    without the word "branch".
  - Few labels are there at all times. The others come on hover, or on a tap.

## Glossary

The words of the docs' Concepts page hold. These are the brand's.

| Term | Meaning | Avoid |
|---|---|---|
| **box** | The computer or VM that abox is installed on. | machine (it reads as hardware only), server, instance, node, sandbox (the docs' word for an extension's hooks and services) |
| **agent** | The harness at work in one role during a run, with that role's model. | bot, AI worker, "AI dev team", teammate, coworker, employee: agents are tools, and "team" hints at a shared subscription |
| **role** | The job an agent does in a run. | persona, character, stage |
| **harness** | The coding agent that abox runs in both modes. Its name is "Claude"; "Claude Code" names only Anthropic's program. | engine, runtime, backend |
| **provider**, **model** | Who serves a model, reached with your key; the model a role uses, written `provider/model`. | vendor, LLM, AI, brain |
| **task** | The work on one thread, with all its runs. A session belongs to no task. | ticket, job |
| **autonomous mode**, **direct mode** | "The two modes", above. | autopilot, unattended, headless, background, hands-on, hands-off, manual, interactive |
| **run** | The unit of autonomous mode: one piece of work on a task, from triage to delivery. | job, pipeline, session |
| **session** | The unit of direct mode: the harness open on the box, in your terminal, under the person's account. An agent's conversation inside a run is "the agent's session". For the web UI, say "login". | remote IDE, shell, workspace |
| **extension** | Everything beyond the core, added and removed with a plan. | plugin (a plugin is a harness's), add-on, integration |
| **Memory** | The extension that gives agents long-term memory across runs. | Hindsight (in brand copy), knowledge base |
| **web UI** | The box's pages in your browser, opened with `abox web`. | dashboard, console, portal, admin panel |
| **the gateway** | The git gateway on the box. It carries your session's pushes, never to a default branch or a tag. | proxy, relay |
| **the secrets proxy** | What puts a secret into a request, on the box. As a label in a drawing: "Secrets proxy". | vault, broker, gateway |
| **the wall** | In the docs of the harnesses, what keeps two harnesses on one box out of each other's own files and processes. It is not an account's boundary. In the CLI's lines, say what it does instead. | isolation (alone), sandbox, firewall |
| **draft pull request** | What a run delivers, and what `abox push --pr` opens. In full, so that "draft" is never lost; "PR" only inside a diagram or a table cell. | PR, merge request |
| **lane**, **station** | A run or a question, drawn, from the first station to the secrets proxy; a role's place in it. | track, swimlane, pipeline; stage, step |
| **agentd's step** | What agentd does at the end of a run's lane: the tests, the look for secrets, the draft pull request. A plan has no tests, and a question and a session have no step. | the gate, the CI, a fifth agent |
| **event listener** | In a drawing, the head on the way in: the part of abox that sees a new trigger and starts the run. How it signs in to GitHub is not said there. | abox (that is all of it), the bot, GitHub App |
| **active, waiting, blocked** | In a drawing, what a run is doing. Always with the noun and the number: "2 active runs". | at work, held, stuck, failed |
| **direct mode session** | A session, in a drawing's status and labels only, so that nobody takes it for a run. | yours, your session |
| **type of a task** | Bug, feature, refactor, docs, chore, question, plan or correction. On a task's card it is in small capitals. A type that nobody said is left out. | kind, category, label |
| **Example data** | What a drawing says when any of its data is invented: these two words. | demo, sample, simulated, fake |
| **the ink** (brand) | The text's colour. Focus, links and the main button take it too, in every surface. | the accent, the brand colour, the primary |

## Words to keep out

| Keep out | Say instead | Why |
|---|---|---|
| ABOX, Abox, aBox | abox | The name is lowercase. |
| secure, unbreakable, bulletproof, safe (alone), "hardened by default" | the fact: "the agents' account holds no GitHub credential" | A claim a developer cannot check is a claim they distrust. |
| best, fastest, first, "the easiest setup in the world" | "One command installs a box" | No superlatives, and no claims about others. |
| "just works", seamless, effortless, magic | the steps and their count | The quickstart earns the reputation, not the phrase. |
| revolutionary, supercharge, 10x, unlock, empower, agentic, AI-powered, "smile again" | nothing: cut the sentence | Hype, and promises of feelings. |
| free | open source, self-hosted | abox is open source, under the Apache License 2.0. "Free" also reads as "costs nothing", and the models are not. |
| robot, mascot, sprite, illustration, dome | the role's name; a figure or a drawing | abox has no figurative element: its drawings are lanes, stations and solids. |

`website/words.deny` holds the website to these words. `tests/docs.test.sh` holds the README, the docs, the docs site, the
web UI and `brand/` to "web UI", "abox" and no robot or mascot, and the brand's surfaces to harnesses that are equals.
