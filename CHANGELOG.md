# Changelog

## 0.1.1 — 2026-12-22

Security fixes; everyone should update. The binaries are built with a newer Go, which fixes known
vulnerabilities in its standard library.

**Fixed: ways around the policy**

- `cal invite` checks `send_to` against every attendee of the event. Infomaniak notifies all of
  them, but only the new ones were checked. It now also shows who is notified and asks for
  confirmation on a terminal (`--yes` skips it).
- With a pattern in `send_to` such as `*@example.ch`, a value like `x@other.test,me@example.ch` was
  accepted. Now only a single plain address is.
- A draft encrypted in the webmail stays encrypted when `mail send` or `mail draft edit` handles it.
  It was sent in clear.
- Below level `full`, `drive put`, `drive mv` and `drive restore --to` refuse a folder that a share
  link makes public, and `drive put --replace` a file with a share link.
- Settings that look like a restriction are no longer ignored: `[profiles.default]`, an empty
  `send_to` and an empty `level` are errors. So is a `KSUITE_CONFIG` that does not exist.
- The kDrive id must be a number, and ids in arguments cannot change the request path.
- The action log gets a `started` line before each change. A full disk used to let the change
  through unrecorded. **Programs that read the log now find two lines per change.**
- Subjects, names and other values from other people stay on one line of the text output; a line
  break could forge a message in a list. Unicode tag characters are dropped too, and `--json`
  escapes invisible and control characters.

**Fixed: other**

- `cal add` stops if it cannot read the account's timezone, instead of using UTC.
- Recipients may have a comma in a quoted name: `"Lee, Ann" <ann@example.ch>`.
- `ksuite` warns about a config file that its group can write.
- The README no longer says that `KSUITE_LEVEL` binds an agent with a full shell: such an agent
  can change its own environment.

## 0.1.0 — 2026-12-07

First version.

- `mail`: mailboxes, folders, list, search, read, attachment, move, archive, trash, mark, flag,
  drafts, draft new/edit/show/delete (replies, attachments, stdin bodies), send of an existing draft.
- `cal`: calendars, list, show, add (timed, all-day, recurring), update, delete, invite.
- `drive`: ls, info, search, get, put, mkdir, mv, rename, trash, trashed, restore, unshare.
- `contacts`, `whoami`.
- Permission levels `read` < `draft` < `organize` < `send` (default) < `full`, set with
  `[policy] level`; `KSUITE_LEVEL` and `--level` can only lower it. A refused action exits with
  code 3.
- `[policy] send_to`: the only recipients mail and invitations may go to.
- `[policy] log`: one JSON line per change made or refused (passwords hidden).
- Level `full` only: `mail delete` and `mail empty` (permanent), `mail send` without a draft,
  `drive delete` and `drive empty-trash` (permanent), `drive share` (public link), trashing a
  top-level kDrive folder.
- Several accounts: `[profiles.NAME]` sections, chosen with `--profile` or `KSUITE_PROFILE`;
  a profile inherits nothing, and the token environment variables apply only to the default.
- Config file with `token_command`, `--json` everywhere.
- Hostile input: text output and prompts drop terminal control and bidi characters;
  `mail attachment` and `drive get` sanitise the remote file name (no directories, no hidden
  files) and refuse to replace an existing file without `--force`.
