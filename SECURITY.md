# Security

## Reporting a vulnerability

Please report it privately with GitHub's **Report a vulnerability** button on the
[Security tab](https://github.com/bart1208/ksuite-cli/security), not in a public issue.
Include the version (`ksuite --version`), what an attacker controls and what they gain.
You will get an answer within a week; fixes are released as a new version and noted in the changelog.

## What ksuite protects, and what it does not

`ksuite` holds an Infomaniak API token that can read your mail and, at the levels that allow it,
send, delete and share. Its protections are meant for a program you **run** but do not fully
**trust**, such as an AI agent reading mail written by strangers:

- the permission level, the `send_to` allowlist and the confirmation prompt are enforced by the
  binary before any request is made;
- what other people choose is treated as hostile: mail subjects, bodies and display names are shown
  without terminal control or invisible characters and cannot add lines to a list or a
  confirmation, and a downloaded attachment or file never leaves the
  target directory, never becomes a hidden file and never replaces an existing file unless you
  pass `--force`;
- the token is never printed or logged; the action log hides `--password` values.

They are **not** a boundary against a program that can edit your config file, read your token or
call the API directly: such a program already has your account. Nor are they one against a
program that can change the environment `ksuite` runs in: it can unset `KSUITE_LEVEL`, choose
another profile or point `KSUITE_CONFIG` at another file. The real limits are the
token's scopes, which you choose in the Infomaniak manager, and who can read your config file.
`token_command` runs a shell command from that file, so keep it private (`ksuite` warns when it
is readable by others, and refuses a config file every user can write).

In scope: anything that lets mail content, a file name, an API response or a malicious argument
pattern get around a level, `send_to`, a confirmation or the log; leak the token; or write
outside the directory you chose.
