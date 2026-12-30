# CLI usage

## Authentication

`inkspect login` opens the Cloud approval page in your default browser. Sign in,
compare the displayed code with your terminal, choose a workspace and explicitly
allow CLI access. The terminal waits for approval and saves the credential only
after successful exchange and account verification. Use `--no-browser` to print
the link/code without opening a browser (also works over SSH). Noninteractive
login must explicitly choose `--no-browser` or `--token-stdin`.

Codes expire after 10 minutes, can only be exchanged once, and can be declined.
Ctrl+C cancels waiting. Failed, declined or expired login preserves saved access.
If an exchange response is lost, start login again; revoke any unused entry in
Cloud → API keys. Browser approval creates a CLI-purpose key valid for 90 days,
subject to the same owner/admin, workspace lifecycle and active-key limits.

`inkspect whoami` shows account, workspace, role and access expiry without reading
project files or repository indexes. Use `inkspect whoami --format json` in scripts.
It validates current Cloud access rather than trusting cached account information.

### Switch workspaces

After login, run `inkspect workspace` in a terminal. The star marks the active
workspace. Enter a number to switch, press Enter to cancel, or enter `a` to
approve another workspace in the browser. With piped input the command only
lists saved workspaces.

```sh
inkspect workspace add
inkspect workspace list --format json
inkspect workspace use my-team
inkspect whoami
```

The list contains only workspaces saved on this computer. Each needs its own
CLI key for the same account and API origin. Use `workspace add --no-browser`
over SSH or `workspace add --token-stdin` with an existing CLI key. Adding
activates the workspace and replaces any previous local key for that workspace.
Use `workspace add` for the first additional workspace to keep your existing
login. Once configured, renewing your login preserves the other saved keys.
The browser must use the same account as the CLI. If the server cannot check
the account before approval, use an existing key with `workspace add --token-stdin`.
If another terminal changes saved credentials during selection, check the
current workspace with `whoami` before retrying.

Switching verifies the selected key with Cloud before saving. The choice
applies to future CLI calls across projects. Existing project pins in
`.inkspect.json` stay in place. Restart running MCP sessions to change their
workspace. Unset `INKSPECT_API_KEY` before using the workspace commands.
`inkspect logout` clears all saved workspaces on this computer.

### Credentials

`INKSPECT_API_KEY` takes precedence over saved credentials. Unset it before browser
login. For automation, `login --token-stdin` validates an existing CLI-purpose key.
Credentials use the OS user configuration directory with private directory/file
permissions (a user-only ACL on Windows). `logout` removes saved credentials;
environment keys remain active. Revoke keys in Cloud to disable them everywhere.

Run `inkspect update` and then `inkspect whoami`. Starting with v0.1.5, the first
command that reads a saved Cloud profile automatically changes its origin from
`https://app.inkspect.si` to `https://app.inkspect.ai`. Keys, the selected
workspace and other saved workspaces are preserved. Valid keys keep working
without a new sign-in. Restart running MCP sessions after updating.

The old Cloud URL in `INKSPECT_API_URL` or `login --api-url` also resolves to
the new address. Update scripts to use the new URL directly. If the file is
read-only, locked or a symlink, the CLI can use the new address in memory.
Other hosts are unchanged. Switching multi-workspace profiles to a different
server still requires clearing saved logins with `inkspect logout` first.

For automation, set `INKSPECT_API_URL` with an `INKSPECT_API_KEY` for that
origin. Changing the URL alone cannot move a saved key to another host.
An explicit login flag takes precedence over the environment. HTTPS is required
except on localhost. Project configuration cannot select a server origin.

`init` detects the GitHub origin and creates `.inkspect.json` with the repository
and workspace. `init --repo owner/name` pins an explicit repository. Outside an
accessible checkout, `init` verifies the workspace without writing a project file.
It does not overwrite existing configuration. `status` and `doctor` check Cloud
access and report the local origin/HEAD/dirty state. These commands do not index.

## Context

`ask` opens a terminal session; `ask "question"` is a single request; `ask -`
reads stdin. `/clear` resets interactive question history, `/exit` exits. A
nonterminal with no question errors immediately. Redirected stdout is clean;
prompts, progress and errors use stderr. `--format json` is intended for agents.

