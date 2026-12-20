# trackslash

**The open issue tracker your coding agents can actually use.**

trackslash is a fast, self-hostable issue tracker built as a single Go application backed by PostgreSQL. Its HTTP API, built-in MCP server, and project context give developers and coding agents access to the same project work.

> [!NOTE]
> You run trackslash at your own risk, but I have been using it successfully in production for months.

## What it does

- Tracks projects, issues, sub-issues, comments, links, tags, priorities, due dates, and sprints. Sprints are optional per project: without them, work is picked up one issue at a time.
- Marks each issue for an agent or a human, so agents can find their work and hand an issue to a person when they get stuck.
- Repeats issues on a schedule (daily, weekly, monthly, yearly, the 3rd Wednesday of the month, or cron). Only one repetition is open at a time: completing it creates the next, skipping any dates that already passed.
- Keeps project and issue context, plus free-form project whiteboard notes, addressable from the UI, HTTP API, and MCP.
- Lets agents ask people for decisions through forms: an agent sets the questions and suggested answers, and the person answers in the browser on one focused page. The Inbox lists every form waiting on you across projects, with a count in the sidebar. The agent can wait for the answers itself, so nobody has to go back and tell it the form is done. An agent can answer and submit a form addressed to the account it acts for through MCP, and the form is marked as answered by an agent.
- Exposes MCP tools, resources, and prompts for issue work, planning, context, attachments, users, and tokens.
- Supports project membership, read-only roles, public project views, passkeys, password login, and API tokens.
- Runs a project as a help desk if you want: it stays private, anyone signed in can file issues through its link and follow only the ones they filed, and members choose which comments to share with them.
- Streams realtime changes through PostgreSQL-backed events.
- Stores attachments locally or in S3-compatible object storage.
- Ships as one Go application plus PostgreSQL, with frontend assets and migrations embedded in the production image.

## Development preview

