<p align="center">
  <img src="docs/assets/dibs-logo.svg" alt="Dibs" width="120" height="120">
</p>

# Dibs

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

A place to offer software ideas to projects and retain credit for them.

> **Your idea, your credit, their code.**
>
> The missing contributor layer for the AI-agent era.

Dibs is a two-sided marketplace that connects **ideators** — people who call
dibs on ideas: great insight, but no time, tooling, or inclination to write
code — with **hive-managed repositories**: projects that use Hive to run
coding agents under maintainer-chosen rules.

1. **Ideators post ideas** — public or private — in plain language / markdown;
   an admin reviews each new or edited idea before it is matched or listed.
2. **Repos opt in** to receive ideas, declaring topics and appetite.
3. **A language model (LLM) matches** ideas to repos that want them; both the
   idea contributor and the receiving project must accept the match.
4. On **mutual acceptance**, Dibs hands the ideator a **prefilled GitHub
   issue** — they file it themselves, under their own GitHub account, so the
   issue is natively attributed to them (label `ideated`). The receiving project
   can then have its agents work on it under its own review rules. In this
   default flow Dibs is just the matchmaker: it never files the
   issue for you.

## Ideators are first-class contributors

Open source has always had a quiet contributor class with no outlet:
researchers, operators, designers, power users — people who know exactly what
a project needs but will never open a pull request. Open source has also
always known ideas are contributions — the all-contributors spec has a 💡
"ideas" emoji, and the academic CRediT taxonomy credits "Conceptualization"
as a first-class role. Dibs makes that credit real, machine-readable, and
public.

**Creators get credit. Agents do the work. Projects take the bow.**

Every implemented idea traces back to its ideator: the GitHub issue credits
the idea's author, the resulting work carries that provenance, and the public
**credit wall** (`/api/credits`, "Credit wall" in the UI) lists every ideator
with a settled idea: a GitHub issue URL has been recorded. This credits the
proposal, not proof that its implementation shipped or its issue was closed.
Settled ideas appear regardless of their visibility setting: settling a private
idea makes its credit facts (author, title/TLDR, target, issue URL, and time)
public, but not its body or private detail endpoint.

## Try Dibs in your browser

