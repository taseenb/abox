---
title: Ask abox a question
description: "Ask abox about itself and your box from the terminal or the web UI: how it answers, what it sends to the model, what it costs, and how to choose the model."
sidebar:
  order: 14
---

`abox ask` answers a question about abox and about your box, for example which command adds a repository or why no run starts. It answers about abox only: its setup, configuration, commands, web UI, extensions, development flow, documentation and the problems met while using it. Any other subject gets one plain sentence and "How can I help you use abox for your project?". The box's own harness answers, using the model you chose for the abox agent. The command changes nothing on the box unless you apply one of the answer's [proposals](#proposals). You can ask from the terminal or from the box's web UI.

**Prerequisites:** a box with a model and its key ([Choose a model and limits](/docs/how-to/models-and-limits/)).

## Ask

```sh
abox ask "how do I add a repository?"
abox ask --ext "how does a page call an op?"
abox ask --model acme/acme-pro "why does no run start?"
```

On the box itself, run the command with `sudo`. On a terminal you can leave out the question, and abox asks for it.

- `--ext` adds the extension developer's skill to what the model reads. A question that names extensions gets the skill without the flag. A question names extensions when it uses words such as extension, manifest, hook, page, contract or service.
- `--model REF` answers this one question with another model. Give it as `provider/model` or `provider/model#variant`. If the harness cannot run the model, abox refuses the question, names the model once, and says to pass another model or to leave the option out.
- `--json` prints the result as one JSON object.

A model's answer can be wrong. Check a command with its `-h` before you run it.

## What it prints

A spinner shows `Asking abox` until the answer starts. Then abox prints the answer as it comes, drawn for your terminal with headings, lists and code blocks: each block (a paragraph, a list item, a code block, a heading) is drawn when the next one begins. A blank line and one dim line follow. The dim line gives the model that answered and what the answer cost.

```text
To add a repository, run this on your laptop:

  abox repos add acme/web

It checks the repository and asks before it changes anything.

model acme/acme-chat · $0.0123
```

Answers are short. The model is asked for a few short paragraphs at most.

The cost reads `unpriced` when the harness reports none. This happens with Claude on your own Claude sign-in, and with a model that has no price. A question that gets no answer prints one `✗` line with the reason, and the exit code is 1. Ctrl-C cancels the question (exit code 130). The box's harness then stops the turn, and you can ask again at once.

When something in your question looked like a key, abox masked it, and one more dim line follows the model's line:

```text
model acme/acme-chat · $0.0123
1 value that looked like a key was masked before it was sent.
```

See [Keys in a question](#keys-in-a-question).

## Proposals

An answer can propose a change: one abox command alone in a code block (`ext add`, `model set`, `harness default` or `repos add`, with only their plain flags), or a skill's whole `SKILL.md`. abox reads at most three per answer and lists them after the answer. The proposals are the model's words, so read each one.

- On a terminal, abox asks `Apply which? Enter their numbers, or nothing for none:`. Each one you choose is planned as its own command would plan it (a skill shows each file's text, or the diff against the skill the box holds). It is applied only when `Apply this change? [y/N]` gets a yes. A proposal the box already has says `Nothing to change: the box already has this.` and asks nothing. There is no `--yes`.
- Without a terminal, abox prints the commands for you to run. Under `--json`, the answer holds them as `proposals`.
- In the web UI, each proposal has a **Review** button, which opens the operation's own dialog with its plan. Adding an extension that has options asks for them first, as the Extensions page does, and a plan's warnings are shown above it. Nothing is applied but by that dialog's **Apply** (**Save** for a skill), which a plan that changes nothing does not offer. Adding an extension, a repository or a skill asks you to sign in again first, as on their own pages.
- A root-equivalent extension (`abox ext list` shows its risk) is never added from a proposal: the box refuses it at its plan. Run its `ext add` yourself to read what it may do.
- The audit lines of a proposal's plan and apply say `via: "ask"`. A skill saved this way is listed with the source `abox ask`.

See [How abox protects you](/docs/security/how-abox-protects-you/#what-abox-ask-sends) for what a proposal can and cannot carry.

## In the web UI

You can ask the same question in the web UI ([Open the web UI](/docs/how-to/web-ui/)), on the Ask page or in a panel. Both show one conversation.

**The Ask page.** Press **Ask**, the last entry of the Box group in the navigation. The conversation fills the page, and the question box sits at the foot of the window. While the thread is empty, the page shows three example questions. Click one to put it in the question box.

- Enter asks. Shift+Enter adds a line. Ctrl+Enter (⌘+Enter on a Mac) asks too. The question box grows to about eight lines.
- The answer appears as the model writes it, above `Asking abox` and the seconds counted. While the box works on a question, **Stop** replaces **Ask**. A question you stop keeps the answer so far, marked "Stopped. The answer is incomplete." (or "Stopped before the answer" if none came), with an **Ask again** button. **Clear** sits beside **Ask**.

**The panel.** Press **Ask abox** in the header (the speech bubble with a question mark), or press the `?` key. This works on any page except the Ask page, and not while you type in a field or while a dialog is open. The panel opens at the side of the page, and it fills the screen on a phone. In the panel, Ctrl+Enter (⌘+Enter on a Mac) asks and Enter adds a line. Clicking an example question asks it at once. **Stop** and **Clear** sit beside the question box. **Open as a page**, at the end of the panel's description, opens the Ask page and closes the panel. On the Ask page, the header has no **Ask abox** button and `?` does nothing, because the page is the panel.

**One thread per browser tab.** The page and the panel show the same thread, so a question asked in one shows in the other. Closing the panel keeps the thread. **Clear** empties the thread, scrolls back to the top and cancels a question that is still being answered. Reloading the page or signing out empties the thread too. Nothing is stored, not even in your browser.

- The answer is drawn from Markdown as GitHub reads it: headings, lists, code blocks, tables, inline code, bold, italic, `~~struck~~` text and links. A table has a header row over a delimiter row, and its columns are aligned as the delimiter says. Its cells may hold inline code, bold and links. A wide table scrolls sideways. A block of pipes that is not a table (it has no delimiter row, or it has too many columns) is shown as written. A link opens in a new tab and is followed by its host in muted text (`docs.example.com`), as the terminal shows an address. No host follows when the link's text already is the address or the host. A host with letters of another alphabet shows in its ASCII form. An address (`http` or `https`) written bare, or in `<angle brackets>`, is a link too, without the sentence's trailing punctuation. Its text is the address, so no host follows it. Only a web address is a link. The web UI shows HTML in an answer as text and never runs it.
- Under the answer is one muted line, as in the terminal. It reads `model acme/acme-chat · $0.0123`, or shows `unpriced` in place of the cost.
- A box answers one question at a time.
- A question with no answer shows one red alert with the same words that `abox ask` prints. When no model answers, the alert adds "Choose a model for abox ask on the Models page in Settings." The alert has an **Ask again** button when a model fails (its provider returns an error, or no answer comes in time) and when the box does not answer. A refusal has no such button, because asking the same way fails the same way. The form refuses a question over 4000 characters before it is sent, and says "The question is longer than 4000 characters. Ask a shorter one." If the web UI cannot draw an answer at all, the thread says "An answer could not be shown" and offers **Clear the thread**.
- A question's answer comes as a live stream, as a followed log does. A signed-in browser holds two live streams at once, and the box four in all. Past that, the alert reads "too many live streams: close one on another page, then ask again", with an **Ask again** button.
- **Stop**, **Clear**, signing out (from any tab) and closing the tab cancel a question that is still being answered, as Ctrl-C does in the terminal ([Cost and limits](#cost-and-limits)). Each cancels at once. Closing the panel does not cancel it.
- Your browser masks a value that looks like a key before sending the question, and the thread shows the masked question and the same line as the terminal.

The web UI sends only the question, so it has no `--ext` or `--model`. The abox agent's model answers (the default model, when the box has no abox model). A question that names extensions still gets the extension developer's skill.

## Choose the model

You set the abox agent's model in the `abox` slot, next to `default` and `small`:

```sh
abox model set abox acme/acme-chat
abox model set abox --clear
```

With no `abox` model, `abox ask` uses the default model. A small, fast model is enough for most questions. If the harness cannot run the abox model, abox refuses the question, names the model once, and gives the command `sudo abox model set abox REF`. The slot is a row in the model view (`abox model`) and in the web UI under Settings, then Models. See [Choose a model and limits](/docs/how-to/models-and-limits/).

## What it sends to the model

The harness sends the following, together with your question, to the model through its provider:

- the `abox` skill, which explains what abox is, which command does what, the configuration keys and how to read the doctor, with a list of this release's commands;
- when you use `--ext` or ask about extensions, the extension developer's skill, with its manifest reference, its JSON schema and an example extension, as `abox skills export` writes it;
- facts about the box: its abox version, its harness and how it signs in, the model of each role, its extensions with their versions and states, the repositories' names, the limits, the units' states, the doctor's last warnings and failures, and whether agentd is paused;
- facts about your machine, sent by the client: its abox version, its system, the names of your boxes and the name of the box you asked. From the web UI there is no client. Instead, the model is told that the question was asked in the box's web UI and what the web UI's pages do. This lets the model name a page and give a command as you would type it on a client.

It never sends any of the box's secrets: no key, no token, no provider setting, no extension option, no repository command or value. The harness's session for the question has no tools (every action is denied) and keeps nothing.

- **On Claude** the session reads no setting and has no hook and no MCP server. The instructions and the context are all it gets.
- **On OpenCode** the session runs on the ask's own OpenCode server, started at the first question and stopped after 10 minutes without one. Its configuration has no instructions, skills, plugins or MCP servers, so nothing of a run, an extension or your own setup reaches the question. It works in one private folder that abox empties before and after each question. A server that has just started lists its models a little later. A question therefore waits up to 30 seconds for its model to be listed, until one question has read the server's whole model list. After that, a model that OpenCode does not list is refused at once, as on Claude. If you cancel a question while it waits, the next question can wait too.

See [How abox protects you](/docs/security/how-abox-protects-you/#what-abox-ask-sends).

## Keys in a question

If you paste a value that looks like a key into a question, abox replaces it with `[masked]` before the question leaves your machine (the terminal or the browser), and again on the box. abox looks for the shapes of common keys and tokens: an API key that starts with `sk-`, `gsk_`, `xai-`, `hf_` or `pplx-`, a GitHub token (`ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_`, `github_pat_`), `glpat-`, Slack's `xoxa-`, `xoxb-`, `xoxp-`, `xoxr-` and `xoxs-`, Stripe's `sk_live_` and `rk_live_`, an AWS access key (`AKIA`), a Google key (`AIza`), an AWS secret access key (40 characters, masked only right after its name, such as `aws_secret_access_key=`, or after an `AKIA` key id), and a private key block (`-----BEGIN ... PRIVATE KEY-----`, a PGP one too). A key written right after a name and an underscore, as in `MY_sk-...`, is masked too. The model gets `[masked]` where the value was, and the output says how many values abox masked. When several were masked, the line reads "N values that looked like keys were masked before they were sent." `--json` has the count as `masked`.

This catches a pasted key, but not every secret. A password or a token of another shape is sent as you typed it, so leave those out of a question.

## Cost and limits

- abox prints the answer's cost with the answer. The cost is not counted in the run budgets. `limits.max_cost_per_run_usd` and `limits.max_cost_per_day_usd` neither stop a question nor include its cost.
- The audit trail gets one line for each question. The line holds the model and, when the model answered, the cost or `unpriced`. It also holds how many values were masked (a number, never the text) and, when you cancelled the question, the outcome `cancelled`. It never holds the question or the answer.
- A box answers one question at a time. Asking while the box is answering another question fails with `another question is being answered: ask again when it is done`.
- Ctrl-C in the terminal, or **Stop**, **Clear**, signing out or closing the tab in the web UI, cancels the question. The box's harness ends the turn within a second or two, and the next question is not refused.
- A question has at most 4000 characters. An answer takes about 2 minutes at most. On Claude, the length of an answer is capped. An answer over 64 KiB is cut and its turn ended.
- A question can fail in two ways. In the first, abox refuses the question: there is no model, the box is signed out, the harness does not answer within 5 seconds, the question is too long, or another question is being answered. Fix that, then ask again. In the second, the model fails, because its provider returns an error, no answer comes in time, or OpenCode's ask server does not start. The question may work the next time, and the Ask page offers Ask again. A script sees this as exit code 1 and the outcome `failed` in the audit trail.

## Give the same skills to your own coding agent

You can export the two skills that `abox ask` reads for the coding agent you use on your laptop:

```sh
abox skills export
abox skills export abox-extension-developer --dir ~/.claude/skills
```

`abox skills export` writes `abox` and `abox-extension-developer` as `DIR/NAME/`. `DIR` is the folder your agent reads skills from, and by default it is `.agents/skills` in the current folder. The command runs on the machine you are on and touches no box. abox replaces a folder that another abox version wrote only with `--force`. It never replaces a folder that abox did not write, so move that folder away first. The skills are for your agent. The agents on a box get a skill only through `abox skills add` ([Add and sync skills](/docs/how-to/skills/)).

The options are in the [`abox ask`](/docs/reference/cli/abox/#abox-ask) and [`abox skills export`](/docs/reference/cli/skills/#abox-skills-export) references.

**Next:** [CLI commands](/docs/reference/cli/)