The [trackslash project](https://trackslash.com/badbundle/projects/TRACK) is publicly readable as a development preview. It demonstrates the current product while trackslash remains experimental; it is not a hosted product offering or a production-readiness claim.

## Connect a coding agent with MCP

Create an API token from **Tokens** in the trackslash UI, then put it in an environment variable rather than a committed configuration file:

```sh
export TRACKSLASH_TOKEN='<your-token>'
```

The MCP endpoint is `https://<host>/mcp`. For a local instance, use `http://localhost:8080/mcp`.

An API token is the simplest way to connect a CLI agent and is used by every command below. trackslash also speaks OAuth 2.1, so clients that prefer to discover and authorize for themselves — including `claude mcp add --transport http` — work without a token being pasted anywhere. See [Add trackslash as a custom connector](#add-trackslash-as-a-custom-connector).

### Codex

```sh
codex mcp add trackslash \
  --url https://<host>/mcp \
  --bearer-token-env-var TRACKSLASH_TOKEN
```

### Claude Code

```sh
claude mcp add-json trackslash \
  '{"type":"http","url":"https://<host>/mcp","headers":{"Authorization":"Bearer ${TRACKSLASH_TOKEN}"}}'
```

### Cursor

Add this server to `.cursor/mcp.json` for one project or `~/.cursor/mcp.json` globally:

```json
{
  "mcpServers": {
    "trackslash": {
      "type": "http",
      "url": "https://<host>/mcp",
      "headers": {
        "Authorization": "Bearer ${env:TRACKSLASH_TOKEN}"
      }
    }
  }
}
```

Restart the client after changing its MCP configuration. Keep the token out of source control and revoke it from **Tokens** when it is no longer needed.

## Add trackslash as a custom connector

Hosted clients such as Claude.ai connect over OAuth rather than a pasted token,
and ask for a client ID and secret. Register one from **Tokens → Connectors**:

1. Choose **Register connector** and give it a name.
2. Enter the redirect URI the client will use, one per line and exactly as the
   client writes it. For Claude that is `https://claude.ai/api/mcp/auth_callback`.
3. Copy the **client ID** and **client secret**. The secret is stored only as a
   hash and is shown once; if it is lost, register a new connector.
4. In the client, add a custom connector pointing at `https://<host>/mcp` and
   paste in the ID and secret.

Each person who connects signs in to trackslash and approves the connector for
themselves, and it then acts with their permissions — the same access an API
token they created would have. Revoking a connector from **Tokens** disconnects
it immediately for everyone who approved it.

trackslash supports the authorization code flow with PKCE, and refresh tokens.
It does not implement dynamic client registration, which is why the client asks
for an ID and secret, and it has no client credentials grant: every token
belongs to a person. Set `TRACK_SLASH_PUBLIC_ORIGIN` in production so the
discovery documents advertise a stable address.

## Self-hosting

trackslash can be self-hosted under the MIT License with PostgreSQL and either local or S3-compatible object storage. For a local source-based instance, you will need Go 1.26.3, Node.js 20 or newer, and Docker:

```sh
cp .env.example .env
make up
make run
```

The app will be available at [http://localhost:8080](http://localhost:8080). Run `make seed` to add demo data.

## Readiness caveat

Self-hosting is available for development and evaluation, not as a production-readiness promise. Interfaces, migrations, storage behaviour, and deployment requirements may change. Back up both PostgreSQL and object storage, test restores, review migrations before upgrades, and keep your own recovery plan.

## Development commands

Useful commands:

```sh
make test
make build
make assets
make assets-check
make down
```

### Browser tests

`e2e/` holds Playwright tests that drive a real server in headless Chromium: search, the sprint chart and Insights with their ways back, a change from another browser reaching an open sprint board, sprints turned off under an open board, and the project views on a dense and an empty project at phone and laptop widths in light and dark. Playwright starts `scripts/e2e-server.sh`, which seeds the database named by `E2E_DATABASE_URL` (it must start empty) with `go run ./cmd/seed -scale` and runs trackd on port 8931. `e2e/auth.setup.mjs` signs in once and every test reuses that session, so a run stays under the login rate limit.

```sh
npx playwright install chromium --only-shell   # once
make e2e                                       # recreates the track_e2e database, then runs the tests
```

Outside CI, Playwright reuses a server already listening on the port, so the tests can run again without seeding. Set `E2E_SCREENSHOTS` to a folder to save each view the layout test checks. CI runs the same tests in the `browser e2e` job.

To look at the dense and empty projects yourself, run `make seed SEED_SCALE=1`: "Platform Backlog" has 300 issues and a running sprint whose scope changed, and "Fresh Start" has nothing in it.

Frontend dependencies are pinned in `package-lock.json`. Generated CSS and JavaScript are committed under `internal/server/static` so the Go binary and Docker image do not need Node.js at runtime. Run `make assets` after changing templates, Tailwind source, or frontend dependencies; CI runs `make assets-check` to catch stale output.

## Deployment reference

The [deployment notes](DEPLOYMENT.md) document the current container image, migration job, origin and proxy settings, session limits, development-preview terms flag, request limits, and object-storage configuration. Treat them as an evolving operator reference, not a production support commitment.

## Issue tracking

Bugs, feature requests, and planned work for trackslash are tracked in trackslash itself: the [`TRACK` project](https://trackslash.com/badbundle/projects/TRACK), owned by `badbundle`, on the development preview at trackslash.com. It is the source of truth for what's open, in progress, and done. GitHub Issues is not used.

The project is public: anyone can read it, and anyone signed in to the preview can file an issue. Coding agents can read and update it through the preview's MCP server at `https://trackslash.com/mcp`; see [Connect a coding agent with MCP](#connect-a-coding-agent-with-mcp). Issues are referred to by their ref, such as `TRACK-45`.

## Security and legal

- Report vulnerabilities through the [security policy](SECURITY.md), published for the preview at [trackslash.com/security](https://trackslash.com/security), not a public issue.
- The Bad Bundle-operated development preview is governed by its [Preview Terms](legal/TERMS.md) and [Privacy Notice](legal/PRIVACY.md), published at [trackslash.com/terms](https://trackslash.com/terms) and [trackslash.com/privacy](https://trackslash.com/privacy). Those documents do not govern independent self-hosted installations.
- Use of the trackslash name and branding is described in the [trademark policy](TRADEMARKS.md).

## License

[MIT](LICENSE)
