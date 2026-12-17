# Vectrabot: what's left

## Current state

- Vectrabot `main` is at `8e6b439` ("Give agents durable memory and a live
  view of workspace jobs") and is on GitHub.
- The gateway image builds the host from `VECTRABOT_SHA=8e6b43914ef641214bec30ef557843d5d0a21d60`
  (`cloud-infra/apps/gateway/Dockerfile`). Whether production runs that build
  depends on the last Coolify deploy. Do not redeploy without approval. Build
  pack stays Dockerfile, base dir `/apps/gateway`.
- Normal chat runs through the Vectra chat engine (`vectra-chat`). See
  `docs/rust-chat-preview.md`.

## Chat fixes (local commits, not pushed)

- The gateway image now builds `vectra-chat` and installs it next to the host
  at `/home/user/.vectrabot/bin/vectra-chat`. Before this, nothing installed
  it at the `/usr/local/bin/vectra-chat` path the host was given. The host
  logs why the engine is disabled when it cannot load it. This needs a gateway
  image rebuild and deploy, with approval.
- `vectra-bot remember` saves notes on the bot whose worker ran it, not
  always on the main bot.
- The memory notes were added to the chat prompt twice. They now appear once.
- Always approve stays the fixed permission mode. The "drop Always approve"
  commit removed the control because permissions are always approve. Leftover
  dead UI code that still sent a permission change was removed.
- Stop during a chat reply ends that reply and leaves a background workspace
  job running. With no chat reply in progress, Stop stops the job.
- `TestChatIsAnsweredWhileAWorkspaceJobRuns` was flaky because
  `finishWorker` called `publishSession` while holding `store.mu`, which
  deadlocked the host when a job ended. That is fixed. The test now holds the
  job open until the chat answer arrives.

## Still to do

1. **Deploy.** Push the local commits and rebuild/redeploy the gateway on
   Coolify only with approval, so production gets the chat engine and the
   fixes above.
2. **Browser control.** Installing BrowserOS neo, setting up Supercharge in it,
   and letting Vectra drive the browser for small tasks is in progress on a
   separate branch.
3. **Built desktop app is not verified.** Rebuild the RPM, install it, sign in,
   take over, and check the canvas, mouse, keyboard, and terminal.
4. **Model save was not reproduced against production.** The race is fixed and
   covered by `TestProviderSaveWaitsForInFlightCall`. A live save on a real
   workspace is still the check that it no longer returns 502.
5. **Windows, macOS, and .deb** still come only from
   `.github/workflows/desktop.yml` on a `v*` tag. Do not create a tag unless
   a release is wanted.
6. **Naming.** The Android package still uses the old project name. The owner will rename it.
   owner will rename it.
7. **Security.** The old template `supercharge-full-sandbox` still exposes
   desktop ports. Production should stay on `vectrabot-workspace`. Host
   `/config` still echoes a provider key to its owner. Rotate keys that were
   pasted into chat.
8. **Test account** `vectrabot-test+20261126t144301z@example.com` is still on
   production. Delete any workspace left on it.
