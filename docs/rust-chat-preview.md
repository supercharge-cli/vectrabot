# Local Rust chat preview

The existing Go host and clients stay on their current routes. To expose the
Rust preview through the same authenticated workspace host, configure these
settings on a local development instance:

- `VECTRABOT_RUST_CHAT_BIN`: absolute path to the built Cloud Infra
  `vectra-chat` binary.
- `VECTRABOT_RUST_CHAT_DB`: absolute path to a new private SQLite state file.
  Keep it outside shared or synced folders.
- `VECTRA_SUPERCHARGE_BIN`: absolute path to the separate development
  Supercharge binary that advertises the model-only extension.

Use `POST /v1/chat/experimental` with the existing host bearer session and a
JSON body such as `{"agent":"default","thread":"trial","message":"hello"}`.
The reply is `{"text":"..."}`. The default profile needs no setup. Set up named
profiles and custom system instructions with the Rust CLI against the same
database before using a named agent here. The route is absent unless the two
host settings are absolute paths. It doesn't expose jobs, shell, or a free-form
tool endpoint. It caps the host's concurrent chats at two, and accepts only one
request at a time per agent and thread.

For the local desktop-web UI, serve `frontend/` on loopback and open the usual
local-cloud URL with `&rustChat=1` (or `?rustChat=1` when there are no other
parameters). Attach to a local workspace whose host address is also loopback.
The composer footer shows **Rust preview**. It opens a separate text-only
conversation path using the current thread ID in the Rust database. The
ordinary composer is unchanged.

Checks from the Vectrabot root:

```sh
node --test frontend/rust-chat-preview.test.mjs
node frontend/tests/rust-chat-preview-browser.mjs frontend
cd backend
go test ./...
# Include the actual Rust client and an isolated fake Supercharge provider:
VECTRABOT_TEST_RUST_CHAT_BIN=/absolute/path/to/vectra-chat go test -count=1 ./...
```

The Chrome test uses a disposable profile and a loopback-only fixture.

## Android preview build

Build the separate `preview` APK from `app/` with
`./gradlew :app:assemblePreview`. Targeted tests:
`./gradlew :app:testDebugUnitTest --tests '*RustChatPreviewRenderTest' --tests '*BotsClientTest' --tests '*CloudCredentialStoreTest'`. This APK has its own application ID
and pairing. Debug and release builds do not show the experimental action.
On the preview APK, connect to the intended authenticated workspace as usual.
Open a bot chat in the Cloud Workspace view and tap **Rust chat preview** below
the tab bar. The action is listed only
if the host's authenticated capability request succeeds. Messages in the
preview do not go to the normal composer or trigger coding workers.

The preview does not replace normal mobile or production chat, migrate past
sessions, or expose image or worker events. Keep it disabled in production.
