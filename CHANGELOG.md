# Changelog

## 0.1.3 — 2026-12-23

- Expand the CLI skill for all commands and flags, including resuming a local
  or PR review by ID, checking its report and verifying authorized fixes.
- Use the canonical inkspect.ai website for installers and update downloads.
- List review status, show, timeout and JSON options in CLI help.
- Review a Git checkout before its first commit using the empty tree. Use
  `--include-untracked` for new files or `--staged` for index contents.
- Show the baseline in local review previews and return structured errors
  on stderr when `--format json` is selected.

## 2026-11-21

- Track the existing v0.1.2 CLI source, installers, agent skill and verification workflow in Git.
