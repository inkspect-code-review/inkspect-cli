# Inkspect CLI

A native terminal client for Inkspect Cloud. Search indexed repositories for
cited source, expand a result at its recorded revision, or submit a code review.
[Native downloads for macOS, Linux and Windows](https://inkspect.ai/cli)

## Install

Installers, releases and agent skills are hosted on [inkspect.ai](https://inkspect.ai/cli).
Run `inkspect update` to upgrade an existing installation. Starting with v0.1.5,
the first command that reads your saved login moves it from `app.inkspect.si` to
[app.inkspect.ai](https://app.inkspect.ai). Your keys and workspaces stay intact.
See [credentials](docs/USAGE.md#credentials).

macOS / Linux:

```sh
curl -fsSL https://inkspect.ai/cli/install.sh | sh
```

Windows PowerShell:

```powershell
irm https://inkspect.ai/cli/install.ps1 | iex
```

Windows cmd:

```bat
powershell -NoProfile -Command "irm https://inkspect.ai/cli/install.ps1 | iex"
```

Installers verify SHA-256 and install into a user directory. macOS/Linux users
may need to add `~/.local/bin` to PATH. Windows adds `%LOCALAPPDATA%\Inkspect\bin`
to the user PATH; reopen the terminal. x64 and ARM64 builds are provided for each
OS.

## Get source context

Sign in as a workspace owner or admin. Compare the terminal code with the one
in the browser, then approve the workspace. Over SSH, use `inkspect login --no-browser`.
For automation, supply a CLI-purpose key via `INKSPECT_API_KEY` or `login --token-stdin`.

```sh
inkspect login
inkspect whoami
inkspect ask "Where are review findings validated?" --format json
```

Run `inkspect workspace` to choose a saved workspace by number. Press `a` to
approve another workspace in the browser. After that, switch directly with
`inkspect workspace use <slug>`. Find saved slugs with `inkspect workspace list`.

From a connected checkout, `ask` detects the repository automatically. Use
`--repo owner/name` to choose one explicitly or `--all` to search across the
workspace. Pass a returned source ID to `inkspect source <source-id> --around 40`
to read the surrounding lines at the same revision.

To inspect the changes a local review would send, run `inkspect review local --dry-run`.
For a new repository with no commits, run `inkspect review local --include-untracked --dry-run`
to preview new files against Git's empty tree. Remove `--dry-run` to submit.
Submitting the review uploads the selected source to Cloud and consumes workspace credits.
Save the returned ID. To read a local review again in the same workspace, use
`inkspect review show <review-id>`. Agents can follow it with
`inkspect review status <review-id> --format json` and read the complete report
with `inkspect review show <review-id> --format json`.
The [command guide](docs/USAGE.md) covers reviews, indexing, MCP and agent skills.

## Develop

When handling `ask`, the [command dispatcher](internal/cli/run.go) resolves the
workspace and repository through [scope.go](internal/cli/scope.go), then sends
the question to `/api/cli/context` through the [HTTP client](internal/cli/client.go).
Local reviews collect their before/after files in [snapshot.go](internal/cli/snapshot.go).

CI uses Go 1.25.5. Run its checks from the repository root.

```sh
go test -race ./...
go vet ./...
go build -buildvcs=false -o inkspect ./cmd/inkspect
```

See [architecture](docs/ARCHITECTURE.md) for the client/Cloud boundary and the
[release checklist](docs/RELEASE.md) for building the six native archives.

### Self-hosted Git connector (local preview)

Build the matching local connector image and run `inkspect connector doctor` to check Docker Compose. Verify the Git server URL, provider and repository list in config.json. Enable `Publish` before setup if the bot should comment. Store credentials and the pairing code in private files outside your checkout.

For Forgejo or Gitea, a site administrator can create a restricted `@inkspect` account with the Inkspect logo. Use a temporary token with `read:user`, `write:admin` and `write:repository`. The CLI uses it on the host and stores only the newly generated bot credential for Git access. Revoke the setup token and remove its input file afterward.

```sh
inkspect connector setup --name team --config config.json --admin-token-file /private/admin_token --pair-code-file /private/pair
```

Without site admin access, for an existing account or for another provider, follow the manual guide. Upload the exported logo, set `User` to the verified bot login and use its token.

```sh
inkspect connector bot-guide --avatar-out inkspect.png
inkspect connector setup --name team --config config.json --git-token-file /private/bot_token --pair-code-file /private/pair
```

Run `inkspect connector status --name team`. Use the same name for start, stop and device credential rotation. Upgrade recreates services from already installed local images and retains their named volumes. Keep the private installation directory accessible only to its owner.
