---
title: Talk to a task
description: "Write plain comments on a task's thread, answer abox's questions, change a decision, and ask the explorer a question."
sidebar:
  order: 2.1
---

Once a task has started, you can talk to it in plain comments, with no `/abox`. This page shows how abox reads them, how to answer its questions, and how to ask a question of your own.

**Prerequisites:** a task that has started ([Start a task](/docs/how-to/run-an-agent/)), and your name on the people list.

## Write a plain comment

A task's thread stays open for talk until its issue closes, or until `/abox stop`. On it, a plain comment from a person on the people list needs no `/abox`. It can be on the issue, on the pull request, on a line of its diff, or in a review. abox adds a 👀 to a message it acts on.

abox sees a new comment within 15 to 60 seconds. It then waits until 60 seconds pass with no new message, 5 minutes at most, and reads the messages together as one batch. A batch goes on early when it holds 10 messages or 16 KiB. abox reads the first 4,000 characters of a message. A `/abox` command is not delayed by this wait.

If you comment on a line of a pull request's diff, the agent gets the file, the line and up to six earlier comments of that thread. Those comments are marked as untrusted data.

A plain message works like `/abox` with a message:
- While the task works, the message goes to the agent. While it is queued or paused, abox keeps it for the next session. On a paused task, or one that waits for its budget, abox says how to go on, at most once an hour: "Kept for the agent's next session. The task is paused: `/abox resume` continues it."
- On a pull request in review, it starts a correction.
- On a done task, a request starts a new task, and a question gets an answer.
- On a blocked task, a fix, a decision, an answer or an instruction runs the task again with it. A question gets an answer. Thanks change nothing.
- When a person closed the task's pull request unmerged, a question still gets an answer. A fix, a decision, an answer or an instruction does not run the task again: abox keeps it for the task's next session and replies on the thread, at most once an hour: "The pull request was closed, so abox did not start this again. `/abox retry` starts it again." `/abox retry`, or `/abox` with a message, runs the task again, and the kept messages go to that run.
- Talk between people gets no reply.

abox judges each message of a batch by itself. A batch can mix kinds: abox answers the questions, records the talk between people, and acts on the other messages together.