No local installation or Go toolchain is needed. Open
[dibs.hivecommons.dev](https://dibs.hivecommons.dev) to browse the public
surface; posting needs a Hive Hub sign-in and filing the issue needs a GitHub account.

1. Sign in and describe your idea in plain language. Choose public or private
   deliberately; unsettled private ideas are not included in the public wall.
2. Wait for moderation review. Every new idea starts **awaiting review**
   (`pending`): until a Dibs admin approves it, only you and admins can see it,
   and matching and offers are unavailable. Editing an idea's content returns
   it to review. Your idea shows a moderation chip with any reviewer reason;
   see [moderation](docs/credit-wall-api.md) for the states.
3. Once approved, review suggested repositories and offer the idea to a
   suitable project. For Hive-managed targets, both sides accept before issue
   filing.
4. Open the prefilled GitHub issue, review it, and file it yourself.
5. Confirm the resulting issue URL in Dibs. This step is **settlement**:
   it records the handoff, not completion of the proposed work. Confirming also
   publishes the credit facts above, even for an idea marked private.

Non-Hive GitHub targets can skip the receiving-project acceptance step.
For settlement and privacy details, see the [consumer API](docs/credit-wall-api.md).
To submit from a coding agent instead, see [MCP setup](#submit-ideas-from-your-agent).

## Maintainer and developer reference

The following sections cover running Dibs, its API, and local development,
not prerequisites for using the hosted site.

## Architecture

Single Go binary (`cmd/dibs`) serving both the JSON API and an embedded
static UI, deployed at its own subdomain: **dibs.hivecommons.dev**. The base
path is configurable (`DIBS_BASE_PATH`), so path-prefixed reverse-proxy
deployments also work.

| Package | Purpose |
|---|---|
| `pkg/server` | HTTP server, base-path routing, embedded UI |
| `pkg/auth` | Auth bridge — validates the hive hub session cookie against the hub |
| `pkg/store` | Idea model + JSON file store (atomic writes, no external DB), offer/settlement state machine |
| `pkg/fsutil` | Shared atomic JSON persistence helper (temp file + rename, mode 0600) used by the file stores |
| `pkg/api` | Idea CRUD + matching/offer/feed/decide/notification API (author-scoped, private ideas never leak) |
| `pkg/registry` | Hive-managed repo profiles + "accepting ideas" opt-in |
| `pkg/match` | LLM idea↔repo scoring via litellm gateway, cached TLDRs, "✨ Embellish" draft refinement, deterministic keyword fallback |
| `pkg/settle` | Settlement — prefilled GitHub new-issue URL the ideator files themselves (`ideated` label, 🐝 Dibs footer, URL-length budget) + issue-URL confirmation; legacy token mode. Ideas can target ANY GitHub repo: non-hive targets skip acceptance and their issues carry a "request a hive" growth CTA |
| `pkg/notify` | In-app notification feed (bell): matches, offers, decisions, issues |
| `pkg/mcpserver` | Streamable HTTP MCP endpoint exposing Dibs tools (see [Submit ideas from your agent](#submit-ideas-from-your-agent)) |
| `pkg/intake` | Extracts idea text from uploaded documents or transcribed audio |
| `pkg/ratelimit` | Per-ideator rolling hour/day budgets for creating, uploading, refining and editing (see [the trust design](docs/idea-intake-trust.md#per-ideator-rate-limits)) |
| `pkg/game` | Gamification layer — points, levels, badges — recomputed from stored idea state, never a mutable counter |
| `pkg/catalog` | Builds and searches a separate CNCF project catalog |
| `pkg/history` | Backfills public GitHub activity for hive-managed repos; persists daily counts for repo index charts |
| `pkg/indexformula` | Weighted composite behind the repo market index |
| `pkg/news` | Turns recent merged PRs into repo news cards |
| `pkg/deps` | Single place declaring the subsystem dependencies the HTTP server, JSON API, and MCP endpoint are wired with |

### Configuration

| Env var | Default | Meaning |
|---|---|---|
| `DIBS_BASE_PATH` | `/` | Base path every route/asset is served under (set e.g. `/ideas` for path-prefixed proxying) |
| `DIBS_ADDR` | `:8080` | Listen address |
| `DIBS_METRICS_ADDR` | (unset) | Internal Prometheus `/metrics` listener (e.g. `:9090`); unset keeps it off. See [`deploy/`](deploy/README.md) |
| `HUB_URL` | `https://hive.hivecommons.dev` | Hive hub for session validation & repo sync |
| `DATA_DIR` | `/data` | JSON store directory |
| `REPOS_SEED_FILE` | (unset) | Static JSON seed of repo profiles for dev/demo |
| `DIBS_LLM_BASE_URL` | (unset) | OpenAI-compatible gateway (hive litellm), e.g. `http://litellm:4000/v1`. Unset → deterministic keyword matcher |
| `DIBS_LLM_API_KEY` | (unset) | Bearer token for the LLM gateway |
| `DIBS_LLM_MODEL` | `gpt-4o-mini` | Model name routed by the gateway |
| `DIBS_GITHUB_TOKEN` | (unset) | **Legacy mode only** for issue creation: when set, Dibs opens the credited issue server-side on accept. Unset (default), the ideator files a prefilled GitHub issue themselves — native attribution. Also used, when present, to authenticate the GitHub lookup that verifies a confirmed issue URL (anonymous otherwise) |
| `DIBS_ADMINS` | (unset) | Comma-separated, case-insensitive GitHub logins granted admin access (idea-moderation endpoints) |
| `DIBS_CLANKER_MARKERS` | `hive: agent=,hivecommons-hive[bot],kubestellar-hive[bot]` | Comma-separated, case-insensitive markers matched against PR branch/labels/body/author to classify agent activity |
| `DIBS_RATE_CREATE_PER_HOUR` / `DIBS_RATE_CREATE_PER_DAY` | `5` / `20` | Per signed-in user: new ideas (web, API and MCP `submit_idea` combined) allowed per rolling hour / 24 h; over it, HTTP 429 with `Retry-After`. `0` = unlimited |
| `DIBS_RATE_INTAKE_PER_HOUR` / `DIBS_RATE_INTAKE_PER_DAY` | `10` / `30` | Per signed-in user: document/audio uploads and voice recordings allowed per rolling hour / 24 h; over it, HTTP 429 with `Retry-After`. `0` = unlimited |
| `DIBS_RATE_REFINE_PER_HOUR` / `DIBS_RATE_REFINE_PER_DAY` | `10` / `30` | Per signed-in user: AI refinements allowed per rolling hour / 24 h; over it, HTTP 429 with `Retry-After`. `0` = unlimited |
| `DIBS_RATE_EDIT_PER_HOUR` / `DIBS_RATE_EDIT_PER_DAY` | `20` / `60` | Per signed-in user: edits to an idea's title or body allowed per rolling hour / 24 h; over it, HTTP 429 with `Retry-After`. `0` = unlimited |
| `DIBS_INTAKE_MAX_MB` | `25` | Max upload size (MB) accepted for idea-intake file uploads; a non-positive or non-integer value is ignored with a warning log and the default applies |
| `DIBS_INTAKE_EXTRACT_WORKER` | _(on)_ | Set to `off` to extract uploaded documents in-process instead of in a memory-limited, time-limited child worker (not recommended: crafted documents can then exhaust the server's memory) |
| `DIBS_STT_URL` | (unset) | Speech-to-text gateway URL; when set, enables voice/audio idea submission |
| `DIBS_STT_KEY` | (unset) | API key for the STT gateway |
| `DIBS_STT_MODEL` | `whisper-1` | Model name sent to the STT gateway; the gateway must route it (or an alias for it) |

Voice recording: the browser records at 32 kbps (`audioBitsPerSecond`) and uploads 10 s slices as it goes; the file name and type follow the recorder's real container (webm, ogg or m4a). At 32 kbps the default 25 MB cap (`DIBS_INTAKE_MAX_MB`, which is also the STT request limit for OpenAI-style backends) holds roughly 100 minutes; 30 to 60 minutes is about 7 to 14 MB. A recording that outgrows the cap is refused. If a finished recording cannot be transcribed, for example because the upload limit is reached, the form offers a "Save recording" link so it can be attached later. Audio is held in a temp file only until transcription and is never kept.

Legacy `IDEATE_*` names (the pre-rename prefix) are still honored as
fallbacks for every `DIBS_*` variable.

### Roadmap

See [ROADMAP.md](ROADMAP.md) for what is planned next. Delivery history:

- **Wave 1 (done):** scaffold, hub auth bridge, idea CRUD, repo registry.
- **Wave 2 (done):** LLM matching + TLDRs, swipe UX ("offer" / "pass"), issue settlement (credited GitHub issues), notifications.
- **Wave 3 (done):** deployment (GHCR image + [`deploy/` manifests](deploy/README.md) for dibs.hivecommons.dev), public landing page, public credit wall, ideator profile stats.
- **Wave 4 (done):** matchmaker settlement — the ideator files a prefilled GitHub issue themselves (native attribution, `ideated` label) and confirms the issue URL; LLM-assisted idea refinement on posting and repo-tailored expansion on submission; token-based settlement demoted to legacy.
- **Later:** cookie-domain/hub-OAuth session sharing, non-hive receptor repos, idea economics.

## Deployment

Every push to `main` publishes `ghcr.io/hivecommons/dibs` (`latest` +
commit sha) via `.github/workflows/docker.yml`; the image is distroless and
runs as non-root. Plain Kubernetes manifests for **dibs.hivecommons.dev**
(Deployment, Service, cert-manager TLS Ingress, PVC, ConfigMap/Secret) live
in [`deploy/`](deploy/README.md), including the required DNS record and
hub-cookie prerequisites.

## Public surface (no sign-in required)

| Route | Purpose |
|---|---|
| `GET /` | Landing page (pitch + sign-in) — signed-in users get the full app |
| `GET /api/credits` | Credit wall data: settled ideas only (handle, title, TLDR, repo, issue URL) |
| `GET /api/leaderboard` | Aggregate ideator scores/levels/badges |
| `GET /api/ticker` | Public idea ticker tape for the logged-out landing page |
| `GET /api/board` | Live-markets board shown on the logged-out landing page |
| `GET /api/stats` | Aggregate, non-identifying counts |
| `GET /api/repos/{org}/{repo}/index` | Repo value-index chart series |
| `GET /api/repos/{org}/{repo}/news` | Repo news feed |
| `GET /api/repos/{org}/{repo}/qr.png` | Repo QR code |
| `GET /healthz` | Liveness check + embedded git version |
| `GET /readyz` | Readiness check — verifies the data store is accessible/writable and not degraded by a failed rollback |

Everything else requires a hive hub session; signed-in ideators additionally
get `GET /api/me/stats` (ideas posted / offered / accepted / settled).

For response schemas, eligibility/privacy rules, settlement actions, rewards,
and stability levels, see the [credit-wall consumer API](docs/credit-wall-api.md).

### Privacy

The web UI (`GET /`) loads **no third-party analytics or tracking** — it
ships no external scripts at all, so nothing is sent to Google Analytics or
any other client-side analytics platform, and no consent banner is needed.
Usage is measured server-side only: Prometheus metrics on the internal
listener (e.g. `dibs_http_requests_total{route_group="ui"}`), whose labels
are deliberately bounded so idea, repo and user identifiers never reach a
metric.

## Submit ideas from your agent

Dibs exposes a stateless Streamable HTTP MCP endpoint at
`https://dibs.hivecommons.dev/mcp`, so Claude Code, Copilot CLI, Cursor,
Gemini CLI, Codex, and other MCP clients can submit ideas without leaving the agent.

Dibs is listed in the official MCP Registry as `dev.hivecommons/dibs`
([registry entry](https://registry.modelcontextprotocol.io/v0.1/servers?search=dev.hivecommons%2Fdibs)).
Search for that full name: a plain `dibs` search also returns unrelated
servers with the same name, including the 1stDibs marketplace and other
coding-agent tools called dibs. How the listing is published is covered in
[MCP Registry publishing](docs/mcp-registry.md).

Available tools:

| Tool | Auth | Purpose |
|---|---|---|
| `submit_idea(title, description, tags?)` | Required | Creates a private draft idea owned by you and returns its id and API URL |
| `list_my_ideas()` | Required | Lists your ideas with lifecycle phase/status |
| `get_idea(id)` | Optional for approved public ideas; otherwise required. Ideas not yet approved: author or admin only. Private ideas: author, admin, or owner of a repo holding a pending or accepted offer | Shows detail, moderation state, matches, offers, and settlement state |
| `list_repos()` | Not required | Lists registered repo venues |

`submit_idea` shares your new-idea budget with the web form and the API: 5 an
hour and 20 a day by default (`DIBS_RATE_CREATE_*`). Over it, a single call is
answered with HTTP 429 and `Retry-After` instead of a tool result. In a JSON-RPC
batch, the refused call returns a tool error and the other calls keep their
results, so a client should handle both.

### Token

Use `Authorization: Bearer <token>`. Dibs first asks the Hive Hub
`/api/saas/whoami` endpoint to verify the bearer token server-to-server; the
hub already accepts GitHub bearer tokens for registered hub users. If that is
not practical, copy the raw `hive_hub_user` cookie value from your browser
after signing in at `https://hive.hivecommons.dev`; Dibs falls back to verifying
that value through the same hub `whoami` cookie flow used by the web UI.

In Chrome/Edge: open DevTools → Application → Cookies →
`https://hive.hivecommons.dev` (or `https://dibs.hivecommons.dev`) → copy the
`hive_hub_user` value.

#### `auth: not authenticated`

If `submit_idea` or `list_my_ideas` fails with `auth: not authenticated` (in
`dibs ingest plaud` / `dibs ingest wisprflow` logs it appears as
`dibs: submit_idea: auth: not authenticated`), the request carried no
`Authorization` header or the hub rejected the token. The usual cause is an
expired `hive_hub_user` cookie value: it is a session credential, so it stops
working when the hub session ends. To recover:

1. Sign in again at `https://hive.hivecommons.dev`, then re-copy the new
   `hive_hub_user` cookie value (steps above).
2. Or use a fresh GitHub token (for example from `gh auth token`) for a
   hub-registered account.
3. Update the token in your MCP client config, or `export DIBS_TOKEN=...` for
   the ingest pollers, and retry.

### Claude Code

```sh
claude mcp add --transport http dibs https://dibs.hivecommons.dev/mcp \
  --header "Authorization: Bearer <your-token-or-hive_hub_user-cookie-value>"
```

### Claude Desktop and ChatGPT connectors

Both accept a remote MCP server over Streamable HTTP, so the same endpoint
works without a local process.

Claude Desktop: Settings -> Connectors -> Add custom connector, with the URL
`https://dibs.hivecommons.dev/mcp`. Where the connector UI allows a custom
header, set `Authorization: Bearer <token>`; the read-only tools work without
one, and `submit_idea` needs it.

ChatGPT: Settings -> Connectors -> Add custom connector (available on plans
where custom MCP connectors are enabled), using the same URL and header.

### GitHub Copilot CLI and VS Code

**Copilot CLI** has a one-line command to add a remote MCP server:

```sh
copilot mcp add --transport http \
  --header "Authorization: Bearer <your-token-or-hive_hub_user-cookie-value>" \
  dibs https://dibs.hivecommons.dev/mcp
```

This writes to `~/.copilot/mcp-config.json` using the same `mcpServers` / `type: "http"` shape as the Generic MCP JSON block below.

**VS Code** reads `~/.copilot/mcp-config.json` (shared with Copilot CLI) and workspace `.mcp.json` files. Both use the same `mcpServers` format. For more details, see the [Copilot CLI documentation](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-mcp-servers) and [VS Code MCP server documentation](https://code.visualstudio.com/docs/agent-customization/mcp-servers).

### Cursor

Cursor reads MCP configuration from `~/.cursor/mcp.json` (global) or `.cursor/mcp.json` (project-level). Use the `mcpServers` format with `url` and `headers`:

```json
{
  "mcpServers": {
    "dibs": {
      "url": "https://dibs.hivecommons.dev/mcp",
      "headers": {
        "Authorization": "Bearer ${env:DIBS_TOKEN}"
      }
    }
  }
}
```

Cursor supports `${env:NAME}` interpolation in headers, so you can set `DIBS_TOKEN` as an environment variable rather than storing it in the file. For details, see the [Cursor MCP documentation](https://cursor.com/docs/mcp).

### Gemini CLI

```sh
gemini mcp add --scope user --transport http \
  --header "Authorization: Bearer <your-token-or-hive_hub_user-cookie-value>" \
  dibs https://dibs.hivecommons.dev/mcp
```

This adds the server to `~/.gemini/settings.json`; drop `--scope user` to add
it to the project's `.gemini/settings.json` instead. For details, see the
[Gemini CLI MCP documentation](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md).

### Codex

Codex (CLI and IDE extension) reads MCP servers from `~/.codex/config.toml`.
`bearer_token_env_var` keeps the token out of the file and sends it as
`Authorization: Bearer <token>`:

```toml
[mcp_servers.dibs]
url = "https://dibs.hivecommons.dev/mcp"
bearer_token_env_var = "DIBS_TOKEN"
```

Then `export DIBS_TOKEN=<your-token-or-hive_hub_user-cookie-value>` before
starting Codex. For details, see the [Codex MCP documentation](https://developers.openai.com/codex/mcp).

### Generic MCP JSON

```json
{
  "mcpServers": {
    "dibs": {
      "type": "http",
      "url": "https://dibs.hivecommons.dev/mcp",
      "headers": {
        "Authorization": "Bearer <your-token-or-hive_hub_user-cookie-value>"
      }
    }
  }
}
```

## Recall ideas you never acted on

Dibs ships an MCP prompt, `recall_ideas`, for the ideas that never made it to
a form: the ones mentioned in passing and forgotten. Dibs cannot find those
itself - only the assistant holding your history can - so the prompt asks it
to.

It instructs the assistant to search its memory and your past conversations
for product ideas, feature wishes, requirements and specs you described but
never acted on, report each with enough context to act on, and then ask which
ones to list. It submits only what you pick.

| Argument | Purpose |
|---|---|
| `scope` | Optional focus - a project, a repo, a period like "the last year". Omit to search everything available. |
| `limit` | Maximum candidates to report. Defaults to 10, capped at 50. |

In Claude Code and Claude Desktop the prompt appears as a slash command once
the connector is added. Clients that do not surface prompts in their UI can
still call `prompts/get` directly.

## Install the `dibs` CLI

The browser and the MCP connectors need nothing installed. The voice-capture
pollers below (`dibs ingest plaud`, `dibs ingest wisprflow`) run on your own
machine and need the `dibs` binary. There are no prebuilt release binaries
yet, so install it with Go 1.27 or newer:

```sh
go install github.com/hivecommons/dibs/cmd/dibs@latest
```

This puts `dibs` in `$(go env GOPATH)/bin` (or `$GOBIN`); add that folder to
your `PATH`, or copy it to `/usr/local/bin`, where the launchd example below
expects it. The ingest commands submit to `https://dibs.hivecommons.dev` by
default (`--server` or `$DIBS_URL` to change it) and read your hub token from
`$DIBS_TOKEN` (see [Token](#token)).

Each poller has one further prerequisite: `dibs ingest plaud` also needs
Node.js (its Plaud MCP server is launched with `npx`, see
[Capture voice notes from a Plaud recorder](#capture-voice-notes-from-a-plaud-recorder)),
while `dibs ingest wisprflow` needs only the `sqlite3` CLI, which ships with
macOS.

## Capture voice notes from a Plaud recorder

`dibs ingest plaud` turns Plaud Note / Note Pro recordings into private draft
ideas, unattended and at no cost beyond the Plaud subscription. It talks to the
official, free Plaud MCP server (`npx -y @plaud-ai/mcp@0.3.15`, over stdio),
lists recordings since its cursor, fetches each one's Plaud summary and
transcript, and submits them with the `submit_idea` tool (tags `plaud,voice-note`).
It needs the `dibs` binary; see [Install the `dibs` CLI](#install-the-dibs-cli).
Starting the MCP server spawns `npx`, which fetches and runs the server
package, so the machine running the poller also needs Node.js (npm) installed;
without it the command fails with
`exec: "npx": executable file not found in $PATH`.

The flow is: record on the Plaud → the Plaud app uploads and transcribes it →
`dibs ingest plaud` (one pass, or a poller) → a private draft idea appears in
Dibs, tagged `plaud`, with the Plaud summary and transcript as its body.

```sh
# Once: sign in to Plaud — see "First run: Plaud sign-in" below
# (the token stays in ~/.plaud). Then, with your hub token (see "Token" above):
export DIBS_TOKEN=...
dibs ingest plaud --dry-run          # first time: see what would be submitted
dibs ingest plaud                    # one pass, for cron/launchd
dibs ingest plaud --interval 15m     # or keep polling
```

### First run: Plaud sign-in

The Plaud MCP server owns the Plaud login, and its OAuth token lives in
`~/.plaud/tokens-mcp.json`; Dibs never reads, copies, or logs that file. With
the pinned server version (`@plaud-ai/mcp@0.3.15`) there is no sign-in URL on
first start: until the token exists (fresh setup) or after it has expired,
`dibs ingest plaud` fails immediately with an `AUTH_REQUIRED` error from
`list_files`. Sign in once by running the server's `login` command in an
interactive terminal on the machine that runs the poller — it needs a TTY on
stdin/stdout, so it cannot run through `dibs ingest plaud`:

```sh
npx -y @plaud-ai/mcp@0.3.15 login
```

It walks you through Plaud's approval flow and waits for the browser to
redirect to its callback on `http://localhost:8199`; once approved, it writes
the OAuth token to `~/.plaud/tokens-mcp.json` and later `dibs ingest plaud`
runs are unattended. The same `login` command is the recovery when an
established poller's Plaud token expires: the poller starts failing with
`AUTH_REQUIRED`, run `login` once on that machine, and it resumes.

On a headless or remote host the callback still has to reach the machine
where you run `login`. Either forward the port while you sign in:

```sh
ssh -L 8199:localhost:8199 user@host   # then run the login command there and open the approval page locally
```

or run the `login` command once on your laptop and copy
`~/.plaud/tokens-mcp.json` to the host, keeping it readable only by that
user. `--home` (or `$DIBS_PLAUD_HOME`) points the server at a different
`$HOME`, so a service account can keep its token store under, say,
`/var/lib/dibs-plaud/.plaud/` without affecting the caller's own `~/.plaud`
(run `login` with that same `$HOME` set, or copy the token there, so the
poller and the token store agree).

| Flag | Default | Purpose |
|---|---|---|
| `--server` | `$DIBS_URL` or `https://dibs.hivecommons.dev` | Dibs base URL (including any base path) |
| `--token` | `$DIBS_TOKEN` | Hub bearer token; prefer the env var, flags show up in `ps`. Never logged |
| `--interval` | `0` | Poll interval; `0` runs once |
| `--cursor` | `~/.dibs/plaud-cursor.json` | Submitted Plaud ids, newest recording time, recent submission times |
| `--mcp-command` | `$DIBS_PLAUD_MCP_COMMAND` or `npx -y @plaud-ai/mcp@0.3.15` | Plaud MCP server command (whitespace-separated, no shell quoting) |
| `--since-days` | `7` | How far back the first run looks |
| `--tags` | `plaud,voice-note` | Comma-separated tags |
| `--max-per-hour` / `--max-per-day` | `10` / `30` | Submission budget per rolling hour / 24h (`0` = unlimited) |
| `--max` | `0` | Recordings handled per run (`0` = no cap); the rest wait for the next run |
| `--dry-run` | off | Log each idea that would be submitted; submit nothing and leave the cursor untouched |
| `--home` | `$DIBS_PLAUD_HOME` or inherit | `$HOME` for the Plaud MCP server, i.e. the parent of its `.plaud/` token store |

Each recording is submitted once: its Plaud id is recorded in the cursor file
right after the submission succeeds. Recordings with no summary or transcript
yet are retried on the next run: the cursor file remembers them and the
listing reaches back to them, even after newer recordings are submitted, for
7 days from the first skip. A recording whose summary or transcript fetch
fails is retried the same way; if it still fails after those 7 days, the part
that could be fetched is submitted and a warning is logged. Long transcripts are fetched page by page
(following the server's `next_cursor`). When the budget is used up the run
logs `budget_exhausted=true`; when Dibs answers HTTP 429 it logs
`rate_limited=true`; either way the run stops and the remaining recordings
wait for the next run. Dibs' own default budget is 5 new ideas an hour and 20 a
day, so a larger backlog drains over several runs. Descriptions are cut to the 64 KiB idea body limit. The helper never reads or
copies Plaud's OAuth token (`~/.plaud/tokens-mcp.json`).

The Plaud MCP server is third-party code that `npx` fetches from the registry
on every start, so it is started with an allowlisted environment rather than
the caller's: `PATH`, `HOME` (or `--home`), `USER`/`LOGNAME`, `SHELL`,
`TMPDIR`, `TZ`, `TERM`, locale (`LANG`, `LC_*`), `XDG_*`, `NODE_*` and
`npm_config_*` settings, proxy and CA variables (`HTTP(S)_PROXY`, `NO_PROXY`,
`SSL_CERT_FILE`/`SSL_CERT_DIR`), `PLAUD_*`, `DIBS_PLAUD_*`, and the Windows
basics. Anything else — `DIBS_TOKEN`, `GITHUB_TOKEN`, cloud or model-provider
keys — never reaches it, and a name containing `TOKEN`, `SECRET`, `PASSWORD`,
`CREDENTIAL` or `AUTH` is dropped even inside those prefixes (so
`NODE_AUTH_TOKEN` is not forwarded). The default command pins the server to
version `0.3.15`; to use another version, set
`--mcp-command "npx -y @plaud-ai/mcp@<version>"` (or `$DIBS_PLAUD_MCP_COMMAND`).

Future recording timestamps are clamped to the submission time in the cursor,
so they do not move the next listing window into the future. Existing cursors
already set in the future need their `newest` field corrected manually; retain
the `seen` entries to avoid resubmitting recordings.

### Privacy

Recordings leave the device only through Plaud's own app and cloud; this
helper reads them back through Plaud's API with your Plaud login and sends
the summary and transcript text to Dibs as a *private* draft owned by your
hub identity. Nothing is published until you promote the draft. Audio is
never fetched. If you would rather not run an unattended poller, export the
transcript or summary from the Plaud app (TXT/Markdown) and upload it
yourself with `POST /api/intake` (multipart field `file`, same hub token,
25 MB cap, 10/h and 30/24h per identity); the same idea-shaping pipeline
turns it into a draft.

Cron (every 15 minutes):

```cron
*/15 * * * * DIBS_TOKEN=... /usr/local/bin/dibs ingest plaud >>"$HOME/.dibs/plaud.log" 2>&1
```

launchd (`~/Library/LaunchAgents/dev.hivecommons.dibs-plaud.plist`, load with
`launchctl load` on that file):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>dev.hivecommons.dibs-plaud</string>
  <key>ProgramArguments</key><array>
    <string>/usr/local/bin/dibs</string><string>ingest</string><string>plaud</string>
  </array>
  <key>EnvironmentVariables</key><dict>
    <key>DIBS_TOKEN</key><string>...</string>
    <key>PATH</key><string>/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin</string>
  </dict>
  <key>StartInterval</key><integer>900</integer>
</dict></plist>
```

Neither cron nor launchd reads your shell profile, so the `PATH` the poller
runs with is only what the plist (or cron's default) provides, and it must
include the directory `npx` lives in. The `PATH` in the example above covers
system and Homebrew Node installs; an nvm-installed Node sits elsewhere
(`~/.nvm/versions/node/<version>/bin`), so add that directory to the plist's
`PATH` (tilde does not expand there — spell out `/Users/<you>/...`) or
symlink `npx` into `/usr/local/bin`. Without it a poller that works in your
shell fails unattended in `~/.dibs/plaud.log` with the same
`exec: "npx": executable file not found in $PATH` error.

## Capture ideas dictated with Wispr Flow

**No setup needed for the common case.** Wispr Flow types into whatever field
has focus, so dictating straight into the idea form at
[dibs.hivecommons.dev](https://dibs.hivecommons.dev), or into an agent prompt
that calls the Dibs MCP `submit_idea` tool, already works. The poller below
is for ideas you dictate *elsewhere* (Notes, Slack, an editor) and want
collected later.

`dibs ingest wisprflow` reads Wispr Flow's local dictation history and
submits the dictations meant as ideas as private draft ideas (tags
`wisprflow,voice-note`). Wispr Flow has no dictation-history API, so it reads
the desktop app's SQLite file read-only through the `sqlite3` CLI (ships with
macOS): `~/Library/Application Support/Wispr Flow/flow.sqlite` on macOS,
`%APPDATA%\Wispr Flow\flow.sqlite` on Windows. `--db` may instead point at
a copy of that file or at an export folder of `.json`, `.ndjson`/`.jsonl`,
`.csv` or `.md` files (one dictation per markdown file). It needs the `dibs`
binary; see [Install the `dibs` CLI](#install-the-dibs-cli).

Most dictations are not ideas, so only these are imported:

- dictations that **start with a trigger phrase**, by default `dibs idea` or
  `idea for dibs` (case and punctuation do not matter: "Dibs idea: …",
  "Idea for Dibs — …"); the phrase is stripped from the idea;
- and/or, with `--apps`, dictations made in an allowed app (bundle id or
  name, e.g. `--apps com.apple.Notes` or `--apps Notes`); `--trigger ""`
  with `--apps` imports every dictation made in those apps;
- with at least `--min-words` words after the trigger.

The idea title is the first ten words after the trigger; the description is
the full dictation (your edit if you made one, otherwise Flow's formatted
text) with a footer giving the dictation time and the app.

```sh
export DIBS_TOKEN=...                   # hub bearer token
dibs ingest wisprflow --dry-run         # first time: see what would be submitted
dibs ingest wisprflow                   # one pass, for cron/launchd
dibs ingest wisprflow --interval 15m    # or keep polling
```

| Flag | Default | Purpose |
|---|---|---|
| `--db` | `$DIBS_WISPRFLOW_DB` or the per-OS path above (none on Linux) | `flow.sqlite`, a copy of it, or an export folder |
| `--trigger` | `dibs idea,idea for dibs` | Comma-separated phrases a dictation must start with; empty requires none (then `--apps` is required) |
| `--apps` | all | Comma-separated app allow-list (bundle id substring or app name) |
| `--min-words` | `5` | Minimum words after the trigger |
| `--sqlite3` | `sqlite3` | sqlite3 command used to read `flow.sqlite` |
| `--server`, `--token`, `--interval`, `--since-days`, `--max-per-hour` / `--max-per-day`, `--max`, `--dry-run` | as for `dibs ingest plaud` | Shared with `dibs ingest plaud` |
| `--cursor` | `~/.dibs/wisprflow-cursor.json` | Submitted transcript ids, newest dictation read, recent submission times |
| `--tags` | `wisprflow,voice-note` | Comma-separated tags |

Each dictation is submitted once (dedupe on Wispr Flow's
`transcriptEntityId`). The cursor follows the newest finalised dictation
read, idea or not, and each run re-reads two hours behind it, because Flow
updates a row in place when it finishes formatting. Archived dictations and
the audio/screenshot columns are never read. Run it where Wispr Flow runs
(your Mac or PC), from cron or launchd as for Plaud with `wisprflow` in place
of `plaud`. Dibs' own budget of 5 new ideas an hour and 20 a day by default
applies here too, so a larger backlog drains over several runs. On macOS the
process reading `flow.sqlite` may need Full Disk Access. The table schema is community-documented and may change with a Wispr
Flow release; the export-folder path is the fallback.

## Operations and further reading

- [MCP Registry publishing](docs/mcp-registry.md): listing manifest and operator steps for DNS authentication, publication, and verification.
- [Runbooks](runbooks/): [incident response](runbooks/incident-response.md), [release rollback](runbooks/release-rollback.md), [data recovery](runbooks/data-recovery.md), [SLOs](runbooks/slo.md), and a [postmortem template](runbooks/postmortem-template.md).
- [CONTRIBUTING.md](CONTRIBUTING.md): DCO sign-off, CI requirements, and code conventions.
- [Idea intake trust and abuse controls](docs/idea-intake-trust.md): moderation states and per-ideator rate limits are implemented; the quality hint is still a proposal.

## Development

Requires Git and Go 1.27 or newer. Clone
`https://github.com/hivecommons/dibs.git`, then run these commands from the
checkout's top-level `dibs` folder. For authenticated local use, follow
[Running locally with sign-in](#running-locally-with-sign-in); fakehub is
for development only, not a production authentication service.

```sh
go test -race -count=1 ./...
go run ./cmd/dibs            # serves on :8080 at /
go build -o dibs ./cmd/dibs  # builds the binary (plain `go build ./...` writes none)
./dibs --version             # prints the embedded commit
```

### Running locally with sign-in

Every route except the [public surface](#public-surface-no-sign-in-required)
needs a hive hub session. For local work, [`hack/fakehub`](hack/fakehub/main.go)
is a dev-only stand-in for the hub: it accepts any non-empty `hive_hub_user`
cookie as that user and serves the committed repo feed fixture (its
content changes on re-record). Run it in one terminal, then point Dibs at it
in another:

```sh
go run ./hack/fakehub        # listens on :9999 (override with FAKEHUB_ADDR)
HUB_URL=http://127.0.0.1:9999 DATA_DIR=./data go run ./cmd/dibs
curl -H 'Cookie: hive_hub_user=dev' http://127.0.0.1:8080/api/me
```

To load richer repo profiles than the fixture feed, also set
`REPOS_SEED_FILE=hack/seed-repos.example.json`.

### Smoke-testing the container image

`docker build` only proves the image compiles. [`hack/smoke.sh`](hack/smoke.sh)
runs it the way [`deploy/deployment.yaml`](deploy/deployment.yaml) does
(uid 65532, read-only root filesystem, only `/data` writable, all
capabilities dropped) and checks `--version` is stamped, `/healthz` and
`/readyz` answer 200, the landing page serves with `HUB_URL` substituted
and the security headers set, the auth wall answers 401/502 around the
public API, `/metrics` exposes the `dibs_*` series the alerts query
(labelled by the route groups just exercised), and SIGTERM drains to
exit 0:

```sh
docker build --build-arg GIT_HASH="$(git rev-parse HEAD)" -t dibs:smoke .
hack/smoke.sh dibs:smoke "$(git rev-parse HEAD)"
```

## Contributing & Community

Dibs is part of [Hive Commons](https://hivecommons.dev), a family of tools for working with AI agents.

- Want to contribute? See [CONTRIBUTING.md](CONTRIBUTING.md) for DCO sign-off, the CI and coverage gates, and code conventions.
- Found a bug? Open a [bug report](https://github.com/hivecommons/dibs/issues/new?template=bug_report.yml). Have an idea for Dibs itself? Open a [feature request](https://github.com/hivecommons/dibs/issues/new?template=feature_request.yml).
- Reporting a security vulnerability? Follow [SECURITY.md](SECURITY.md) to report it privately, not through public issues.
- Questions? Join the [Hive Commons Discord](https://hivecommons.dev/discord), or watch the hive live on [Twitch](https://www.twitch.tv/hivecommons). To talk to the maintainers live, join the biweekly [Hive Commons community meeting](https://docs.hivecommons.dev/docs/community/meetings).
- Please follow the [Hive Commons Code of Conduct](https://github.com/hivecommons/.github/blob/main/CODE_OF_CONDUCT.md).

## License

Apache-2.0 — see [LICENSE](LICENSE).

Handshake icon: [Twemoji](https://github.com/twitter/twemoji), [CC-BY 4.0](https://creativecommons.org/licenses/by/4.0/).