No initialization is required. Scope precedence is `--repo owner/name`, project
configuration, an accessible GitHub origin, then all accessible repositories in
the signed-in workspace. `--all` forces workspace search even inside a project;
it cannot be combined with `--repo`. Explicit project/flag failures never silently
widen the search. SSH and HTTPS GitHub origins are supported; no Git installation
is needed for general search.

General search merges per-repository rerank scores into one shared output budget.
Every result retains its repository and signed source reference. Missing indexes,
failed repositories and search-time limits are reported as omissions. It searches
only the workspace selected at login, not other workspaces or the public web.
Each indexed repository currently uses its own query embedding and rerank when
candidates exist; model usage can exceed a single-repository search. `scope` and
`--explain` show coverage. General search freshness is `unknown`.

`--repo owner/name` overrides the project repository. `--budget 12000` limits
source bytes using a three-bytes-per-token estimate (metadata is additional).
`--explain` includes actual strategy, scores and budget omissions. Retrieval is
not proof of exhaustive dependency coverage and uses Cloud credits.

In an interactive terminal, each submitted question shows a `Thinking...`
animation until the request finishes. It is cleared before results or errors.
Pipe, redirected output, JSON and MCP modes do not animate. Set
`INKSPECT_NO_PROGRESS=1` to disable progress; `TERM=dumb` also disables it.
Ctrl+C cancels the active context request.

`freshness` is `current`, `stale`, `local_changes` or `unknown`. A matching SHA in
an unrelated checkout is never enough to claim current context. `--require-current`
rejects unknown/stale/dirty or incomplete context. Read local files before edits.

`source <id> --around 40` expands a source within the same revision, capped at
401 lines. References expire after an hour and require current source access.

## Cloud indexing

```sh
inkspect index
inkspect index --repo owner/repository
inkspect index status --repo owner/repository
inkspect index --repo owner/repository --no-wait --format json
```

`index` selects the configured or automatically detected accessible repository.
Outside a connected checkout, choose one with `--repo`; it never starts indexing
the entire workspace. Cloud owns the queue, GitHub access, size checks and indexer.
No local source is uploaded and no engine is installed. Existing Cloud indexing
policy applies; indexing itself does not consume AI Credits.

By default the CLI follows the accepted operation until completion, showing stage,
file/chunk counts, embedded chunks and reused chunks in terminal stderr. Existing
queued/running work is reused; an up-to-date index is reported without another job.
`index status` reports the latest operation without starting work. `--no-wait`
returns immediately; `--timeout` bounds waiting (default 1800 seconds).

Ctrl+C or a timeout stops local waiting, not the Cloud job. The last known status
is returned and the CLI exits with an error; inspect `index status` before retrying.
The CLI never blindly retries a start request. JSON mode emits one final status
object with no animated progress. A failed job returns a nonzero exit status.

## Reviews

```sh
inkspect review local --dry-run
inkspect review local --include-untracked --dry-run --format json
inkspect review local --staged --task "Add a new payment provider"
inkspect review local --base main --include-untracked --no-wait
inkspect review pr 123 --repo owner/name
inkspect review rerun <review-id> --repo owner/name
inkspect review status <review-id>
inkspect review show <review-id> --format json
```

Local review uploads selected source to Cloud and consumes credits. It never
executes project code or tests. Run it in a Git working tree. By default it
compares tracked working changes against HEAD. `--staged` reads index contents
and `--base` uses the merge base. `--include-untracked` opts new files in. Renames are
represented as deletion/addition. Symlinks, sensitive paths, detected credentials,
binary files and excess source are omitted and reported. Ignore policy is read
from the base; current `.inkspectignore` can additionally restrict uploads. An
invalid policy fails closed. `--dry-run` requires neither login nor network.

Before the first commit, the baseline is Git's empty tree. Each selected file is
an addition. A staged `.inkspectignore` and the working copy both restrict the
selection. If all files are untracked, preview with
`inkspect review local --include-untracked --dry-run`. Remove `--dry-run` to
submit after checking the paths. No commit, remote or push is required. An
explicit `--base` still needs a valid revision and a common ancestor with HEAD.

With `--format json`, command errors are JSON on stderr, for example
`{"error":{"code":"no_eligible_changes","message":"no eligible changes to review"}}`.
Check the exit code. Stdout can still contain the last known Cloud job state
after a timeout.

Limits match Cloud: 80 files, 64,000 bytes per version, 400,000 source bytes,
750,000 encoded request bytes and 200 omissions. Narrow scope if the request
cannot fit. Source discovery and syntax conversion do not execute Git hooks or
external diff programs. A review covers its submitted snapshot, not later edits.

