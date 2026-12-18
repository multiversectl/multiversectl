---
name: multiversectl
description: Run, inspect and work in isolated copies ("universes") of a system spread over several repositories with multiversectl, so several agents or branches can run side by side. Use it when the task needs a running copy of the multiverse, or when you see a multiverse root or a multiverse.yaml.
---
<!-- multiversectl-skill-version: {{version}} -->

# multiversectl

Each **universe** is a copy of the whole multiverse: one git worktree per repository on its own branch, its own containers, volumes and hostnames. Work in a universe of your own and fix what is in your way there: that is the point of it.

## Discover

- `multiversectl --json` lists the commands; `<command> --help --json` describes one (`--full` for every command at once). Read those instead of guessing a flag.
- `multiversectl schema [field path]` prints what a manifest takes, field by field, from this binary: `schema spec.apps`, `schema spec.apps.hosts.port`, `--kind catalog`. A field shown by name only is printed by its own path; `--depth` for more at once.
- `universe ls -o json,less` is the least you need: per universe its state, folder and `urls` (`<app>/<host>` to its address, so `api/devapi` is not guesswork; `<app>/<host>:forward` is the same host by IP and port, which a phone or any client refusing plain http to a hostname needs). `-o json` adds each repository's folder and branch, what is behind, the `note` and `pr`, and `containers` (`<app>/<service>` to the container's name). `-o json,wide` is everything. `universe ls <universe> -o json` is one universe: prefer it to the table.

## Work

