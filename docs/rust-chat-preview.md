# Vectra chat

Normal chat in Vectrabot goes through Vectra. The Go workspace host (port 8790)
still serves every route, but each chat message is answered by the Rust
`vectra-chat` engine from Cloud Infra (`tools/vectra-chat`). It asks
Supercharge for a model-only reply and never runs tools itself.

## How it runs in a workspace

- The gateway starts the host with `VECTRABOT_RUST_NORMAL_CHAT=1`,
  `VECTRABOT_RUST_CHAT_BIN` and `VECTRABOT_RUST_CHAT_DB`
  (`cloud-infra/apps/gateway/src/vectrabot-host.ts`).
- The gateway image builds `vectra-chat` (the `chat` stage in
  `cloud-infra/apps/gateway/Dockerfile`, static musl build with bundled
  SQLite) and installs it at `/home/user/.vectrabot/bin/vectra-chat` when it
  attaches the host. If that copy is missing, the host falls back to
  `/usr/local/bin/vectra-chat`. The E2B template does not install it.
- If the engine is missing or not executable, the host logs why at startup
  (`Vectra chat engine disabled: ...`). Normal chat then fails closed with
  "Vectra chat engine is unavailable" instead of falling back to Supercharge,
  unless `VECTRABOT_ALLOW_SUPERCHARGE_CHAT=1` is set.

## What a message does

1. A client posts to `/api/bots/{id}/messages`. The web app reaches the host
   through the gateway.
2. Vectra answers directly, or returns `VECTRA_DISPATCH_SUPERCHARGE_V1` (or the
   message starts with `/work`) to start a workspace job.
3. A workspace job runs on its own lane. Vectra posts "On it", Supercharge does
   the work, and Vectra writes the final answer from the worker's private
   report. Chat keeps answering while the job runs.
4. Tagging another bot with `@Name` consults it (up to 4 per message). Vectra
   can also pick a specialist itself.
5. Workspace workers use the `vectra-bot` command to list, create or delete
   bots, ask another bot, check jobs, and save memory notes with
   `vectra-bot remember`. A note is saved on the bot whose worker ran the
   command.
6. Each bot keeps up to 40 memory notes, which are added to its chat prompt.

Stop in the composer ends the chat reply in progress. A background job keeps
running; stopping the thread while no chat reply is in progress stops the job.

Permissions are always approve. The permission control was removed from the
PC and Android settings.

## Local Rust chat preview

The older experimental route is still available for local development. Configure
these settings on a local development instance:

- `VECTRABOT_RUST_CHAT_BIN`: absolute path to the built Cloud Infra
  `vectra-chat` binary.
- `VECTRABOT_RUST_CHAT_DB`: absolute path to a new private SQLite state file.
  Keep it outside shared or synced folders.
- `VECTRA_SUPERCHARGE_BIN`: absolute path to the Supercharge binary that
  advertises the model-only extension.

Use `POST /v1/chat/experimental` with the existing host bearer session and a
JSON body such as `{"agent":"default","thread":"trial","message":"hello"}`.
The reply is `{"text":"..."}`. The route is absent unless the two host
settings are absolute paths. It caps concurrent chats at two, and accepts only
one request at a time per agent and thread.

For the local desktop-web UI, serve `frontend/` on loopback and open the
local-cloud URL with `&rustChat=1` (or `?rustChat=1`). The composer footer
shows **Rust preview**, a separate text-only conversation.

Checks from the Vectrabot root:

```sh
node --test frontend/rust-chat-preview.test.mjs
node frontend/tests/rust-chat-preview-browser.mjs frontend
cd backend
go test ./...
# Include the actual Rust client and an isolated fake Supercharge provider:
VECTRABOT_TEST_RUST_CHAT_BIN=/absolute/path/to/vectra-chat go test -count=1 ./...
```
