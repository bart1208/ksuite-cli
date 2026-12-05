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

- **Mail is sent only from an existing draft.** There is no compose-and-send command, so whatever
  goes out was a draft someone could read first. On a terminal, `send` asks for confirmation.
- **Nothing is deleted permanently.** `mail trash` moves to the Trash, `drive trash` to the kDrive
  trash (and refuses top-level folders). Emptying the trash stays a human action.
- **No public share links.** Publishing a file is left to the kDrive app.
- **One switch turns all outgoing mail off**: `[policy] send = false` blocks `mail send` and
  calendar invitations, for read-and-draft-only setups.
- Every command prints `--json` for programs and plain text for people.

> Not affiliated with or endorsed by Infomaniak. "kSuite", "kDrive" and "Infomaniak" are
> trademarks of Infomaniak Network SA. Several endpoints used here are not in the public API
> reference (see [How it works](#how-it-works)), so Infomaniak may change them.

## Install

**Binary:** download the archive for your system from
[Releases](https://github.com/bart1208/ksuite-cli/releases), extract `ksuite` and put it on your
`PATH`. Linux, macOS and Windows, amd64 and arm64. No runtime needed.

**With Go** (1.24+):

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
send = true                  # false: no `mail send`, no `cal invite`
```

Check the setup with `ksuite whoami`.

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

ksuite mail draft new --to "Ann Lee <ann@example.ch>" --subject "Notes" --body-file notes.txt --attach notes.pdf
ksuite mail draft new --reply-to ID --body "Thanks!"   # threaded reply to the sender
echo "Body from stdin" | ksuite mail draft new --to ann@example.ch --subject "Hi"
ksuite mail drafts
ksuite mail draft show DRAFT | edit DRAFT --cc bob@example.ch | delete DRAFT
ksuite mail send DRAFT [--yes]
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
ksuite cal invite ID ann@example.ch bob@example.ch  # e-mails invitations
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
```

For bulk copies (migrating a whole drive) use [rclone](https://rclone.org) over kDrive's WebDAV
endpoint: `ksuite` moves one file at a time.

### Contacts

```sh
ksuite contacts [ann]
```

## Using it with AI agents

An agent with a shell can run every command, so decide what it may do without you:

- **Claude Code:** let it read and draft freely, and make it ask before anything leaves your
  mailbox. In `.claude/settings.json`:

  ```json
  { "permissions": { "ask": ["Bash(ksuite mail send:*)", "Bash(ksuite cal invite:*)"] } }
  ```

- **Other agents:** tell them in their instructions to show you recipients and text and wait for
  your yes before `ksuite mail send` or `ksuite cal invite`. If you cannot enforce that, set
  `[policy] send = false` and send drafts yourself from the webmail or the app.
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

Known limits: sender signatures need the separate `mail` scope and are not supported (the From
name comes from your account profile); some subscribed calendars (public holidays) answer HTTP
500 to event listings, which `cal list --all` skips with a warning.

## Development

```sh
go test ./...          # no network: tests run against an in-memory fake of the API
go vet ./...
go build ./cmd/ksuite
```

`internal/api` is the typed client, `internal/cli` the commands, `internal/fakeapi` the fake server
used by the tests. Releases are built by GoReleaser when a `v*` tag is pushed.

Issues and pull requests are welcome. Please include `--json` output (with personal data removed)
when reporting an API change.

## License

[MIT](LICENSE)