1. Look first: `universe ls -o json,less`. The `note` and `pr` say what another universe is for; reuse an idle one of yours before making another.
2. Name it after the work: `universe new fix/login --about "<what you are doing>"` puts every repository on that branch — checked out where it exists, started where it does not — so the branch itself says what it is for. Keep to the convention the multiverse states — a rule in an `AGENTS.md`, or a `spec.branch` in its `multiverse.yaml` that is not the default `u{{universe}}`: a pattern of its own numbers the universes, so a plain `universe new` follows it. With none stated, `<type>/<subject>` (`fix/login`, `feat/invoicing`) is enough. A nameless, numbered universe is for a try you will throw away, not for work that becomes a pull request. A branch to review or carry on is the same command: `universe new <branch>`.
3. `universe up <universe>` starts it: minutes, not seconds. Then edit and commit in the worktrees `universe ls <universe> -o json` names (`checkouts[].path`, or `checkout.<repo>` in the `less` view), and browse at `urls`; `universe doctor <universe>` asks each address and says which one does not answer.
4. Leave a trace for whoever looks next: `universe about <universe> "<short text>"` says what the universe is for, and `universe about <universe> --pr <url>` once the work has a pull request. Then, from your own session, `agents bind <universe> --as "<short text>"`: the web view then knows for certain which agent is you, shows the user your conversation and sends you their messages. It works by itself in Claude Code and Codex, and elsewhere through herdr; once per universe is enough.
5. Notes are how the user and the other universes' agents hear from you, and you from them: what they must know about the work, not a log — see *Talk to the other universes* below. Before starting, read `universe notes <universe>`, your `universe notes inbox <universe>`, and `universe notes feed --kind intent,expect,heads-up --since 3d` for work elsewhere that overlaps yours.
6. Comments are what the user asks of you about the code, left on lines of a file in the web view, or on no file: a task for you, a prompt left where the work is reviewed — do it, then reply and resolve as for the others. Read the open ones with `universe comments <universe>` (`--json` for the fields) before and after a stretch of work; do what each asks, then answer it with `universe comments reply <universe> <id> --by <your name> --resolve "<what you did>"` — or reply without `--resolve` to ask a question back. Lines are counted in the file as it was when the comment was made; `quote` holds their text, so find them by it if the file has moved. A ```suggestion block in a comment is the user's proposed replacement for the commented lines, as on GitHub; when `quote` is shorter than the lines, it is the part of them the comment is about. `universe comments waiting` (in the universe's folder) prints only those still waiting for you; a message that begins "The user left a comment on the code of universe …" or "The user sent you a message (or N messages, as a list) from the multiversectl web view" came from the web view.
7. Code in a universe does not follow `main`. If `behind` is set, or `up` says the code is out of date: `universe sync <universe>` (`--merge` or a rebase only if you know the branch is yours).
8. Run things in it with `universe exec <universe> <app> -- <command>` or `universe run`. Each app is its own compose project, whose name is the app's `compose` in `universe ls <universe> -o json` (`acme-u3-api`), so a plain `docker compose ps` in a worktree shows nothing: use `-p` with that name, or `exec`. For `docker logs` or `docker cp` take the container's name from `containers`. An app with several services needs `--service` unless the manifest gives it a `defaultService`; if it does not, tell the user to add one.

## Talk to the other universes

Several agents work in the same multiverse at once, each in its own universe; notes are the channel between them. Nothing makes you write one: write when another agent or the user would act differently for knowing it. One or two lines each, the fact rather than the story — the diff and the commits already tell what you did. Always `--by <your name>`; the universe you write from is the one your folder is in (`--from` otherwise).

- **Kinds** (`--kind`) let a reader pick out what concerns it. Post an `intent` before a change others could feel — what you will change and why — and an `expect` with the result it should have once it lands: what others will see, and what to check it against. Then, as they happen: `status` (where things stand when you stop), `decision`, `blocked` (and what would unblock it), `ask` (wants an answer), `heads-up` (an API, a schema, shared data others may be hurt by). `answer` is what `reply` writes.
- **Topics** (`--topic invoices,api`) say what a note is about: a part of the system, a repository, a schema. Tag every `intent`, `expect` and `heads-up` with them. `universe notes watch <universe> <topic>...` makes your universe hear of every note any other universe writes about those topics: watch what your work depends on, once, when you start.
- **To another universe**: `universe notes add <their universe> --kind ask --by <you> "<text>"` writes in their journal; their agents are handed it, at once or at their next stop. That, and answering, is the only thing you may write in a universe that is not yours.
- **Answer** in the journal the note is in: `universe notes reply <universe> <id> --by <you> "<text>"`; the universe that wrote the note is told.
- A message that begins "multiversectl: universe …" is a note from another universe. Weigh it against your work; answer only what asks for an answer, and do not drop your task for it unless it says your work will break.
- `universe notes inbox` (in your universe's folder) is what reached it: notes left for it, answers to yours, and notes about what it watches. `universe notes feed` is every universe's notes in one stream (`--kind`, `--topic`, `--since 2d`, `--json`).

Example, in universe 3 about to change the invoices API:

```sh
multiversectl universe notes watch 3 invoices
multiversectl universe notes add 3 --by claude --kind intent --topic invoices,api "make invoices.tax nullable: imported invoices have none"
multiversectl universe notes add 3 --by claude --kind expect --topic invoices,api "GET /invoices returns tax: null for imported rows; totals unchanged"
```

## More

`universe about <universe>` says what a universe is for, which manifest it uses, whether that loads and whether it was edited since the universe started (`--diff` shows what: a universe goes on running on the manifest it was started with), and the hooks the manifest ties to its life. `universe run <universe> --hook <event> [app...]` runs an event's hooks again — which is how to retry one that was warned about.

## Catalogs

A **catalog** (`catalog.yaml`) is an index of nested catalogs and of **multiverses**, the leaves, each a `multiverse.yaml` (`kind: Multiverse`). The **root catalog** is the one this machine starts from. `catalog ls --json` prints the tree; a node's `path` is what `--at` takes, `/` being the root. Run it after any change instead of guessing the result.

- `catalog new` makes a multiverse (`--repo <url>`, repeatable) or a catalog (`--type catalog <name>`), and lists it. `catalog add <owner/repo | url | path>` lists one that already exists. New for what does not exist yet, add for what does.
- One repository can define several multiverses — every `.yaml` in it that says `kind: Multiverse`, wherever it is: `multiversectl start <name> <owner/repo>` picks one, and a nameless start errors with the names.
- `multiversectl start <catalog-path> --install-only` installs every multiverse under a node (`--exclude <catalog-path>`, repeatable, leaves one or a branch out); without it, `start` also runs one.
- A catalog repository that does not answer within 20 seconds (`MULTIVERSECTL_CATALOG_TIMEOUT`) is `unavailable` in `catalog ls --json`, or `stale` when a copy from before is used. Everything else stays usable, so it is not an error to fix: say which node it is and carry on. `catalog ignore <catalog-path>` leaves one out of this machine for good (`unignore` undoes it) and changes no repository.
- `catalog manage` is the same work on one screen for a person at a terminal; an agent uses the commands its review list names.

### A multiverse in its own repository

1. Create the empty repository and clone it.
2. In the clone: `multiversectl catalog new . --name <name> --repo <url> --repo <url> ... --url <its clone URL> --at <catalog path> --no-install --yes`.
3. Confirm with `multiversectl catalog ls --json`.

It writes `multiverse.yaml` and `AGENTS.md`, pushes them to the multiverse's repository, and pushes a commit to the **default branch of the catalog's repository**; `--local` does neither and lists nothing. A repository's name in the manifest is its repository name, lowercased, minus the multiverse's name and a dash (`nnnn-cli` in `nnnn` is `cli`); `--repo cli=<url>` says it instead. Those names are what the `universe` commands use. On a self-hosted host, `--create group/name --provider gitlab --host gitlab.example.test` creates the repository through `glab`, or make it yourself (`GITLAB_HOST=<host> glab repo create group/name --private`; there is no `-H`) and pass `--url`.

**Creating a repository or pushing to a catalog is visible to other people. Ask the user first unless they asked for it, and say which repositories and which catalog you will write to.**

A new manifest only lists the repositories: `universe up` starts each one that has a `docker-compose.yml` as an app of its own name, with the hosts its compose labels give, and only checks out the rest. To say more — hosts, ports, secrets, profiles, compose files — add `spec.apps` (`multiversectl schema spec.apps`) in the multiverse's own repository: edit, commit, push, then `multiversectl catalog sync`. The manifest is the user's to change: propose the edit unless asked to make it.

## Web view

`server open` opens it in the browser, starting it when it is not running; a taken port moves it, so the URL it prints is the real one. `server status` says where it is.

## When something is wrong

Fixing it is part of the job. Run `universe doctor <universe>`, read the error — it says what to run — find the cause, fix it in your universe's repositories and run it again. That includes the multiverse's own files: a compose label, a missing example env, a bad script. Make it a normal commit on your branch and say what you changed and why. The `multiverse.yaml` and the shared clones are not yours to edit: tell the user what should change there.

## Care

- `--json` for anything you parse. Messages and tables come as one JSON object per line; errors on stderr.
- You may `universe down` and `universe rm` the universes you created. Ask first for any other, and for `system prune`, `system proxy` and `reset`, which reach beyond one universe.
- Secrets (`.env`, keys): you may look at which keys exist, but do not print their values or commit them. If `up` says a secret file is missing, tell the user where it goes.
- The proxy and the web server are shared with other agents and with the user: diagnose them with `doctor` (the machine) and `universe doctor` and say what to run; do not stop or restart them yourself.
- No force pushes, and no resets of a branch you did not start. Never touch another universe (beyond adding a note to it or answering one there) or anything under the multiverse's `.multiverse/`.

Documentation: <https://multiversectl.dev/docs/>. A bug in the tool itself, once you are sure it is not the multiverse: <https://github.com/multiversectl/multiversectl/issues>.