abox reads each batch in one call on the small model of the task's harness. With no small model set, that call uses the harness's main model, which costs more. Set a small model: a small, fast model is enough to read a message ([Choose a model and limits](/docs/how-to/models-and-limits/#see-and-choose-models)).

A burst of messages is not lost. While abox reads a batch, it keeps the messages that come, up to 40 messages and 64 KiB, and reads them a batch at a time. When more come, abox keeps none of the extra messages. It replies once on the thread: "abox got too many messages at once and could not read them all. Please repeat what matters in a new message."

When abox cannot read a batch, a working task gets it as a steer. Otherwise abox tells you. It keeps the message for the agent's next session, except in two cases: the task is done, or it waits for your answers or for your yes or no. Then write the message again. When the day's spending cap stopped abox from reading it, the reply says so: "abox reached today's spending cap, so it did not read this." When the issue closed before abox read the message, abox posts nothing and changes nothing, and keeps the messages for the next session. When a person closed the pull request unmerged, abox keeps them and gives the reply that names `/abox retry`.

While a task is queued, in triage or in delivery, your messages wait in it. The task keeps the newest 20 and drops older ones without a reply. abox asks GitHub about 200 threads and pull requests at a time, the most recently active first, and it reads every engaged thread.

## Control stays with the commands

Plain messages never control the task. When a message sounds like a command, abox replies with the command:
- For `stop` or `pause`, abox replies "Did you mean `/abox stop`?" every time and does nothing else.
- For `go`, abox replies the same way every time, except when the message changes a decision or answers abox's questions: that gets its own reply instead. A message that only sounds like `go` does nothing else. When it also asks for a change, abox makes the change and replies as well.
- For `resume`, `retry` or `status`, abox replies once an hour, and the message still counts for what it says.

To control the task, write the command ([Control a task](/docs/how-to/control-a-task/)).

## Answer abox's questions

When a request is too vague, triage asks. The agent can ask during a build too. abox posts one comment with numbered questions, each with a recommended answer. Reply in one comment, such as `1 yes, 2 b, 3: use Postgres`. A comma, a semicolon, or a full stop and a space separates the answers on a line that starts with a number. A line that starts with words stays one answer, such as `Use port 80. 2 replicas`. With one question open, abox reads a line of plain text as its answer, unless it asks a question or gives an instruction. A bare `yes`, `ok` or 👍 takes the recommendation for every open question, and `2 yes` takes it for one. A letter takes an option. `/abox go` takes the recommended answers for every question still open. A task asks five rounds of questions at most. Triage's rounds and the agent's rounds count together, and the admin can change the limit (`limits.max_question_rounds`). After the last round, triage blocks the task if it still has questions. The agent decides the open choices itself.

abox places an answer by itself only when it has one of these forms: `N: text` (or `N) text`), `N yes`, `N b`, a bare `yes`, or an option letter with one question open. With several messages, each one must be a form by itself. A free `N text` (`2 days ago this broke`) and a numbered list are not forms. Any other message is read like a plain comment: a question goes to the explorer, and a request is kept for the next session. A question or an instruction is never taken as the answer to the one open question. abox replies every time, so you see what is still open:
- A partial answer: "Noted the answers to 1 and 3. Still open: 2 and 4. `/abox go` takes the recommendations for those."
- A message that answers none: "abox could not match this to a question. Reply with its number, such as `2: …`, or `/abox go` for the recommendations. Still open: 2 and 4."
- A message abox could not read, or could not read because of the day's spending cap: the reason, then what is still open. "abox could not read this message. Still open: 2 and 4.", and how to reply.
- A request kept while the questions wait: "Kept for the agent's next session. Still open: 2 and 4.", and how to reply.

abox keeps your answers in the task's decision log, and gives them to every new session. `abox tasks TASK` and the task's page in the web UI show the log.

![A run that waits for a person. The code stands at the lead, with a sign that it waits, and the lead's question is in the status.](/docs/art/waiting-light.svg)

## Change a decision

If you write something that changes an answer, abox asks you to confirm: "This changes decision 3 (Database): Postgres → SQLite. Reply yes to confirm, or no to keep Postgres." The task waits until you reply `yes` or `no`. A yes is `yes`, `y`, `confirm`, `ok` or 👍. A no is `no`, `n`, `keep` or `withdraw`. `yes please` and `no thanks` count. `ok thanks` does not, because `ok` and 👍 count only alone. A question you write there goes to the explorer. A request is kept for the next session, and abox repeats the reminder. Any other message gets only the reminder: "Reply yes to confirm the change to decision 3, or no to keep it." When abox could not read the message, the reminder starts with the reason. The task's page in the web UI says "A change to a decision waits for a yes or a no on its thread."

## Ask a question

Write a question on the thread, or start it with `/abox`. The explorer answers it. It reads the repository, changes nothing, and replies on your message with the files and lines it used.

![A question in its lane. It goes straight to the explorer, which reads the code at the first station, and the answer goes back to GitHub as a comment. No other agent works on it.](/docs/art/question-light.svg)

A working task goes on meanwhile. A repository has one explorer at a time, and a question that waits its turn gets no reply. A thread holds 5 waiting questions and 16 KiB of question text. A question past either gets no 👀, and abox replies once: "abox holds 5 questions here at a time. Ask this again after the answers." or, when the text is the limit, "abox holds 16 KiB of question text here at a time. Ask this again after the answers." The answer's footer shows its cost. A follow-up needs no `/abox` while this issue is open. `/abox stop` stops the answer, and it stops the task on the thread too. When there is no task to stop, abox says "Stopped answering the question." An answer takes 10 minutes at most, and it ends after 5 minutes with no activity. It costs $0.50 at most, or the per-run cap when that is lower. When the day's spending cap is near, abox says so once and answers the question after 00:00 UTC.

## Talk between people

People can talk on the thread without abox. When abox reads a message as talk between people, it does nothing. It posts no reply and adds no 👀. It records who wrote it and when, with no text. `abox tasks TASK` and the task's page in the web UI list the last 20 of these messages under "Read, no action: talk between people".

If abox reads a message that names it as talk, it asks once an hour: "What should abox do? Ask a question, or say what to change." Within that hour, it records the message as talk between people.

## Until the issue closes

abox follows the thread until its issue closes. `/abox stop` quiets the thread until the next `/abox`. When the issue closes, a run that is going stops and the task is done. abox posts no comment. A plain message that abox reads after the issue closed gets no reply and changes no task, and abox keeps the messages that would act for the next session. A new `/abox`, with or without a message, reopens the issue and starts a new task. If abox's pull request is still open, it starts a correction on it instead. A verb on a closed issue changes nothing, and abox says so. `/abox status` and `/abox help` are answered as usual. abox reads every thread it follows, however many there are. abox reads a comment once, so an edit of one it read is not read again: abox says so, once an hour for the issue, and asks you to post the change as a new comment. A comment you edited before abox first read it is read as it is, with no such reply.

**Next:** [Control a task](/docs/how-to/control-a-task/)
