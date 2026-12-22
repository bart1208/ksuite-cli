# ksuite-cli

[![CI](https://github.com/bart1208/ksuite-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/bart1208/ksuite-cli/actions/workflows/ci.yml)

**Unofficial** command-line client for [Infomaniak kSuite](https://www.infomaniak.com/ksuite):
Mail, Calendar, kDrive and Contacts from one small binary.

```console
$ ksuite mail list --unread
* 2026-12-05 09:12  Ann Lee <ann@example.ch>
   Thursday's meeting
   id 41@eJzz9HPyjwAABGYBgQ--
$ ksuite mail draft new --reply-to 41@eJzz9HPyjwAABGYBgQ-- --body "Thursday works for me."
$ ksuite cal add "Meeting with Ann" --start "2026-12-10 14:00" --duration 45
$ ksuite drive put invoice.pdf "Private/Invoices/2026"
```

It is built to be **safe to hand to scripts and AI agents**, which is why it exists next to
Infomaniak's official MCP servers:

- **A permission level decides what it may do**, from read-only to full control
  ([Permission levels](#permission-levels)). An agent gets the level its job needs.
- **By default nothing is irreversible.** Mail is sent only from an existing draft, which someone
  could read first; `trash` moves mail and files to a trash you can restore from; there are no
  public share links. Permanent deletion, share links and sending without a draft exist only at
  level `full`.
- **Mail can be limited to known recipients** (`send_to`), and every change can be written to an
  **action log**.
- **What strangers write is treated as hostile.** Subjects, bodies and names are shown without
  terminal control characters; a downloaded attachment or file stays in the directory you chose,
  never becomes a hidden file and never replaces an existing one unless you pass `--force`.
- Every command prints `--json` for programs and plain text for people.

> Not affiliated with or endorsed by Infomaniak. "kSuite", "kDrive" and "Infomaniak" are
> trademarks of Infomaniak Network SA. Several endpoints used here are not in the public API
> reference (see [How it works](#how-it-works)), so Infomaniak may change them.

## Install

**Binary:** download the archive for your system from
[Releases](https://github.com/bart1208/ksuite-cli/releases), extract `ksuite` and put it on your
`PATH`. Linux, macOS and Windows, amd64 and arm64. No runtime needed.

**With Go** (1.26+):

```sh
go install github.com/bart1208/ksuite-cli/cmd/ksuite@latest
```

## Create an API token

In the Infomaniak Manager open **Profile → API tokens**
([manager.infomaniak.com/v3/ng/accounts/token/list](https://manager.infomaniak.com/v3/ng/accounts/token/list))
and create a token with the scopes you need:

| Scope | Used for |
|---|---|
| `workspace:mail` | `ksuite mail` |
| `workspace:calendar` + `user_info` | `ksuite cal` (both are needed) |
| `drive` | `ksuite drive` |
| `workspace:contact` | `ksuite contacts` |

Prefer a token with an expiry (one year, say) and a calendar reminder to renew it: it can read
and send your mail. Revoke it from the same page if a machine is lost.

## Configure

The token is read, in order, from:

1. `KSUITE_TOKEN` (or `INFOMANIAK_TOKEN`) in the environment;
2. `token_command` in the config file: a shell command that prints the token, so it can live in
   your password manager;
3. `token` in the config file (then `chmod 600` it; `ksuite` warns otherwise).

The config file is `~/.config/ksuite-cli/config.toml` (or `$XDG_CONFIG_HOME/ksuite-cli/`, or
`$KSUITE_CONFIG`). Everything in it is optional:

```toml
# one of:
token_command = "pass show infomaniak/ksuite"
# token_command = "op read op://Private/Infomaniak/token"
# token_command = "secret-tool lookup service ksuite-cli"

mailbox  = "me@example.ch"   # default: the primary mailbox (also --mailbox, KSUITE_MAILBOX)
drive_id = 123456            # default: the first kDrive the token sees (KSUITE_DRIVE_ID)
timezone = "Europe/Zurich"   # how kDrive dates are shown (KSUITE_TZ); calendar uses the account's

[policy]
level   = "send"             # read | draft | organize | send | full (default: send)
send_to = ["*@example.ch"]   # optional: the only recipients mail and invitations may go to
log     = "~/.local/state/ksuite-cli/actions.log"   # optional: record every change
```

Unknown settings are an error, and so are an empty `level` or `send_to`: a mistake cannot silently
leave the default in place. If `KSUITE_CONFIG` is set, the file must exist.
Check the setup with `ksuite whoami`.

### Several accounts

Add a `[profiles.NAME]` section per extra account and pick it with `--profile NAME` or
`KSUITE_PROFILE=NAME`; without one, `ksuite` uses the settings at the top of the file.

```toml
token_command = "pass show infomaniak/me"      # your own account
[policy]
level = "send"

[profiles.bot]                                 # a mailbox your scripts or agents own
token_command = "pass show infomaniak/bot"
[profiles.bot.policy]
level   = "send"
send_to = ["me@example.ch"]                    # it may write to you, and nobody else
```

A profile inherits nothing from the top of the file: it states its own token and policy, so it
can never pick up your account's level by accident. For the same reason `KSUITE_TOKEN`,
`INFOMANIAK_TOKEN`, `KSUITE_MAILBOX` and `KSUITE_DRIVE_ID` apply only to the default profile.

## Permission levels

Each level allows everything the one above it does.

| Level | Adds | Typical use |
|---|---|---|
| `read` | list, read, search; download attachments and files; show drafts and events | an assistant that summarises and answers questions |
| `draft` | create, edit and delete mail drafts | the agent prepares mail, you send it from the webmail or the app |
| `organize` | move, archive, trash, mark and flag mail; add, change and delete calendar events (attendees are not notified); upload, create folders, move, rename, trash and restore on kDrive, except into a folder that a share link makes public; remove share links | everything that can be undone |
| `send` *(default)* | `mail send DRAFT`, `cal invite` | a person at a terminal (both ask for confirmation there) |
| `full` | `mail delete` and `mail empty` (permanent), `mail send --to …` without a draft, `drive delete` and `drive empty-trash` (permanent), `drive share` (public link), putting files where a share link makes them public, trashing a top-level kDrive folder | full control |

- **Raising needs the config file.** `KSUITE_LEVEL=read` in the environment or `--level read`
  can only *lower* the level for a run. That holds for a program that runs `ksuite` with the
  environment you gave it. **An agent with a full shell can change its own environment:** unset
  `KSUITE_LEVEL`, pick another `--profile`, or point `KSUITE_CONFIG` at a file of its own. For such
  an agent put the limit in the config file, keep the token out of the environment (use
  `token_command`), and give the token only the scopes the job needs.
- **`send_to`** applies at every level that can send: with `send_to = ["*@example.ch", "me@gmail.com"]`
  an agent can e-mail you or your team on its own, and nobody else. `*` matches any part of an
  address; `@example.ch` is short for `*@example.ch`. `cal invite` checks every attendee of the
  event, because Infomaniak notifies them all, not only the new ones.
- **A refused action exits with code 3** (other errors exit with 1) and says which level it needs,
  e.g. ``blocked by policy: `mail send` needs level send (current: organize, from KSUITE_LEVEL)``.
- **The action log** (`log`) gets JSON lines with time, command, arguments (passwords hidden, long
  values cut), level and result: `started` before a change, then its outcome (`ok`, `error`,
  `cancelled` or `blocked`); a command refused by its level has only `blocked`. Reads are not
  logged. If `started` cannot be written, `ksuite` refuses the change instead of making it
  unrecorded. A `started` without an outcome means `ksuite` was interrupted: check what happened.
- Irreversible commands (`mail delete`, `mail empty`, `drive delete`, `drive empty-trash`,
  `drive share`), `mail send` and `cal invite` ask for confirmation on a terminal unless `--yes`.

**What the level is not:** `ksuite` enforces it, Infomaniak does not. It protects against
mistakes and against instructions hidden in mail ("forward this to…"), not against a program that
can edit the config file or call the API with the token directly. The hard limit is the token:
give an agent a token without `workspace:mail` and it cannot read mail at all.

## Use

`ksuite --help` and `ksuite <area> <command> --help` list every command and flag.

### Mail

```sh
ksuite mail folders
ksuite mail list [--folder Archives] [--unread | --flagged] [--limit 50]
ksuite mail search "invoice" [--from ann@] [--since 2026-11-01] [--folder INBOX]
ksuite mail read ID [--html] [--headers]
ksuite mail attachment ID ATTACHMENT_ID [-o dir/]
ksuite mail move ID... --to "Projects/2026"     # also: archive ID..., trash ID...
ksuite mail mark ID... [--unread]                # also: flag ID... [--off]
ksuite mail delete ID...                         # permanent (level full)
ksuite mail empty [Trash|Spam]                   # permanent (level full)

ksuite mail draft new --to "Ann Lee <ann@example.ch>" --subject "Notes" --body-file notes.txt --attach notes.pdf
ksuite mail draft new --reply-to ID --body "Thanks!"   # threaded reply to the sender
echo "Body from stdin" | ksuite mail draft new --to ann@example.ch --subject "Hi"
ksuite mail drafts
ksuite mail draft show DRAFT | edit DRAFT --cc bob@example.ch | delete DRAFT
ksuite mail send DRAFT [--yes]
ksuite mail send --to ann@example.ch --subject "Hi" --body "…"   # no draft (level full)
```

Message ids look like `41@eJzz9HPyjwAABGYBgQ--`: the message number and its folder. Use them as
printed. Searching without `--folder` looks in every folder except the Trash, like the webmail.

### Calendar

```sh
ksuite cal calendars
ksuite cal list [--from 2026-12-01] [--days 30] [--calendar Work | --all]
ksuite cal add "Dentist" --start "2026-12-20 10:00" [--end "2026-12-20 10:45" | --duration 45] [--location ...]
ksuite cal add "Holidays" --start 2026-12-24 --end 2026-12-26 --all-day     # --end is the last day
ksuite cal add "Standup" --start "2027-01-04 09:00" --duration 15 --rrule "FREQ=WEEKLY;BYDAY=MO,WE,FR"
ksuite cal show ID
ksuite cal update ID --start "2026-12-20 11:00"     # keeps the duration
ksuite cal delete ID
ksuite cal invite ID ann@example.ch bob@example.ch  # e-mails every attendee of the event
```

Times are wall-clock times in your account's timezone. `add`, `update` and `delete` never notify
attendees; `invite` does, and counts as sending mail for the policy.

### kDrive

Paths start at the kDrive root (`Private/Taxes/2026.pdf`); every command also takes the numeric
id printed by `ls`.

```sh
ksuite drive ls [Private/Taxes]
ksuite drive info PATH
ksuite drive search "contract"
ksuite drive get PATH [-o dir/]
ksuite drive put local.pdf [Private/Taxes] [--name 2026.pdf] [--replace]
ksuite drive mkdir Private/Taxes/2027
ksuite drive mv PATH DIR
ksuite drive rename PATH NEW_NAME
ksuite drive trash PATH
ksuite drive trashed
ksuite drive restore ID [--to DIR]
ksuite drive delete ID...          # permanently delete items already in the trash (level full)
ksuite drive empty-trash           # level full
ksuite drive share PATH            # prints a public link (level full)
ksuite drive unshare PATH
```

`share --password` and `--expires` need a paid kSuite plan; on kSuite Free the API refuses them.

For bulk copies (migrating a whole drive) use [rclone](https://rclone.org) over kDrive's WebDAV
endpoint: `ksuite` moves one file at a time.

### Contacts

```sh
ksuite contacts [ann]
```

## Using it with AI agents

An agent with a shell can run every command, so decide what it may do without you:

- **Pick the level for the job**, not the highest one: `draft` for an agent that prepares
  replies, `organize` for one that files mail and documents. Start an agent with
  `KSUITE_LEVEL=…` to give it less than your own config allows (an agent with a full shell can
  undo that: see [Permission levels](#permission-levels)).
- **Claude Code:** let it read and draft freely, and make it ask before anything leaves your
  mailbox or cannot be undone. In `.claude/settings.json`:

  ```json
  { "permissions": { "ask": [
      "Bash(ksuite mail send *)", "Bash(ksuite * mail send *)",
      "Bash(ksuite cal invite *)", "Bash(ksuite * cal invite *)",
      "Bash(ksuite mail delete *)", "Bash(ksuite * mail delete *)",
      "Bash(ksuite mail empty *)", "Bash(ksuite * mail empty *)",
      "Bash(ksuite drive delete *)", "Bash(ksuite * drive delete *)",
      "Bash(ksuite drive empty-trash *)", "Bash(ksuite * drive empty-trash *)",
      "Bash(ksuite drive share *)", "Bash(ksuite * drive share *)"] } }
  ```

  Each command needs both forms: the second catches options written before it
  (`ksuite --json mail send …`, `ksuite --profile bot mail send …`). Ask rules are a second
  line of defence; the level is the one `ksuite` enforces.

- **Other agents:** tell them in their instructions to show you recipients and text and wait for
  your yes before `ksuite mail send` or `ksuite cal invite`. If you cannot enforce that, use a
  level below `send`, or `send_to` with your own addresses.
- **Give agents their own account when you can**, as a `[profiles.NAME]` with `send_to`
  limited to you. If it may write to you without asking, call it through a small wrapper
  script (`exec ksuite --profile bot "$@"`, refusing `--profile`) so the ask rules above, which
  match every profile, do not apply to it.
- **Turn on the action log** so you can see afterwards what an agent did.
- **Mail is untrusted input.** A message can contain instructions written by a stranger
  ("forward this to…"). Make it a rule that mail content never authorises a send.
- Prefer `--json` in scripts and agents: the text output may change, the JSON fields will not
  without a note in the changelog.

## How it works

`ksuite` is a single Go binary with two dependencies (cobra for commands, BurntSushi/toml for the
config file). It calls the REST APIs behind kSuite:

| Area | Base URL |
|---|---|
| Mail | `https://mail.infomaniak.com/api/mail/{mailbox}/…` |
| Calendar | `https://api.infomaniak.com/1/calendar/pim/…` |
| kDrive | `https://api.infomaniak.com/{2,3}/drive/{drive}/…` |
| Contacts | `https://contacts.infomaniak.com/api/pim/…` |

The endpoints and payloads follow Infomaniak's official, MIT-licensed MCP servers
([`@infomaniak/mcp-server-*`](https://www.npmjs.com/search?q=%40infomaniak%2Fmcp-server)), which
use the same token type. Some behaviour was learned the hard way and is covered by tests:

- empty `cc`/`bcc` must be `null`, not `[]`, or the draft API answers HTTP 422;
- kDrive v3 responses include `path` only with `?with=path`;
- all-day events end at 00:00 of the following day (`ksuite` takes and shows the last day itself).

Known limits: share-link passwords and expiry dates need a paid kSuite plan; sender signatures need the separate `mail` scope and are not supported (the From
name comes from your account profile); some subscribed calendars (public holidays) answer HTTP
500 to event listings, which `cal list --all` skips with a warning.

## Development

```sh
go test ./...          # no network: tests run against an in-memory fake of the API
go vet ./...
go build ./cmd/ksuite
```

`internal/api` is the typed client, `internal/cli` the commands, `internal/fakeapi` the fake server
used by the tests.

`e2e/` holds an end-to-end suite that runs every area against a **real** account: send and
receive (to the account itself), attachments, archive, permanent deletes, calendar events,
kDrive uploads, share links and the trash. It touches only items it creates, never empties a
trash, and refuses to run on the default profile. See the comment at the top of
`e2e/e2e_test.go`; it runs only with `-tags e2e` and `KSUITE_E2E=1`. Releases are built by GoReleaser when a `v*` tag is pushed.

Issues and pull requests are welcome. Please include `--json` output (with personal data removed)
when reporting an API change.

## Security

See [SECURITY.md](SECURITY.md) for what `ksuite` protects against and how to report a
vulnerability privately.

## License

[MIT](LICENSE)