PR review resolves the current PR on the server. Rerun retains the saved SHA/model
and fails if the open PR moved. Exact BYOK reruns are unavailable. The default
wait is 900 seconds, `--timeout` is 1–3600, `--no-wait` returns immediately. A wait
timeout does not cancel the job. Poll its ID rather than resubmitting. Matching
requests reuse backend idempotency. Findings require human/agent assessment;
successful transport does not imply a clean review. No GitHub comment is posted.

### Resume a review and act on its findings

For an existing review, go straight to `inkspect review show <review-id>`.
Use the same workspace. A local review needs no connected repository.
Replace `<review-id>` with the returned ID before running any example.

For a new review, preview the scope first. Once the upload and credit use
are authorized, submit once with the same selection flags. For example, for
tracked changes, use `inkspect review local --no-wait --format json`. Save
`id` (the review UUID) separately from `snapshot_id` (the source digest).

```sh
inkspect review status <review-id> --format json
inkspect review show <review-id> --format json
```

For a PR, save `job.id` and the repository. Pass both on subsequent reads.
Only a separate, authorized PR rerun should use `review rerun`.

```sh
inkspect review status <review-id> --repo owner/name --format json
inkspect review show <review-id> --repo owner/name --format json
```

1. Check `status` for a local review or `job.status` for a PR. Space out status
   checks while queued, pending or running. If paused or out of time, retain
   the ID and report the last state. If failed or cancelled, report the error.
   Never start another review to retrieve a result.
2. On `completed`, use `show` to read the report. For local reviews inspect
   `report.review.decision`, `report.review.findings`, `report.assessments`
   and `report.review.verification_gaps`. Missing results are inconclusive.
3. Check each finding against the current files. Compare a fresh preview's
   `snapshot_id` with the original or verify the PR head. Report severity,
   path, lines, impact, omissions and any differences since submission.
4. If asked to fix issues, edit only confirmed problems and run regression
   checks. Report remaining risks and what was tested. The original review
   still describes its submitted snapshot.

See the [agent skill](../skills/inkspect/SKILL.md) for all CLI commands.

## Skill and MCP

`skill install|update|updates|list|uninstall --agent codex --scope project|global` manages
the latest compatible instruction-only skill. Project scope is default and adds
a delimited section to AGENTS.md without replacing existing instructions. Global
scope installs under `~/.agents/skills/inkspect` without editing global rules.
Edited skill files or managed instructions are preserved by refusing updates.

MCP uses newline-delimited JSON-RPC 2.0 over stdio, protocol `2025-11-25`. It
exposes context/source/status, not paid review mutations. Configure the process
as `inkspect mcp serve`; inherit `INKSPECT_API_KEY` or use saved login. Launch in
the project directory or specify repository in the tool. Initialize, send
`notifications/initialized`, then list/call tools. All stdout is protocol data.

```toml
[mcp_servers.inkspect]
command = "inkspect"
args = ["mcp", "serve"]
env_vars = ["INKSPECT_API_KEY"]
```

Exit code 0 means successful command completion (inspect review findings in the
result); 1 means a command, validation, authorization or execution error. Partial
context is returned with `incomplete: true`, unless `--require-current` is used.

## Updates

Normal terminal commands check the public release metadata at most once a day
and display notices on stderr when a newer published CLI or installed skill is
available. Checks time out after two seconds and fail silently. Pipes, JSON mode
and MCP do not perform automatic checks or emit notices. Set
`INKSPECT_NO_UPDATE_CHECK=1` to disable automatic checks entirely.

- `inkspect skill updates` refreshes skill availability and compatibility.
- `inkspect skill update` installs the latest skill supported by your CLI.
- `inkspect update` downloads the native release, verifies its SHA-256 and replaces
  the current executable. No compiler, installer script or elevation is invoked.

Updates are explicit, never automatic. Restart MCP sessions after updating the
CLI. A skill can have a newer version while supporting the same CLI; if it needs
a newer client, the command tells you to update the CLI first. Local skill edits
are never overwritten. Update metadata contains only versions and compatibility.
On Windows a locked previous executable may remain beside the new executable
with a `.previous-` suffix until it can be removed after all old processes exit.
System-managed or unwritable installs must be updated through their installation
method instead. Unpublished releases are not advertised or installed.
