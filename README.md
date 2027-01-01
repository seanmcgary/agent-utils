# agent-utils

A Go CLI that reads GitHub issues by label and dispatches a coding agent on a schedule.
Choose a harness per loop with `agent.harness`. The default is `claude` (`claude -p`).
The other options are `pi` (`pi -p`) and [`codex`](examples/codex.yaml) (`codex exec --json`).

It replaces the LLM orchestrator in an issue-driven planning loop and execution loop. Go owns
the deterministic decisions — selecting issues by label, session and worktree bookkeeping,
retries, backoff, the circuit breaker. The agent owns every judgement and every GitHub write but
three: the retry-cap park, the epic sweep's promotion (see [Epics](#epics)), and the release of
an issue that was waiting on another (see [Waiting on another issue](#waiting-on-another-issue)).
Cron does the scheduling; the engine has no timer.

The load-bearing property is session continuity: an issue keeps one agent session across a
park and its answer, so a resumed run continues the conversation instead of re-deriving its
plan.

Each session belongs to one harness. Changing the harness starts a fresh conversation.
Changing just the model keeps the conversation. Codex assigns a separate thread ID.
Use the agent-utils session ID for logging, stopping and resuming. Run
`agent-utils sessions describe <session-id>` to see the Codex thread ID.

### Running Codex

Install the Codex CLI on the runner's PATH and sign in with `codex login` as the account
that runs agent-utils. Keep that account's local thread history available across dispatches.
See [the Codex execution loop](examples/codex.yaml) and [harness configuration](docs/configuration.md#agentharness--optional).

The example uses `permission_mode: bypassPermissions` with `i_understand_bypass_permissions: true`.
This passes `--dangerously-bypass-approvals-and-sandbox` on starts and resumes, including
when a `harness:codex` label selects Codex. Issue text can then trigger commands with the
runner account's permissions. Use an externally isolated runner. Other permission modes
use the workspace-write sandbox, which can prevent pushes and GitHub edits.

Codex spend is untracked. A displayed $0 for a Codex dispatch means the cost is unknown.
Dollar budgets and session cost limits cannot enforce a ceiling on Codex runs.

## Install

```bash
go install github.com/seanmcgary/agent-utils/cmd/agent-utils@latest
```

Pin a release when you want a known version:

```bash
go install github.com/seanmcgary/agent-utils/cmd/agent-utils@v0.4.0
```

Prebuilt static binaries for linux and darwin on amd64 and arm64 are attached to each
[release](https://github.com/seanmcgary/agent-utils/releases). Or build from a checkout:

```bash
git clone https://github.com/seanmcgary/agent-utils && cd agent-utils
make install     # into GOBIN, with the VERSION file's value stamped in
```

`@<branch>` only works for a branch whose name has no `/` in it; Go rejects
`@feat/my-branch` as an invalid version string. Use a commit SHA for an unmerged branch.

## Quick start

`agent-utils project init --all-loops` is the fast path, and it is the one to reach for when
you want the standard pipeline: it skips every question and writes all four templates' loop
configurations exactly as the templates have them.

```bash
cd ~/Code/my-repo
agent-utils project init --all-loops
```

```
Created project "my-repo" (/Users/you/Code/my-repo/.agent-utils)
Wrote loop configuration /Users/you/Code/my-repo/.agent-utils/configs/planning.yaml                 (opus/high)
Wrote loop configuration /Users/you/Code/my-repo/.agent-utils/configs/execution.yaml                (sonnet/medium)
Wrote loop configuration /Users/you/Code/my-repo/.agent-utils/configs/pr-review.yaml                (opus/medium)
Wrote loop configuration /Users/you/Code/my-repo/.agent-utils/configs/exec-pr-review-findings.yaml  (sonnet/medium)

WARNING: a loop above runs with permission_mode: bypassPermissions, which disables
every permission prompt on third-party issue text; an instruction hidden in an issue
comment executes. Review these files before the first tick.
Next: agent-utils project --name my-repo loop tick --name planning
```

Everything but four fields comes from the templates verbatim: the labels, both prompt bodies,
the models and efforts above, `permission_mode: bypassPermissions` with its acknowledgement,
no cost ceiling, a 24h timeout, and the retry policy. `master` is the base branch because that
is what every template names — the detected `origin/HEAD` is deliberately ignored, so a
repository whose default branch is `main` needs that one field edited. The four fields that are
not verbatim describe this machine rather than the loop: `repo` comes from the origin remote,
`checkout_base_dir` is `.`, `worktree_dir` is `.agent-utils/worktrees`, and `state_dir` is left
to its derived default. There is no prompt anywhere in this path, including the confirmation
the wizard puts in front of `bypassPermissions` — the warning above is what is left of it, so
read the files before the first tick.

The prompts @-mention the issue's author through `{{.Contact}}`, and the execution loop assigns
its pull request to `{{.Issue.Author}}`. When the author is a bot, as the execution loop's own
pull requests are under a GitHub App, they address the loop's
[`fallback_contact`](docs/configuration.md#fallback_contact) instead, which neither the wizard
nor `--all-loops` sets. Add it to each loop file to name a user or an `org/team-slug`; without
it those prompts mention no one. See [Template variables](docs/configuration.md#template-variables)
for every field a prompt can read.

Because it asks nothing, `--all-loops` works where the wizard cannot: a provisioning script, a
cron job, a fresh checkout over ssh. It needs an origin remote, since there is no way to ask
for the repository, and it refuses to run alongside `--no-loop`. On a project that already has
a loop configuration it does nothing at all, for the same reason the wizard is skipped there.

To choose your own values instead, run `project init` with no flag and answer the wizard. A
hand-made `.agent-utils/configs/` directory is
no longer enough to make something a project — the machine-wide directory
(`~/.agent-utils`) looks like an ordinary directory too, and without an explicit init step a
stray `cd ~ && agent-utils project status` would happily register it as one. `project init`
refuses to run there, and is otherwise the one place a project is born:

```bash
cd ~/Code/my-repo
agent-utils project init
```

```
Created project "my-repo" (/Users/you/Code/my-repo/.agent-utils)
Start from which template?
  Supplies the label defaults below, and the prompt bodies.
  1) planning
  2) execution
[planning]:
Loop name
  Unique in this project. Keys the loop's state, its lock file, and its state directory.
[planning]:
Repository
  owner/name: the GitHub repository this loop watches.
[you/my-repo]:
Checkout base directory
  The work tree root this loop's per-issue worktrees branch from. A relative path is
  resolved against the project root, so "." is the project itself.
[.]:
... asks for every remaining field: worktree and state directories, labels, the agent's
model and permission mode, and retry policy; the three prompt bodies come from the template
already chosen above, not from a question ...
Wrote loop configuration /Users/you/Code/my-repo/.agent-utils/configs/planning.yaml
Next: agent-utils project --name my-repo loop tick --name planning
```

`project init` writes `.agent-utils/config.yaml` with a name (from the directory, or the
positional argument you give it) and a UUID that never changes, then registers the project. If
that name is already taken by another project, a suffix is added and you are told:

```
Created project "lawndominator-2" (/tmp/wsB/lawndominator/.agent-utils)
The name "lawndominator" was already taken by another project, so this one is "lawndominator-2".
Change it by editing /tmp/wsB/lawndominator/.agent-utils/config.yaml
```

Cloning a repository that was already set up somewhere else is the one case where `project
init` does nothing but register it. The committed `.agent-utils/config.yaml` keeps its name and
UUID, the committed `.agent-utils/configs/*.yaml` loops are left alone, and the wizard is
skipped — there is nothing to ask:

```
Registered "my-repo" (0f5c...c31a) at /Users/you/Code/my-repo/.agent-utils with 2 existing loop configurations; nothing else to do.
```

If that committed name already belongs to a *different* project on this machine, init refuses
rather than registering a second project under the same name — a name that matches two projects
makes every later `--name` command act on whichever one ran most recently. Edit the `name:` in
the clone's `.agent-utils/config.yaml` and run init again. (An already-duplicated registry is
caught on the other side too: selecting by an ambiguous name is an error listing both
candidates, and you can select by id or path instead.)

Unless you pass `--no-loop` or `--all-loops`, and unless the project already has at least one loop
configuration, `project init` then walks an interactive wizard that asks for every field the first loop needs — labels, repository, agent model, retry policy — and takes
the three prompt bodies from the template, which you edit in the written file. It writes
`.agent-utils/configs/<name>.yaml`. Run from a script or a cron job (any
non-terminal stdin), it skips the wizard rather than hanging on a prompt that will never come;
add the loop later with `agent-utils project loop new`, which runs the same wizard for a
second (or first) loop on an already-initialised project.

## Commands

Commands split by scope. **Top level spans the machine; `project` acts on one project.**

### Global

| Command | Does |
|---|---|
| `agent-utils list` | Every project on this machine, with each loop's ticks, live dispatches, cost and last tick |
| `agent-utils sessions list [--project <p>] [--loop <l>] [--running] [--orphaned] [--all]` | Every session on this machine, with its project, issue, runs, cost and state |
| `agent-utils sessions describe <id> [--project <p>]` | One session's runs, what each cost, and why any of them failed |
| `agent-utils sessions kill --session <id> \| --issue <n> \| --all --yes [--project <p>] [--loop <l>] [--force] [--timeout <d>]` | Stop a running session: signal its runner, mark the issue stopped, and record the outcome |
| `agent-utils sessions resume --session <id> \| --issue <n> \| --all --yes [--project <p>] [--loop <l>]` | Clear a stopped issue's flags so its next trigger starts fresh |
| `agent-utils logs [--name <loop>] [--session <id>]` | The log of a dispatched agent, for the project in the current directory |
| `agent-utils forget <name\|id\|path>` | Drop a project from the registry, touching none of its files |
| `agent-utils migrate [--dry-run]` | Import state left by the old per-loop databases, and print a report. Not required |
| `agent-utils recost [--dry-run]` | Recompute recorded dispatch costs from the run logs, and print what changed. Not required |
| `agent-utils version` | Version and commit |
| `agent-utils config show [--reveal] \| get <key> \| set <key> <value> \| unset <key> \| webhook ...` | Read and write the machine-wide `~/.agent-utils/config.yaml`: the webhook daemon's URL, bind address and secret |
| `agent-utils config github-app --app-id <n> --private-key <path> \| --unset` | Act as a GitHub App instead of with `GITHUB_TOKEN`, after checking that GitHub accepts the key. See [docs/configuration.md](docs/configuration.md#running-as-a-github-app) |
| `agent-utils listener run [--listen-addr <a>] [--listen-port <p>]` | Run the webhook listener in this terminal until Ctrl-C |
| `agent-utils listener poll [interval]` | Run the loops from a GitHub poll instead of webhook deliveries, for a repository you cannot add a hook to |
| `agent-utils listener install [--listen-addr <a>] [--listen-port <p>] \| uninstall \| status` | Register the listener as an OS service, remove that registration, or inspect it |
| `agent-utils --statsd-addr <host:port> [--statsd-prefix <p>] [--statsd-tags <k:v,...>] <command>` | Global flags, accepted by every command: send DogStatsD metrics. Off unless an address is set. See [docs/configuration.md](docs/configuration.md#metrics) |

### Project

| Command | Does |
|---|---|
| `agent-utils project init [<name>] [--dir <path>] [--no-loop] [--all-loops]` | Create or re-register a project explicitly and, unless `--no-loop` or it already has a loop, walk the loop-configuration wizard for its first loop. `--all-loops` skips the wizard and writes every template's loop configuration verbatim |
| `agent-utils project loop new` | Add another loop configuration to this project, via the same wizard |
| `agent-utils project status` | Identity, file locations, and every loop's state |
| `agent-utils project list` | This project's loop configurations |
| `agent-utils project sessions list` | Every agent session with its issue, runs, cost and state |
| `agent-utils project sessions describe <id>` | One session's runs, what each cost, and why any of them failed |
| `agent-utils project logs` | Watch a dispatched agent, live or after the fact |
| `agent-utils project loop tick --name <loop>` | One reconcile-and-dispatch pass, then exit. This is what cron (and the webhook daemon) runs. `--force` runs it past the breaker cooldown and every retry backoff |
| `agent-utils project loop status --name <loop>` | The reconciled view of one loop: issues, titles, dispatch state, retries |
| `agent-utils project loop reset --name <loop> --issue <n>` | Drop an issue's stored session and worktree so its next trigger starts fresh |
| `agent-utils project register-webhook [--name <loop>] [--yes]` | Register this project's repositories with GitHub as webhook delivery targets, and record each hook id |
| `agent-utils project deregister-webhook [--name <loop>] [--yes] [--force]` | Delete those webhooks at GitHub, by recorded hook id, and forget the records |

Every `project` command takes `--name <project>` to act from any directory, or uses the
project in the current directory when you omit it:

```bash
cd ~/Code/lawndominator && agent-utils project loop tick --name planning
agent-utils project --name lawndominator loop tick --name planning   # from anywhere
```

The outer `--name` is the project, the inner one is the loop. `--project` is an alias for the
outer one if you prefer it spelled out.

## Sessions

A session is one agent conversation. It survives resumes, so an issue keeps a single session
across a park and its answer, and several dispatches share it. That makes a session the unit
to follow when you want the whole story of an issue rather than one run.

A tend does not always mean an agent, though. Whichever trigger calls for one, git attempts
the rebase first, with no agent and no session at all: a stale branch that replays cleanly
against its base costs one fetch, one rebase, and one `--force-with-lease` push, and none of
that is a conversation. Only a conflict escalates to the tend agent described below. A clean
rebase still writes a `rebase` dispatch row — visible in `agent-utils project logs --list`
like any other dispatch — and it is deliberately absent from `agent-utils project sessions
list`, because a row with no session names nothing to list there.

When a rebase does need the agent, that agent gets its **own** session. It does not resume the
issue's, and it never stamps the issue's session row, spends its retry budget, or marks it
succeeded.

It used to resume the issue's, on the reasoning that rebasing is maintenance on work that
conversation already did. Three things retired that. A clean rebase runs no agent at all now, so
what is left for one is a genuine conflict or a reply to review feedback — both described by the
branch, the conflicted hunks and the pull request thread rather than by the conversation that
wrote the code. Resuming also *blocked* the issue for as long as the tend ran, since two processes
on one session identifier is the same hazard as two agents in one branch. And tending is a
project-level policy with a declared host loop now, which is not necessarily the loop that wrote
the branch, so "the issue's session" no longer names one obvious conversation to inherit.

For the same reason, a tend runs the issue's `model:` and `harness:` labels rather than the
loop's defaults: a session identifier only means something to the harness that minted it. When
the recorded harness differs from the one the tend would run — the label was removed, or the
loop's default changed — the tend takes a fresh identifier instead of being handed a
conversation that harness cannot see.

One consequence is worth knowing: while a tend holds the issue's session, the issue itself is
not dispatched. Re-applying the trigger label to an issue that is mid-rebase queues the work
for after it, rather than putting a second `claude` process on one conversation.

```
$ agent-utils project sessions list
SESSION            LOOP       ISSUE  TITLE               RUNS  COST     MODEL   HARNESS  STATE      LAST RUN
cc33-tend-run      planning   57     Fix timezone bug    1     $0.30    opus    claude   succeeded  2026-08-18 21:17
bb22-session-two   planning   57     Fix timezone bug    1     $2.40    sonnet  claude   ORPHANED   2026-08-18 21:12
aa11-session-one   planning   42     Add zone lookup     3     $5.05    opus    claude   succeeded  2026-08-18 20:52
```

A session whose issue or pull request has closed is finished work, so it is left out by
default; `--all` puts it back, marked `CLOSED` in the STATE column, and a footer line says how
many rows were hidden. `--all` is on both `agent-utils project sessions list` and
`agent-utils sessions list`, and is unrelated to the `--all` that `sessions kill` and
`sessions resume` take.

That hiding needs the listener: a close reaches this machine as a webhook delivery, and the
daemon also asks GitHub once at startup which of the issues it still believes are open have
closed since it last ran. On a machine that has never run `agent-utils listener run`, nothing
is ever marked closed and the report is what it always was.

`ORPHANED` marks a session whose dispatch is still recorded as running but whose process is
gone. `MODEL` and `HARNESS` are what the most recent dispatch ran under: its `model:` or
`harness:` label override when it carried one, otherwise the loop's configured values. Both
show `-` when the loop's configuration can no longer be read, which is what a renamed or
deleted loop leaves behind.

`agent-utils sessions list` is the same report for the whole machine. It adds a PROJECT column
and reads every registered project in one pass:

```
$ agent-utils sessions list
PROJECT          SESSION                                LOOP         ISSUE  TITLE                    RUNS  COST      MODEL   HARNESS  STATE      LAST RUN
lawndominator    9b94f0e1-7d39-4960-8c84-58f2d830217b   execution    51     Fix timezone bug         1     $0.28     opus    claude   succeeded  2026-08-20 10:58
agent-utils      fbad5873-023d-48a5-8b4f-d8cc4e3e34bf   planning     42     Add zone lookup          3     $5.05     opus    claude   running    2026-08-20 10:55
agent-utils      3c1d0a77-5e2b-4f18-9a30-6b7c8d9e0f11   planning     42     Add zone lookup          1     $2.40     sonnet  pi       ORPHANED   2026-08-20 09:12

Follow one with: agent-utils project --name <PROJECT> logs --session <SESSION>
```

| Flag | Effect |
|---|---|
| `--project <name\|id\|path>` | Restrict to one project. The same selector `forget` takes |
| `--loop <name>` | Restrict to loops with this name |
| `--running` | Only sessions whose agent is still alive |
| `--orphaned` | Only sessions marked running whose process is gone |
| `--all` | Include the sessions of closed issues and pull requests |

Pass `--running` and `--orphaned` together to see both. A project the registry no longer names
shows the first eight characters of its identifier instead, and a row left by the pre-project
database layout shows `(unclaimed)`.

The two commands spell the loop filter differently, because the machine-wide one needs
`--project` and `--loop` on one command and cannot have two flags called `name`:
`agent-utils project sessions list` takes `--name <loop>`, and `agent-utils sessions list` takes
`--loop <loop>`.

Follow a session from the machine-wide list with `agent-utils project --name <project> logs
--session <id>`. The project selector is needed because top-level `logs` resolves the project
from the current directory.

### What happened to one session

`sessions list` carries one row per session, so a session whose first run succeeded and whose
next three failed shows only the last state, and never says why. `sessions describe` is that
missing account:

```
$ agent-utils sessions describe 369ff362-714b-49d2-9a8d-eb2cd4680f6b
session 369ff362-714b-49d2-9a8d-eb2cd4680f6b
  project  lawndominator      loop   execution
  issue    #183 feat: add to shed UI refresh
  harness  pi (deepseek/deepseek-v4-flash-0731)
  pr       #186

  RUN   KIND    STATE      COST      DURATION  WHEN
  110   start   succeeded  $0.43     2h28m     08-30 22:21
  118   tend    failed     $0.00     0s        08-31 09:51
        └ No conversation found with session ID: 369ff362-714b-49d2-9a8d-eb2cd4680f6b

  1 of 2 runs failed.
  Run 118 ran under claude, but the session was created by pi: a session id means
  nothing to a harness that did not mint it.
```

It needs no `--project`: the session identifier already names one. `agent-utils project
sessions describe <id>` is the same report scoped to the project you are in.

Three things in it are worth knowing about:

- **The harness is the CREATING run's**, not the newest run's. `sessions list` shows the
  newest, and a tend carrying no override resolves to the loop's defaults — so a session whose
  work ran under pi would otherwise be reported as a claude session.
- **A repeated identical failure is called out**, because a loop failing the same way every
  tick will keep failing that way. That is a different problem from runs that failed for
  unrelated reasons, and the two are never reported alike.
- **A run under a harness the session did not start with is named.** A session identifier
  only means something to the harness that minted it, so such a run either fails at once or
  silently loses the conversation.

The reason under a failed run is what the harness itself said, recorded when the run finished.
Runs that finished before this was recorded show their exit status instead. For the full
transcript of one run, `agent-utils project logs --dispatch <RUN>`; for its raw standard error,
add `--stderr`.

### Stopping a session

`agent-utils sessions kill` and `agent-utils sessions resume` stop and restart one issue's
dispatch, from any directory:

```bash
agent-utils sessions kill    --session <id>
agent-utils sessions kill    --issue <n> [--project <p>] [--loop <l>]
agent-utils sessions kill    --all --yes [--project <p>] [--loop <l>]
agent-utils sessions resume  --session <id> | --issue <n> | --all --yes
```

| Flag | Effect |
|---|---|
| `--session <id>` | The target, by session identifier |
| `--issue <n>` | The target, by issue number. Needs `--project`, or run from the project's directory. Needs `--loop` too if the number matches more than one loop |
| `--all` | Every running dispatch (`kill`) or every stopped issue (`resume`) matched by `--project` and `--loop` |
| `--project <name\|id\|path>` | Narrow `--issue` and `--all` to one project |
| `--loop <name>` | Narrow `--issue` and `--all` to one loop |
| `--yes` | Skip the confirmation prompt `--all` otherwise requires |
| `--force` (`kill` only) | SIGKILL the agent's process group and the runner, instead of waiting for a graceful exit |
| `--timeout` (`kill` only) | How long to wait for the runner to exit after SIGTERM. Default 30s |

Exactly one of `--session`, `--issue`, or `--all` is required. `--all` is destructive, so it
needs `--yes` outside an interactive terminal, and prompts for confirmation inside one.

`kill` sets a `stopped` flag on the issue **before** it signals anything. This holds the issue:
without the flag, the next tick would see the trigger label, find no running dispatch yet, and
start a second agent on the same issue. `kill` then sends SIGTERM to the runner and waits for it
to exit.

`resume` clears the flag, so the loop may dispatch the issue again. It refuses while the
runner is still alive — signal it with `kill` first.

Both states show up where you already look:

- `agent-utils sessions list` shows `STOPPED` in the STATE column.
- `agent-utils project loop status` shows `stopped` in its state column, and lists every
  stopped issue with its reason underneath the table.

An invalid `model:`/`harness:`/`effort:`/`budget:` label (see
[Configuration](#configuration)) sets the same flag, with the label's error as the reason.
`sessions resume` clears that too, once the label is fixed.

Three limits, stated plainly:

- `--force` will not signal an agent whose runner cannot be verified. An issue orphaned by a
  runner that was killed some other way (not through this command) must be stopped by hand.
- `resume` is refused while the runner still verifies as alive.
- If the runner outlives `--timeout`, the issue stays safely stopped, but the agent keeps
  running. Retry with `--force`.

## Watching a run

`loop tick` starts agents and exits, by design: it runs from cron and must not block. The
agents keep writing, and `logs` is how you watch them.

```bash
agent-utils project logs --list                 # recent dispatches and their ids
agent-utils project logs -f                     # follow the newest one live
agent-utils project logs --session aa11-...     # a whole session; no --name needed
agent-utils project logs -f aa11-...            # the same, as a bare argument
agent-utils project logs --issue 42             # the newest dispatch for one issue
agent-utils project logs --dispatch 17          # one dispatch exactly
```

`--session` needs no `--name`: a session identifier already names its own loop. The
identifier may also be given as a bare argument, which is the shape `logs -f <session>`
takes; giving both spellings different values is refused rather than resolved by precedence.

The transcript is rendered rather than dumped — session start, the agent's text, each tool
call and its result, and a closing line with turns, cost and duration. Where claude reports
the session's running total, the closing line shows the run's own cost with the session total
beside it. Thinking blocks and token counters are hidden.

| Flag | Effect |
|---|---|
| `-f`, `--follow` | Stream while the agent is alive, then stop. Following a finished run exits rather than hanging |
| `--thinking` | Include the agent's thinking blocks |
| `--raw` | Print the stream-json verbatim |
| `--stderr` | The agent's standard error instead |
| `--runner` | The runner's own log, for a dispatch that failed before the agent started |
| `--path` | Print the log file path and exit, for piping elsewhere |
| `--limit` | How many dispatches `--list` shows |

Each dispatch writes three files under `{state_dir}/logs/{loop}/`:

| File | Contents |
|---|---|
| `{kind}-{issue}-{timestamp}.jsonl` | The agent's stream-json transcript |
| `{kind}-{issue}-{timestamp}.jsonl.stderr` | The agent's standard error |
| `runner-{dispatch}.log` | The detached runner's own log |

All three are mode `0600`: a transcript records everything the agent read and ran.

## Configuration

One YAML file per loop, in `.agent-utils/configs/`. A loop's name is the `name:` field inside
the file, not the file name, and it must be unique within a directory.

Loop state lives in one database for the machine, at `~/.agent-utils/state.db`. Every row is
keyed by the project's UUID, so no project ever reads another's issue state, dispatches or
sessions. `state_dir` still holds each loop's tick lock and its log tree, under
`<project>/.agent-utils/state/<loop>/` by default. Only the database moved. `~/.agent-utils`
also holds `config.yaml` (the machine-wide settings `agent-utils config` edits — see
[Webhooks](#webhooks)), `env` (the `GITHUB_TOKEN` file `agent-utils config token` writes, read by
[Cron](#cron) and [Webhooks](#webhooks); not needed when you run as a
[GitHub App](docs/configuration.md#running-as-a-github-app)), `listener.pid` and `listener.lock` (the lock is the
liveness source `listener status` trusts, and `status` removes a pidfile whose lock is free,
because that pidfile was left by a process that died without shutting down), and the webhook
listener's own logs.

`agent-utils project loop new` writes a loop file for you, by asking; **[`docs/configuration.md`](docs/configuration.md)
remains the reference for editing one by hand** — what each field means, what reads it, and
what happens if you get it wrong. `examples/` holds four complete working files that form one
chain, each loop's `trigger` being the loop before its `terminal`:

| Loop | Trigger | Ends at | Does |
|---|---|---|---|
| `planning.yaml` | `status:ready-for-spec` | `status:ready-for-plan-review` | spec and plan, parked for you to read |
| `execution.yaml` | `status:ready-for-execution` | `status:ready-for-pr-review` | builds the branch, opens the pull request |
| `pr-review.yaml` | `status:ready-for-pr-review` | `status:ready-for-findings-exec` | runs the stronger model over the branch and posts a findings comment — it decides, it does not fix |
| `exec-pr-review-findings.yaml` | `status:ready-for-findings-exec` | `status:ready-for-review` | applies that findings comment, one fresh subagent per file group, then hands the pull request to you |

**Every loop works the same way and knows nothing about its neighbours.** It declares four labels
— queued, working, stuck, done — and ends by applying the last one and stopping. The chain exists
only because you chose one loop's `terminal` to be the next one's `trigger`; that is a fact about
the strings, not something either file asserts. Add, remove or reorder a stage by changing label
values, and no other loop file needs editing.

**An issue takes exactly two human touches**, and both are places where the chain simply stops:
nothing triggers on `status:ready-for-plan-review`, so you read the plan and apply
`status:ready-for-execution` yourself; nothing triggers on `status:ready-for-review`, so you read
the pull request and merge. Between them each agent applies the next trigger as its own strictly
final action, after its last push, so a second agent never starts on a branch the first is still
writing to.

The first two loops are ported from the reference planning and execution orchestrators. The last
two used to be one loop that reviewed and fixed in a single session; splitting them is what lets
the review run a strong model on a small budget while the fixing runs a cheaper one in a fresh
context per fix. `examples/pi.yaml` is the execution loop again under the `pi` harness, not a
fifth stage. If you are running the older three-loop chain,
[`docs/review-loop-split.md`](docs/review-loop-split.md) is the propagation and migration guide —
what changes in each file, in what order, and where work already in flight lands.

**Two settings are not in any loop file**, because they are questions no single loop can answer.
They live in the project descriptor, `.agent-utils/config.yaml`:

```yaml
tend:
  enabled: true
  loop:    exec-pr-review-findings   # whose rows host the dispatches
  label:   status:ready-for-review   # which pull requests to keep rebased
  model:   sonnet                    # a tend's job is small; a cheap model does it
epic:
  loop: planning                     # the one loop that may promote epic siblings
```

Tending keeps a repository's open pull requests rebased and answers review activity on them, so it
describes the repository rather than any loop's issue lifecycle; `tend.label` points at the state
where a pull request waits longest, which is your merge queue. See
[Project settings](docs/configuration.md#project-settings-tend-and-epic).

A label on an issue can also override, for that issue alone, which model, harness, or effort
level a dispatch uses: `model:<value>`, `harness:<value>`, `effort:<value>`. These are always
active — no configuration field enables them. See
[Agent overrides from labels](docs/configuration.md#agent-overrides-from-labels) for the syntax,
the rejection rules, and why an invalid label stops the issue instead of falling back to the
configured value.

**Metrics are optional and off by default.** Set `--statsd-addr` (or `AGENT_UTILS_STATSD_ADDR`) to
a DogStatsD agent such as `127.0.0.1:8125` and agent-utils sends dispatch outcomes, cost, duration,
retries, parks, tend and rebase counts, webhook counts and the GitHub rate-limit gauge over UDP.
`--statsd-prefix` and `--statsd-tags` adjust the names and add global tags. `listener install`
writes the configuration it runs with into the service definition. See
[Metrics](docs/configuration.md#metrics) for the full list of metrics and tags.

## Migration

State used to live in one SQLite file per loop, at `{state_dir}/state.db`. Those files are
imported into the canonical database automatically, the first time any command touches the
project. There is nothing to run, and so nothing to forget.

The old files are never deleted. A `MIGRATED.txt` note is left beside one that has been read
for the last time. A runner started by the old binary keeps writing the old file, because an
upgrade does not change a running process, so that file stays open and is read again until it
is idle.

`agent-utils migrate` sweeps every registered project and prints what it did. Run it when you
want the report, not because anything waits on it. `--dry-run` writes no state and touches no
legacy file:

```
$ agent-utils migrate --dry-run
Dry run: no state was imported and no legacy file was touched.
Opening the canonical database still brought its schema up to date;
that part cannot be avoided.

Nothing left to import. Every registered project's state is already
in the canonical database.
```

### Dispatch costs

A run's cost is what that run alone spent, read from claude's result line. Recent claude
versions report `total_cost_usd` as the session's running total and add
`model_usage_since_last_result`, whose cost is the run's own; when that field is present, it is
what agent-utils records. Older versions, which lack it, reported `total_cost_usd` per run, and
that is recorded as is. pi reports per-message costs, which are summed.

Releases before v0.29.0 recorded `total_cost_usd` whatever it meant, so every resume of a session
re-counted the runs before it. The first time any command opens the state database after an
upgrade, it re-reads the log of every run recorded before the fix and stores the run's own cost.
There is nothing to run. A run whose log is missing keeps its recorded cost and is marked
unverified. `agent-utils recost` prints what that pass changed or would change; `--dry-run` writes
nothing:

```
$ agent-utils recost --dry-run
Dry run: no cost was written.

SESSION    LOOP             ISSUE  RUNS        BEFORE        AFTER
74a6fe4…   execution        1063   250      $2457.13      $160.09

Would settle 251 dispatches: 250 changed, $2457.45 recorded before, $160.41 after.
```

## Security

A loop dispatches an agent that runs with permission prompts disabled, inside a git worktree,
on text written by other people. Issue bodies, issue comments, and pull request bodies are
UNTRUSTED input. An instruction hidden in a comment executes.

Point a loop only at a repository whose issue and pull request population you trust. The
engine reduces the blast radius in three ways, none of which is a substitute for that rule:

- The agent process gets a filtered environment, at both hops (the detached runner and the
  agent itself). With `GITHUB_TOKEN`, the variable is removed from it. When a [GitHub App](docs/configuration.md#running-as-a-github-app)
  is configured, the agent's environment never holds an installation token either; `gh` and
  git fetch one through `agent-utils internal gh-token` and `agent-utils internal git-credential`.
  That token covers **every repository the app's installation covers**, not only the
  dispatch's repository, and the agent runs with `bypassPermissions`. The installation's
  repository selection is the only boundary on what an agent can read and push to. See
  [token mechanics](docs/configuration.md#running-as-a-github-app), and
  `github_app.token_scope: repo` for per-repository tokens.

  **This does not make the agent unprivileged.** It keeps `HOME` and `SSH_AUTH_SOCK`, because
  it has to push branches and use `gh`. Anything readable by your user is readable by the
  agent: `~/.config/gh/hosts.yml`, `~/.ssh`, git credential helpers, the `~/.agent-utils/env`
  file this README tells you to create, and `~/.agent-utils/config.yaml`, which holds the
  webhook HMAC secret. Treat the environment filter as
  defence in depth, not as a boundary. If you need a real boundary, run the loop as a separate
  user with its own `HOME` and a narrowly scoped token. In app mode the agent's token
  already reaches every repository in the installation, and because the app's private key is
  readable by the same user, it can mint one for any installation of the app. Install the app
  on the loop repositories (and the repositories their blockers live in) only, and run the
  daemon as a dedicated user if you need a real boundary.
- Only a pull request opened by an OWNER, MEMBER, or COLLABORATOR, whose head branch lives in
  the target repository, is ever linked to an issue or tended. As a GitHub App, two more
  authors pass: the app's own bot (by login or user id, so dependabot and other bots do not),
  and a CONTRIBUTOR or NONE author whom the collaborator permission endpoint reports as
  `admin`, `maintain` or `write`. That second rule exists because an org member whose
  membership is private reads as CONTRIBUTOR to an app. A fork is never trusted, whatever its
  author's permission. See [Running as a GitHub App](docs/configuration.md#running-as-a-github-app).
- `bypassPermissions` requires `i_understand_bypass_permissions: true` in the loop config.

A loop with `agent.harness: pi` keeps the same posture. `pi -p` is non-interactive and runs
tools with no gate, like claude with permission off, and the filtered environment still strips
`GITHUB_TOKEN` at both hops, and in app mode no installation token reaches the environment. pi reads its own provider credentials from disk, not from the
agent environment. For the worktree, trust of `AGENTS.md`/`CLAUDE.md` follows pi's
`defaultProjectTrust`; keep an open trust default off for a loop whose worktree is fed with
untrusted issue text. See [docs/configuration.md](docs/configuration.md#agent-harness-optional).

The `model:`, `harness:`, `effort:`, and `budget:` override labels (see
[Configuration](#configuration)) are always active and grant no new code execution: GitHub
already restricts the label permission to a collaborator with triage access or above, and that
collaborator's issues already run an agent with a repository-write token. What the labels add is
the choice of which binary runs, which model is billed, and how much one session may cost before the loop parks it. An invalid label stops the issue
rather than falling back to a default, and clearing that flag needs `sessions resume` run on the
loop's own machine — so a label applied from GitHub can halt an issue that only a local operator
can restart. See [Stopping a session](#stopping-a-session).

A `harness:` label is never refused for a setting the chosen harness does not implement. The
settings — `agent.permission_mode`, `agent.max_budget_usd`, `agent.background_tasks`
— are simply **ignored** when the effective harness is `pi`, which has no permission model, no
cost-ceiling flag and no background-task switch; `pi -p` already runs tools with no gate. So a
`harness:` label changes which binary runs — and therefore which model provider's credentials
are used, which of that loop's environment is exposed to the agent, and whether the configured
permission mode and cost ceiling apply at all — with **no additional gate**. This is accepted,
deliberate behaviour: the label permission is already collaborator-only, and the same
collaborator's issues already run an agent with a repository-write token. Do not put a loop on
`pi` — or leave `harness:` reachable — where an untrusted collaborator dropping those two
bounds is a concern.

The webhook listener adds one more thing worth naming plainly: it accepts a request from the
internet that starts an agent. That is a stronger claim than "a cron job reads issues on a
timer," so it is verified accordingly. Every delivery is checked with HMAC-SHA256 over the raw
request body; a `sha1=` signature is refused no matter which header carries it, closing the
downgrade GitHub's own client library would otherwise allow; and an empty `webhook.secret`
makes the listener refuse to serve at all, rather than start up "verifying" deliveries against
a key an attacker also knows. What the listener changes is the delay: an issue comment used to
wait for the next cron tick before an agent read it, and now it does not. It does not change
the trust rule above — point a loop, webhook-driven or not, only at a repository whose issue
and pull request population you trust.

`listener install` widens the privilege boundary further still: on Linux it calls `sudo` and
registers a root-owned, boot-persistent systemd unit, and on both platforms it refuses to
install against a binary path another local account could replace. See
[Recovering from a crash](#recovering-from-a-crash) for what those privileged steps are and why
each one needs root.

## Cron

Cron is optional. `loop tick` is what any driver runs — a cron entry, or the webhook listener
on a GitHub delivery — and the per-loop lock (`internal/lock`) makes it safe to run both at
once: an overlapping tick simply finds the lock held and exits rather than double-dispatching.
Keep the cron entry after the listener is running. It is not only a heartbeat for a quiet
repository or a proxy that is briefly down: the daemon's merge, push, and periodic tend
triggers all run only where the daemon runs, so the full sweep is what notices a retry
deadline on an issue nobody touched, and it is the only thing that notices any of the above at
all on a machine with no daemon.

Do NOT put the token inline in the crontab. cron runs the whole line through `/bin/sh -c`, so
a `VAR=value command` prefix puts the token in the shell's argument list, where `ps` shows it
to every user on the machine.

Put it in a file instead:

```bash
agent-utils config token
```

That checks for a token you already have before asking for one: `$GITHUB_TOKEN` is used as it
stands, and otherwise a token from `gh auth token` is offered as the prompt's default, which
Enter accepts. Neither is ever echoed — you see a masked fingerprint like `ghp_…AB12` — and with
neither available it prompts for the token without echoing it. Either way it writes
`~/.agent-utils/env` at mode `0600`, creating the file if it is not there and leaving every
other line in it alone. Scripting a machine build? Pipe it in — `echo "$TOKEN" | agent-utils
config token`, which beats `$GITHUB_TOKEN` when both are there — or write the file by hand,
which is all the command is doing:

```bash
install -m 600 /dev/null ~/.agent-utils/env
echo 'export GITHUB_TOKEN=ghp_...' >> ~/.agent-utils/env
```

To act as a GitHub App instead of with a personal token, see
[docs/configuration.md](docs/configuration.md#running-as-a-github-app).

```cron
*/15 * * * * . $HOME/.agent-utils/env && /usr/local/bin/agent-utils project --name lawndominator loop tick --name planning >> $HOME/.agent-utils/planning.log 2>&1
```

Naming the project explicitly is what makes the entry independent of cron's working directory.
Passing `--config` with an absolute path works too and skips discovery entirely.

## Webhooks

The webhook listener turns a GitHub delivery — an issue labeled, a comment posted, a pull
request updated — directly into a `loop tick`, instead of waiting for the next cron interval.
A delivery acts on the issue it names. There are five exceptions.

Two are on a `pull_request` delivery. A pull request that **closes**, merged or not, has its
`pr-<N>` worktree removed, along with the `issue-<M>` worktree of the issue it closes, once
neither has a live dispatch. That deletes files: the live-dispatch guard protects work in
progress, not uncommitted or unpushed work sitting in an idle worktree, and only a trusted
pull request's `Closes #M` is honoured (see [Security](#security) for what is trusted, which
differs when running as a GitHub App). And a pull request **merged** into `default_branch`
arms a tend sweep, which acts on pull requests the delivery never names.

The third is a `push` delivery, which names no issue at all: its subject is a branch, and the
only work it can start is that same sweep.

**Tending is its own dispatcher, not a loop's job.** A project that enables it in
`.agent-utils/config.yaml` gets one more delivery target beside its loops, under the reserved name
`tend`: its own agent, its own session per dispatch, its own worktrees. A delivery naming an issue
reaches it exactly as it reaches a loop, which is how a `pull_request_review` is answered within
seconds. Inspect it like a loop — `project loop status --name tend`, `project loop tick --name
tend`, `project logs --name tend`, `sessions list --name tend`.

Three things arm a **tend sweep**, which acts on pull requests no delivery named:

- **A merge into `default_branch`.** GitHub sends a `pull_request` delivery with `merged: true`
  on the close action, and that merge is what makes every other open pull request stale while
  naming none of them.
- **A push to `default_branch`.** Someone pushing straight to the base branch — no pull
  request, so no merge event — makes every open pull request stale the same way a merge does,
  and the daemon now subscribes to `push` deliveries to catch it.
- **A periodic check**, on a timer independent of any delivery. It runs only while the
  listener runs — a machine with no daemon gets none of the three triggers above, and
  `project loop tick --name tend` under cron is its only safety net. Each pass reads the refs the
  dispatcher's own fetch already updated; when nothing is behind it makes no GitHub call at all,
  so it costs nothing to leave running. See [`tend_interval`](#tend_interval) below for how often
  it fires.

Whichever trigger fires, the sweep tries a plain git rebase before it dispatches anything —
see [Project settings](docs/configuration.md#project-settings-tend-and-epic) for what that
changes. It is capped either way.

The fourth exception is on an `issues` delivery reporting a **close**: when the closed issue
is a sub-issue of an epic, the delivery also sweeps that epic, promoting sibling sub-issues the
delivery never names — see [Epics](#epics). A close as completed also re-decides every issue
that declared the closed one a blocker and carries some loop's waiting label, in whichever
repository it lives — see [Waiting on another issue](#waiting-on-another-issue).

The fifth is a `workflow_run` delivery, which names no issue at all. Only a **completed** run is
acted on, and only when some loop's [`wait_for_checks`](docs/configuration.md#wait_for_checks)
names that workflow: it re-decides that loop's waiting issues blocked by an issue in the run's
repository, which usually means issues in another repository. A completed run nothing waits on
does nothing past the accepted-delivery line, and the `requested` and `in_progress` actions are
answered 204 before they are logged at all.

Every close and every reopen — of an issue or of a pull request — is also recorded locally,
which is what lets `sessions list` leave finished work out of its table. It is written before
the token is read and before any loop is opened, so a delivery whose real work fails still
records the fact. The listener asks GitHub for the rest once, as it starts: one open-issue and
one open-pull-request listing per repository, covering everything that closed while it was
down. It is not repeated on a timer — while the daemon runs, deliveries are the source of
truth — and it asks only about issues not already known to be closed, so a machine with years
of history does not re-check that history on every restart.

Otherwise, a delivery says "something about this issue changed, figure out
what and dispatch the right executor." The daemon fetches that issue and decides it — the epic
sweep above is the one case where deciding it means reading further, into the epic's other
children — but it does not read every open issue and every open pull request in the repository,
which is what a full reconcile costs in tokens and rate limit on every delivery, per project
watching that repository. Pull requests share the issue number space, so a `pull_request` event is resolved to
the issue its pull request closes (`Closes #N` in the body); a pull request that closes no issue
is a no-op. The `accepted delivery` line in the log names the issue, so a delivery can be matched
against the dispatch it caused.

One edit is many deliveries. GitHub sends one `issues` event **per label**, so removing three
labels and adding one — a single edit in the UI — arrives as four deliveries inside half a
second, and the first of them can read the issue half edited: the old status label already
gone, the new one not yet added. Each issue therefore has a short **delivery window**. The
first delivery ticks at once, the deliveries that arrive while the window is open are collapsed
into one trailing tick when it closes, and that trailing tick is the one guaranteed to have
seen the edit whole. The window is two seconds and per issue, so a burst on one issue never
delays another, and it is not configurable per loop: it describes how GitHub sends events, not
anything about a project.

A tick that decides nothing because an **agent is already working that issue** looks again
rather than giving up. This is the case that used to strand work: an execution agent sets the
handoff label before it exits, the next loop's deliveries all land while that agent is still
running, every one of them declines, and the issue then sits at its trigger label until some
unrelated event happens to tick the loop again. The re-look waits a minute and asks the
dispatch rows and the process table — not GitHub — so waiting out an eight-hour agent costs a
row read and a `kill(0)` a minute rather than eight hours of API calls. It runs a real tick
only once the agent's process is gone, and stops re-arming when it does.

The daemon is the fast path; cron remains the safety net. A `loop tick` is still a full sweep,
and it is what catches the work no event names — a retry deadline on an issue nobody touched,
and on a machine with no daemon, everything above: the merge, push, and periodic tend
triggers all belong to the listener, so cron alone is what a machine with no daemon has. Both
can run at once: the per-loop lock makes an overlapping tick harmless.

Set it up in this order:

```bash
agent-utils config token                 # uses $GITHUB_TOKEN or gh's token if there is one, else
                                         # prompts without echoing; writes ~/.agent-utils/env 0600
agent-utils config webhook --enable --url https://hooks.example.com/webhook
agent-utils project register-webhook
agent-utils listener install
```

On Linux, that last command asks for your `sudo` password and registers a root-owned unit that
starts at boot; see [Recovering from a crash](#recovering-from-a-crash) below for what it does
and why it needs root.

`agent-utils listener run` speaks plain HTTP and never terminates TLS itself — it expects
nginx, cloudflared, or ngrok in front of it to do that. `webhook.url` is therefore the proxy's
public URL, not the listener's own bind address, and it must be `https`: over plain HTTP both
the delivery body and the `X-Hub-Signature-256` header that authorizes running an agent would
cross the internet in the clear, replayable by anyone who observed one. The only exception is
a loopback host (`http://localhost:...` or `http://127.0.0.1:...`), allowed so a local
end-to-end test needs no certificate. The listener itself binds `127.0.0.1:8787` by default —
`0.0.0.0` would accept deliveries from anything on the local network before you asked for
that — so the reverse proxy is also what makes it reachable from GitHub at all. Point the proxy
at `POST /webhook`; it also serves `GET /healthz`, unauthenticated, for the proxy's own health
check. Change the bind address or port with `agent-utils config set webhook.listen_addr` /
`webhook.listen_port`, or override either for a single run with `listener run --listen-addr`
/ `--listen-port` (`listener install` writes its override into the service definition (the
launchd property list on macOS, the systemd unit on Linux), not into `config.yaml` — `config
show` still reports the configured value, not what the installed agent actually binds).

#### `tend_interval`

`tend_interval` is the other machine-wide setting the listener reads, and it is also set with
`agent-utils config set` — for example `agent-utils config set tend_interval 30m`. It controls
how often the periodic tend check described above runs, for the tending loop of every registered
project. The default, when it is unset, is `15m`; the check is cheap when
nothing is behind, so this is tuned by how soon a stale branch should be noticed, not by what
the check costs. The minimum is `1m`: each pass fetches and opens a database once per tending
loop of every registered project, so a smaller value is a spin rather than a fast setting, and
`config set` refuses one. Setting it to `0` disables the periodic check only — the merge
trigger, the push trigger, and cron's full sweep all still reach the rebase path, so this does
not turn tending off; `tend.enabled: false` in the project descriptor does that. The periodic check still gates on
staleness alone, whatever `tend_interval` is set to: review activity is not visible from a local
checkout, so it reaches a loop only through its own `pull_request_review` or
`pull_request_review_comment` webhook delivery, never through this timer.

As it comes up, a foreground `listener run` prints the routing table it will use — every
repository it will accept deliveries for, and the loops each one dispatches. This is the
"did my setup work" check, and it is the first thing to read when a webhook seems to do
nothing:

```
listening for deliveries on 2 repositories (configured locally; GitHub is not asked):
  acme/widgets
    widgets/planning
  mcgarylabs/lawndominator-monorepo
    lawndominator/execution
    lawndominator/planning

skipped, and therefore not routed:
  ghost (/Users/you/old-project/.agent-utils): the project directory no longer exists
  lawndominator/broken.yaml: cannot load config: parse config ...: yaml: unmarshal errors: line 2: field this_key_does_not_exist not found in type config.Config
```

That table comes from the loop configurations on THIS machine, and nothing else: it does not
ask GitHub whether a webhook is really registered for those repositories, which would need an
API call per repository and a token on the startup path (`project register-webhook` is where
that happens). The `skipped` block is everything the same scan a delivery uses had to pass
over — a registered project whose directory is gone, a project with no `configs/` directory,
a loop file that does not load — so a silent misconfiguration shows up at startup rather
than never. `listener install` prints nothing of the sort: it registers the service (a launchd
agent on macOS, a systemd unit on Linux) and returns without serving. On macOS the agent it
installs writes this table to `~/.agent-utils/listener.stdout.log` at every login; on Linux it
goes to the journal instead (`journalctl -u agent-utils-listener`).

When the scan finds no loops at all, the banner says so loudly, because that daemon still
verifies signatures and returns 200 for every delivery before doing nothing with it:

```
NOT LISTENING FOR ANYTHING: no loop on this machine watches any repository.
This listener will still verify and accept GitHub deliveries, and then do
nothing with them. Either:
  * no project is registered on this host -- run `agent-utils project init`
    in each project, and `agent-utils list` to see what is registered; or
  * no loop configuration in .agent-utils/configs declares a `repo:`.
```

The listener needs the same `~/.agent-utils/env` file the [Cron](#cron) section has you
create, with `GITHUB_TOKEN` in it (or a GitHub App, see
[docs/configuration.md](docs/configuration.md#running-as-a-github-app)): `listener run` refuses to start without one, and once
running, the daemon re-reads it on every delivery so a rotated token needs no restart. If you
have not stored one yet:

```bash
agent-utils config token
```

`listener run` also offers that prompt itself when the file does not exist and you are at a
terminal, so the setup above works even if you skip this step — and it discovers a token the
same way, so with `$GITHUB_TOKEN` set or `gh` logged in there is nothing to type. It only
offers: with no terminal
(launchd, systemd, cron, CI) it fails with instructions instead, because a prompt nobody can answer
would hang the daemon forever. And it only offers for a MISSING file — a wrong mode, a symlink,
or a file owned by another account still fails outright, since something put a credential file
into that state and you should look at it rather than overwrite it.

`agent-utils project register-webhook` reads the repositories your project's loops watch and
registers (or updates) a GitHub webhook on each, pointed at `webhook.url` and signed with
`webhook.secret`. It asks for confirmation before it does — this grants GitHub the right to
trigger agent dispatch — unless you pass `--yes`, and it refuses to run unattended (no
terminal, no `--yes`) for the same reason a config wizard does. Run it again after
`config webhook --rotate-secret`: GitHub returns a hook's secret obfuscated, so there is no way
to detect that a hook's secret is stale short of always re-pushing it.

**Run it again for `push` too.** `push` is a new event this listener subscribes to, so every
repository already registered before this change needs `register-webhook` re-run to pick it
up — a hook registered under the old event list is not updated by anything else. Doing that
needs a token with **admin** on the repository, not `maintain`: reading a repository's own
webhooks (`GET /repos/{owner}/{repo}/hooks`) 404s for a `maintain` token exactly the way a
missing scope does, which is easy to mistake for "no webhook registered" rather than "wrong
scope." The token in `~/.agent-utils/env` needs upgrading to `admin` before re-running the
command. Until that is done, the merge trigger and the periodic tend check still work
unchanged; only the push trigger waits on it.

**And again for `workflow_run`.** It is the newest event in the list, for loops that set
[`wait_for_checks`](docs/configuration.md#wait_for_checks): a waiting issue is released the
moment the named workflow goes green on its blocker's merge commit only if the BLOCKER's
repository delivers `workflow_run`. Re-run `register-webhook` in the project that watches that
repository (exchange-service, in the example below); until then the release still happens, but
only at the next `loop tick` under cron or the next daemon start. A loop with a waiting label and
no `wait_for_checks` needs nothing new: it is released on the `issues` close every hook already
carries.

Each registration is recorded in the canonical state database, keyed by project and
repository, with the hook id GitHub assigned and the URL it was registered with.
`agent-utils project status` prints that under `WEBHOOKS`, one line per repository, so
"is a webhook actually registered for this repo, and which one" is answerable without
opening GitHub:

```
WEBHOOKS
  acme/widgets                         hook 512334891 (https://hooks.example.com/webhook)
  acme/quiet-repo                      not recorded
```

The id is what makes a changed `webhook.url` survivable. Registration matches the recorded
hook first and only then falls back to matching a delivery URL, so changing `webhook.url` and
re-running `register-webhook` MOVES the existing hook to the new endpoint instead of creating
a second one beside it — which is what used to happen, leaving the first hook delivering to a
dead address with nothing on this machine naming it.

`agent-utils project deregister-webhook` is the other half: it deletes each repository's hook
at GitHub **by the recorded id**, then forgets the record. It takes the same `--name <loop>`
selector and the same `--yes` rule as registration, and it needs neither `webhook.url` nor
`webhook.secret` — deleting addresses the hook by id and writes no secret — so it still works
after you have unset the webhook configuration. Three cases are worth knowing:

* **A hook you already deleted in GitHub's UI** answers 404. That is treated as success: the
  record is removed and the command exits zero, because failing would leave a row nothing
  could ever clear. (GitHub answers a token missing the `admin:repo_hook` scope with 404 too,
  so the message says as much — if deliveries continue, check the scope.)
* **A repository registered before ids were recorded** has no record, so the command falls
  back to finding a hook whose URL matches the current `webhook.url`, and says that is what
  it did. If neither exists, it reports "nothing to deregister" and exits zero.
* **A hook two projects share** — both watching one repository through one `webhook.url`, so
  the second registration found and edited the first's hook and recorded the same id — is
  REFUSED. Deleting it would silently stop the other project's deliveries, so the command
  names the other projects and their paths instead of guessing. `--force` overrides it and
  says plainly which projects just lost delivery; run `deregister-webhook` in each of them
  afterwards to clear their now-stale records.

### Recovering from a crash

Upgrading from an older release that used `listener start --daemon`? Run `agent-utils listener
install` once after upgrading the binary — see [Upgrading](#upgrading) for why the old
registration stops working silently if you don't.

An agent that dies without recording an outcome — the machine going down, an OOM kill, a
`kill -9` — leaves its dispatch row marked `running` with no process behind it. **The listener
finds these and queues each one's retry**: once when it starts, and every five minutes after.

This exists because such a row is otherwise invisible. The daemon schedules future work from
retry *deadlines*, only a reap writes one, and a reap happens only inside a tick — which
happens only when a delivery arrives. A machine that went down satisfies none of that, so
before this its dead agents waited for a webhook that might never come.

The sweep queues the retries and stops there. Everything after is the ordinary machinery: one
recovered issue is dispatched per wake, through the same per-issue tick, under the same
backoff and retry cap. A crash spends one retry from the issue's budget like any other failure,
so a machine that crash-loops parks its issues instead of dispatching forever.

Two details worth knowing:

- **It needs no GitHub token.** The sweep asks the kernel which processes are alive and writes
  local rows, so it recovers even when the machine is otherwise unhealthy.
- **It clears stale git locks.** A crash mid-`git` leaves `index.lock` in the agent's worktree,
  and the retry lands in that same worktree — so every git command would fail until the retry
  cap ran out. Only lock files are removed. An in-progress rebase, uncommitted edits, and every
  commit are left for the retrying agent to resolve.

An agent still running when the listener stops is **not** an orphan: agents are detached, so a
graceful stop leaves them working and the sweep correctly ignores them. That holds for both
service managers. The systemd unit sets `KillMode=process`, so `systemctl stop` or `systemctl
restart` signals only the listener and not the agents it dispatched, which share its cgroup.

`agent-utils listener install` registers the listener as an OS service — a launchd agent on
macOS, a systemd unit on Linux — instead of running it in your terminal. Both are configured to
start automatically and restart if the process dies (`RunAtLoad`/`KeepAlive` on macOS,
`Restart=always` on Linux), which is also what makes the crash recovery above run at all, since
a listener that does not come back after a reboot never sweeps. Run `agent-utils listener run`
instead and it just runs in the foreground, useful for watching its logs while you get the
proxy working. `agent-utils listener status` reports whether it is installed and running;
`agent-utils listener uninstall` removes an installed registration, and Ctrl-C in that terminal
stops a foreground run.

On Linux, `agent-utils listener install` writes a systemd system unit to
`/etc/systemd/system/agent-utils-listener.service` and enables it. The unit is owned by root and
starts at every boot, with no login and no `loginctl enable-linger`. It runs as YOU, not as root:
the unit sets `User=`, `Group=`, `HOME=`, and a `WorkingDirectory` of your own `~/.agent-utils`,
so the service reads the same env file, the same state database, and the same project registry
your own commands read.

Writing into `/etc` needs root, so `listener install` runs five steps through `sudo` and lets sudo
prompt you: writing the unit, `chmod`, `daemon-reload`, `enable`, and `restart` — the last of
these is what makes re-running `install` over an already-running listener pick up a changed
argument (a different `--listen-port`, say) immediately rather than only at the next reboot. Run
the command as YOURSELF, not as root. As root every directory it resolves would be root's, and it
would install a service that runs as root — so it refuses outright rather than do that.

The listener logs to the journal:

```bash
journalctl -u agent-utils-listener -f     # follow it
systemctl status agent-utils-listener     # is it running
agent-utils listener uninstall            # stop it and remove the unit -- this also sudo-prompts
```

`listener uninstall` stops the listener but leaves running agents alone: they finish their
current run and record their outcome as usual. Nothing dispatches new work until a listener runs
again.

`journalctl` needs no root of its own, but it does need your account in the `systemd-journal` or
`adm` group; if it is in neither, that command silently prints nothing rather than failing loudly,
so use `sudo journalctl -u agent-utils-listener -f` instead.

One thing to know about the journal: it is the SYSTEM journal, readable by every member of the
`systemd-journal` and `adm` groups. The launchd agent on macOS writes to
`~/.agent-utils/listener.stdout.log` and `~/.agent-utils/listener.stderr.log` instead, which only
you can read. The listener logs which repositories and issues it dispatches, so on a shared Linux
machine that activity is visible to more people than it was on macOS.

**A service with `RunAtLoad`/`KeepAlive` (launchd) or `Restart=always` (systemd) is permanent
execution of whatever binary path it names**, so `listener install` refuses to install itself
when that binary, or any parent directory of it, is group- or world-writable — another local
account could otherwise replace the binary the service manager runs. This is a real operator
gotcha on an Intel Mac with Homebrew, where `/usr/local/bin` is commonly `drwxrwxr-x`, owned by
group `admin`, and the refusal fires the first time you try `install`. The fix is the same
either way: move the binary to a location only you can write to (for example `~/bin`) and run
`listener install` again. The refusal matters more on Linux: a systemd system unit is started
by root at every boot, so a writable binary path there is a route into the operator's own
account, not only persistence, the way it is for a launchd agent running as the operator.

Every other step in this section that widens what can reach the machine is gated — a typed
confirmation, an acknowledgement flag, a flat refusal. `config set webhook.listen_addr 0.0.0.0`
is the one that is not: it prints nothing and takes effect on the next `listener run` or
restart of the installed service, and
the endpoint it widens is the one that starts agents. Treat it the way you would treat any
other change that opens a port to the LAN — deliberately, and behind your own firewall rule if
this machine is not already trusted network-wide.

## Polling

Creating a webhook needs ADMIN on the repository. On a repository you do not
have it on, `agent-utils listener poll` derives the same events by asking
GitHub what changed, on an interval:

```bash
agent-utils listener poll 1m
```

The interval is a Go duration and defaults to one minute; below thirty seconds
it is refused. It binds no port, and it needs no `webhook.url` and no secret --
only the same `~/.agent-utils/env` with `GITHUB_TOKEN` in it that the [Cron](#cron)
section has you create (or a GitHub App, see
[docs/configuration.md](docs/configuration.md#running-as-a-github-app)).

It is the same daemon `listener run` is, with a different event source. The
runtime does not know which source produced an event: the retry wake, the
periodic tend check, the orphan sweep and the startup reconcile of what closed
while it was down all run here exactly as they do there, and a polled change
reaches a loop through the same path a delivery does.

Each pass asks each watched repository for the issues and pull requests updated
since the last pass, and for the tip of the default branch. What it finds is
compared against what the last pass saw, and each difference becomes the
delivery a webhook would have sent -- a label edit or a comment becomes a tick,
a close arms the epic sweep or worktree cleanup, a merge or a direct push to
the default branch arms a tend sweep. Roughly two API calls per repository per
pass.

**The first pass for a repository delivers nothing.** It records what is
currently true and stops; otherwise starting the poller on an established
repository would dispatch an agent for every issue in its history. Changes after
that point are delivered however old they are, so a poller that was off for a
day catches up on its next pass.

Each pass writes its snapshot and its cursor before it sends a single delivery
from that pass. That ordering buys **at-most-once** delivery: a crash between
the write and the loop that follows drops whatever in that window had not yet
gone out, because the next pass diffs new-against-new and sees no change where
the undelivered remainder used to be. A webhook does not have this failure
mode -- GitHub redelivers what a listener fails to acknowledge. The recovery
path here is the cron `loop tick`, a full reconcile that re-derives the work
from scratch rather than trusting any window of deliveries, which is the
strongest reason to keep cron running beside the poller rather than treating
the poller as a replacement for it. The alternative ordering, sending before
writing, would trade this loss for the opposite failure -- redelivering a
window already acted on -- and that is the worse of the two to risk.

The poll cursor also keeps only one default-branch head per repository, so a
poll watches ONE default branch per repository: the first non-empty
`default_branch` among the loops watching it. Two loops watching the same
repository under different default branches means pushes to the second branch
are never detected as pushes -- the tend sweep a push would arm never fires
for it there, though the periodic tend check still catches the resulting
staleness later, just not promptly. A webhook subscribes per repository, not
per branch, so it does not have this limitation.

Poll mode is **foreground-only**. `agent-utils listener install` registers
`listener run` with the service manager and has no way to register `listener
poll`, so a poller is something you start in a terminal (or under your own
supervisor) and stop with Ctrl-C — on exactly the machine this feature exists
for. `agent-utils listener status` reports "not running" while a poller is up,
too: it looks for the listener's pidfile and lock, and a poller writes no
pidfile and holds a lock of its own, `listener.poll.lock`.

One thing a poll cannot see at all: a review submitted with no comment body
moves nothing the poll reads. The periodic tend check already covers the
staleness that would signal.

Cron remains worth keeping beside it, for the same reason it is worth keeping
beside the listener.

## Epics

An epic is an issue carrying the `epic` label whose sub-issues are the work. When a sub-issue
closes — or when you apply `status:epic-ready` to the epic, which is how the *first* one starts —
the loop promotes every sibling that is unblocked, up to 25 per sweep: it adds the
pipeline's first trigger label — `status:ready-for-spec` in the reference setup — and nothing
else. Anything past the cap waits for the next sweep, which logs the numbers it deferred.

It reads GitHub's own relations, so there is nothing to write in an issue body. A sub-issue is a
sub-issue, and a dependency is `blocked_by`. A sibling is promoted when it is open, every issue in
its `blocked_by` list is closed and readable, it carries no `status:` label of its own, and it
carries none of the loop's veto labels. The `status:` condition is what leaves work already in
flight alone, and it is why running the sweep twice promotes nothing the second time. A blocker
list that failed to read holds the child rather than promoting or skipping it outright, so a
transient GitHub error never wrongly advances or wrongly blocks an issue.

**No agent runs.** The sweep is deterministic Go and its whole output is label writes. It is the
second GitHub write in this program that no agent makes; the first is the retry-cap park, which
`docs/configuration.md` documents under `retry.max`.

**It is scoped to one repository, end to end.** A sub-issue in another repository is skipped, and
so is an epic whose parent lives in another repository: the promotion is a label write addressed
by issue number, and a foreign number names a different issue here. A *blocker* in another
repository is **ignored** — it cannot hold a sub-issue back. That last one is a deliberate
trade: a sub-issue whose only remaining blocker is out-of-repo gets promoted while that blocker
is still open. Keep a dependency inside the repository if you want the sweep to wait for it, or
use a waiting label instead — see [Waiting on another issue](#waiting-on-another-issue), which does
follow blockers across repositories.

**Who this trusts.** The sweep acts on relations a person with `triage` on the repository built:
the `epic` label, the sub-issue links, and the `blocked_by` edges. Anyone who can create those can
already apply `status:ready-for-spec` by hand, so the sweep adds no authority they did not have —
with one honest exception. The *author* of a sub-issue can close their own issue without holding
`triage`, and a blocker in another repository is closed by whoever controls that repository. In
both cases someone outside this repository chooses the *moment* a promotion happens. They do not
choose *which* issues are promoted: that was fixed when a maintainer put those issues in the epic
and declared the dependency. Point a loop only at a repository whose issue population you trust —
see [Security](#security).

**One line configures it.** The `epic` label on the parent is the switch on the issue side; on the
configuration side the project descriptor names the one loop allowed to promote:

```yaml
epic:
  loop: planning
```

Exactly one loop may do it, or the execution loop would push a fresh issue straight to
`status:ready-for-execution` and planning would be skipped. Two projects watching the same
repository each read their own descriptor and each sweep.

**This used to be derived** — the loop whose trigger was no other loop's terminal or review label
— and derivation is what the declaration replaces. It made the answer a property of every loop
file at once: renaming one label could move the front of the pipeline, and a loop that omitted its
terminal left whatever it fed looking like a second front, which disabled promotion for the whole
project behind a single log line. A declaration cannot go ambiguous.

A declaration that is missing, names a loop that does not exist, or names one watching another
repository, promotes nothing and says why in the log. So does a project whose loop files will not
all load — the broken one may be the loop that was named.

**Starting an epic: `status:epic-ready`.** A closure is what unblocks a sibling, so a closure is
what arms the sweep — which leaves one case uncovered. An epic whose sub-issues have *never*
closed produces no close delivery at all, so its **first** promotion has nothing to start it, and
a first sub-issue that is unblocked from the start would wait forever with no sign anything is
wrong. Applying `status:epic-ready` to the epic sweeps it immediately.

Apply it **last**, once the sub-issues and their `blocked_by` edges are entered. That is the
whole reason it is a second label rather than the `epic` label itself: `epic` is what an issue
gets when you *start* building the graph, and a sweep armed there would walk an epic with no
children yet.

The label is **consumed** — the sweep removes it. GitHub sends no delivery for applying a label
that is already present, so a label left in place could never arm a second sweep, and adding
children later would give you no way to press it again. Treat it as a button: apply it, it
sweeps, it clears itself. It is checked against the issue as it stands when the sweep runs, not
as the delivery described it, so an epic that lost the label in the meantime is left alone, and
an issue that does not also carry `epic` is ignored entirely.

If the sweep itself fails the label **stays**, so an unanswered request is visible on the issue.
If only the removal fails, every promotion still stands and the log says the label needs clearing
by hand.

Three things drive the sweep: an `issues` delivery reporting a close, an `issues` delivery
applying `status:epic-ready`, and `loop tick` under cron, which walks every open epic. The two
deliveries are the fast path and cron is the backstop for a delivery that never arrived — a
machine driven entirely by webhooks needs the label to start each epic, since nothing else enters
an epic that has no closed child.

The sweep never comments, never closes an issue, and never writes a dependency. The only label it
removes is `status:epic-ready`, from the epic it was asked to sweep; it removes nothing from a
sub-issue. Entering an epic's graph is a human's job, or an agent's, and both use the GitHub UI or
its API.

## Waiting on another issue

An issue can wait for another one — **in the same repository or a different one** — to be done,
and start on its own when it is. A loop declares a waiting label; whatever opens the issue applies
it and records the dependency with GitHub's own `blocked_by` relation:

```yaml
labels:
  trigger: status:ready-for-cve-bump
  waiting: status:awaiting-mirror
wait_for_checks: [mirror.yml]     # optional
```

The case it was built for: a daily job opens a *mirror* issue in one repository
(`exchange-service#697`) and a *pin* issue in another (`exchange-infra#945`) that GitHub records
as blocked by it. The pin carries `status:awaiting-mirror`. When the pull request closing the
mirror merges into `main`, a push-triggered `mirror.yml` runs on the merge commit, and only once
that run succeeds should the pin get its loop's trigger. With the configuration above, that is
exactly what happens: the loop removes `status:awaiting-mirror` and adds
`status:ready-for-cve-bump`, and the next tick dispatches it.

- **The waiting label is a veto.** The loop never starts an issue carrying it.
- **Release needs every blocker closed as completed.** Not planned, duplicate, or still open:
  it waits. An issue with no blocker recorded yet also waits.
- **With `wait_for_checks`**, each blocker's closing pull request's merge commit must also have a
  green run of every named workflow — on that commit or on a later one containing it. No run yet
  is a wait; a failed run posts one comment on the waiting issue and it keeps waiting. A blocker
  closed by hand, with no merged pull request, counts as done.
- **Writes go only to the waiting issue, in its own repository**, through the loop that owns the
  label. The blocker's repository is only read. A closure in another repository decides *when*
  the issue starts; *which* issue was decided by whoever labelled it and recorded the edge.

Four things re-decide a waiting issue: an `issues` delivery closing any issue (the daemon follows
its `blocking` edges, across repositories), a completed `workflow_run` of a named workflow, the
daemon starting, and `loop tick` under cron. The first two need the BLOCKER's repository to have
a webhook — and `workflow_run` is new, so [re-run `register-webhook`](#webhooks) there.

How it differs from [Epics](#epics): the epic sweep promotes an epic's sub-issues into one loop's
trigger and stays inside one repository; this works per loop, for any issue that carries the
label, and follows blockers across repositories. The full rules are under
[`labels.waiting`](docs/configuration.md#labelswaiting--optional) and
[`wait_for_checks`](docs/configuration.md#wait_for_checks).

## Upgrading

**On Linux, re-run `agent-utils listener install` to stop restarts from killing agents.** Units
written by earlier releases had no `KillMode`, so systemd's default `control-group` applied and
every `systemctl restart agent-utils-listener` SIGTERMed the running agents (they exited 143).
The unit now sets `KillMode=process`. A unit already in `/etc/systemd/system` keeps the old
behaviour until `listener install` rewrites it.

**`retry.backoff_ticks` was renamed to `retry.backoff`, and its values are now durations, not
tick counts.** A tick was a fixed interval only under cron; the webhook listener can tick a
loop at any moment, so a count of ticks no longer names a stable wait. A config that still sets
the old key fails to load, naming the new one as the replacement. Multiply the old tick count
by the cron interval you were running to get a starting duration:

```yaml
# before
retry:
  backoff_ticks: [0, 1, 2]

# after, on a 15-minute cron interval
retry:
  backoff: [0s, 15m, 30m]
```

**Implicit project onboarding is gone.** Before this branch, a directory with a hand-assembled
`.agent-utils/configs/` in it was a project the moment any command looked at it — the directory
itself was the only signal required. See [Quick start](#quick-start) for why that stopped being
enough: `~/.agent-utils` looks like an ordinary directory too, and nothing stood between a stray
`cd ~` and registering the machine-wide directory as a project. Now a project needs
`.agent-utils/config.yaml`, and only `project init` writes it. If you built loop configs by hand
and never ran `project init` or `project loop new` in that directory, commands that used to find
the project now fail — run `agent-utils project init --no-loop` there once to mint the missing
descriptor without touching the loop files already in `configs/`, and everything that pointed at
the directory before resumes working.

**`listener start` and `listener stop` are gone.** Running the listener in the foreground is now
`listener run`. Registering it as a boot-time service is `listener install`; removing that
registration is `listener uninstall`. Stopping a service that is already registered, without
removing it, is your platform's own tool (`systemctl stop agent-utils-listener` on Linux,
`launchctl bootout` on macOS) — this program itself only installs and uninstalls, it does not
pause a registration in place.

**An agent already installed by the old `listener start --daemon` stops working the moment you
upgrade the binary — run `agent-utils listener install` once, right after upgrading.** Its
plist names `listener start`, which this branch removes, so upgrading the binary in place turns
that plist into an exit-1 loop: launchd's `KeepAlive` respawns it roughly every ten seconds,
forever, and no delivery is handled. The only symptom is a growing
`~/.agent-utils/listener.stderr.log` — nothing crashes loudly. Nothing needs hand-editing or
hand-removing to fix it: the launchd label is unchanged
(`com.seanmcgary.agent-utils.listener`, see `Label` in `internal/service/service.go`), so
`listener install` finds that same agent, boots it out, and bootstraps the new plist at the same
path — the supported way to move an old install onto the new form, not a second, competing one.
`listener status` and `listener uninstall` also operate on that same registration in the
meantime, so either still finds the old agent if you check before running `install`.

## Versioning and releases

The semantic version lives in the `VERSION` file at the repository root. It is the single
source of truth; nothing infers a version from a tag.

`scripts/version.sh <ref>` reconciles the file with the git ref:

| Ref | Behaviour |
|---|---|
| Not a tag | Rewrites `VERSION` to `<version>+<short-sha>` so the build identifies its commit |
| `refs/tags/vX.Y.Z` matching `VERSION` | Leaves the file alone; the release ships a bare semantic version |
| `refs/tags/vX.Y.Z` **not** matching | Exits non-zero and fails the build |

That last row is the whole point: a tag cannot produce a release whose binary reports a
different version than the tag says.

```bash
make build && ./bin/agent-utils version
# agent-utils v0.4.0 (d6e9df9)
```

A `go install` binary has no linker stamp, so it falls back to the module version and VCS
revision the Go toolchain embeds. A build from a dirty tree is marked `-dirty`.

### Cutting a release

1. Bump `VERSION` (e.g. `v0.4.0`) and merge it to the default branch.
2. Tag that commit with exactly the same string and push the tag:

   ```bash
   git tag v0.4.0 && git push origin v0.4.0
   ```

The release workflow verifies the tag is an ancestor of the default branch, verifies `VERSION`
equals the tag, builds four static binaries, and publishes a GitHub release with generated
notes.

| Artifact | Platform |
|---|---|
| `agent-utils-linux-amd64-<version>.tar.gz` | Linux x86-64 |
| `agent-utils-linux-arm64-<version>.tar.gz` | Linux ARM64 |
| `agent-utils-darwin-amd64-<version>.tar.gz` | macOS Intel |
| `agent-utils-darwin-arm64-<version>.tar.gz` | macOS Apple Silicon |

Every binary is built `CGO_ENABLED=0` and is fully static, which is possible because every
dependency is pure Go — `modernc.org/sqlite` was chosen partly for this. One Linux binary runs
on any distribution with no libc to match.

Build them locally with `make release`.

## Continuous integration

`.github/workflows/main.yml` runs on every push and pull request:

| Job | Does |
|---|---|
| `fmt` | Fails on unformatted code |
| `lint` | `golangci-lint` |
| `test` | Full suite, then again under `-race` |
| `build` | Cross-compiles all four platforms and asserts each carries the expected version stamp |
| `release` | Tags only. Gated on all of the above passing |

## Development

```bash
make deps        # install golangci-lint and staticcheck
make build       # build ./bin/agent-utils, version stamped in
make check       # fmtcheck + vet + lint + test, in that order
```

| Target | Does |
|---|---|
| `make all` | `deps` then `build` |
| `make build` | Build `./bin/agent-utils` with the version and commit stamped in |
| `make install` | Same, into `GOBIN` |
| `make test` | Full suite, cache disabled, one package at a time |
| `make test/race` | Same under `-race`. Roughly 3x slower; worth it before a release |
| `make test/verbose` | Full suite with per-test output |
| `make cover` | Coverage profile plus a total |
| `make lint` | `golangci-lint` |
| `make vet` | `go vet` |
| `make fmt` | `gofmt -w .` |
| `make fmtcheck` | Fail if anything is unformatted |
| `make check` | Everything that must pass before pushing |
| `make release` | Cross-compile and bundle all four platforms |
| `make clean` | Remove build output and coverage |

Tests run with `-p 1` and no cache on purpose: the `worktree` package shells out to real git
and `runner` spawns real processes, so package-level parallelism is not safe, and a cached
PASS is not evidence about the working tree.
