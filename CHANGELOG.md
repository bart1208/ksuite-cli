# Changelog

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
