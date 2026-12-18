# Vectra revamp: changes and verification

Development review. These changes have not been deployed or installed on a phone. The priority is the Rust CLI, then desktop/mobile parity and
production cloud hardening.

## 1. Rust CLI and Supercharge

- Added `cloud-infra/tools/vectra-chat`, a Rust client. It delegates login and
  model selection to Supercharge, and never copies provider credentials.
- `status` reports the selected model and model-only bridge version without
  sending a generation request. `setup` opens Supercharge's own login.
- `repl` and `talk` save chat per profile/thread in private SQLite. The model
  receives a bounded recent window plus bounded, same-thread keyword recall.
  It is not a guarantee of perfect recall.
- `chat` supports an optional system prompt and `-` for piped input instead of
  placing sensitive text in shell history.
- Work is explicit: separate Supercharge workers verify ask mode, never approve
  tool requests silently, and keep ordinary narration out of chat. The agent
  reports the final result and supports checking job status. Autonomous tool
  routing and interactive approval handoff are not implemented.
- The image planner caps live image references at four or the model's lower
  limit, considers a supplied byte budget, and can pin an older original. It
  uses existing captions when available. Live image upload, vision calls, and
  automatic caption generation are not yet wired.
- Optional disk admission checks measured available bytes against requested
  growth and headroom before a worker launches. It does not alter disk size,
  delete files, or use B2 automatically.

The optimized client is installed separately as `~/.local/bin/vectra-chat`.
The regular Supercharge executable was not overwritten. The companion
Supercharge development binary built on E2B and returned through authenticated
4 MiB chunks; the full artifact SHA-256 was verified before install.

```sh
vectra-chat --version
vectra-chat status
vectra-chat repl
vectra-chat profile default ./system-prompt.txt
vectra-chat talk default my-thread -
```

Verified: 28 Rust tests, Clippy, a real interactive provider reply through the
installed CLI saved exactly once, and a separate live authenticated
Go → Rust → Supercharge check with a custom system prompt.

## 2. Desktop web

The existing workspace session guards the opt-in text preview. It is
loopback-only in the web UI, never redirects or sends a retry after a failed
chat, and leaves the regular bot composer unchanged. The isolated Chrome test
verified its request and literal reply rendering.

Terminal and desktop dependencies are now lazy. In the repeatable Chrome
fixture, initial startup/chat loaded **0 of 4** vendor assets that were
previously eager, deferring **698,760 uncompressed bytes**. Opening Terminal
loads just its three assets; watching the desktop triggers none of the other
assets, and taking desktop control loads only noVNC. The fixture mounts real
xterm and a mock VNC connection. It is not a live shell/VNC check or an
internet cold-start latency measurement.

## 3. Android

The separately named preview build uses the actual Cloud Workspace screen.
It asks the paired host whether the Rust preview is enabled and uses that
existing workspace session. The preview dialog is text-only, separate from the
ordinary composer, and disabled in release builds.

Cloud sign-in now has one owner for the initial workspace fetch rather than
running the post-login fetch both inside submit and again on token change.
The client ignores a stale workspace-list/attach result after sign-out and
shows retry controls instead of an endless loader if the list fails. Chat uses one pass to group visible transcript rows and stable keys when older
messages are prepended. Hidden tool events no longer trigger a scroll-to-bottom
animation. Meaningful device frame-time measurements remain to be collected.

Existing cloud sessions migrate into Android Keystore-backed encrypted
storage. New cloud tokens are not stored in plain preferences or saved UI
state. The old account preferences are excluded from backups, and authenticated
cloud requests no longer follow redirects. The Android event stream now sends
its workspace token in the Authorization header rather than in the URL. This
is client-side hardening, not a replacement of Vektail Cloud's server-side auth
design.

The Android preview APK assembled and its debug signature verified. Its
separate package is `com.openmausbot.companion.preview`. All 22 targeted tests
passed: 16 bot-client, 3 credential migration, 2 transcript planning, and 1
Compose dialog test. The full Kotlin core suite reported 53 failures from
missing recorded JSON fixtures in this checkout. No physical-phone test is
claimed. The local APK is `app/app/build/outputs/apk/preview/app-preview.apk`.

## 4. Cloud Infra

The gateway now coalesces concurrent readiness work for the same authorized
in-process session. A fixture with 20 callers invoked one readiness operation
instead of 20. Different sessions do not share results, failures are not
cached, and later requests still check fresh state. This is scoped to one
gateway process and is not a production latency measurement.

Verified: TypeScript check and all three new gateway tests. Full suite: 52/53
passed; original tracked HEAD passed 49/50 and failed the same pre-existing
pinned-release fixture check. The sibling release snapshot lacks
`public/managed-mcp/runtime-1/control.mjs`. No pins were changed.

For production, keep text chat outside E2B; wake one private execution sandbox
per active workspace. Start at 80 active workspace leases against the account's
100 slots, with headroom and account-fair queuing. Enforce tenant IDs in the
control plane and persist session/lease records there before any start/resume.
See `cloud-infra/tools/vectra-chat/RUNTIME.md`. This scheduler is a proposal, not
a deployed change. B2 is for private inactive artifacts and restore points;
keep active files, build caches, and SQLite on real local disk.

## Verification to finish before production

- Measure real p50/p95 sign-in, workspace attach, first transcript and
  time-to-first-token on PC and Android; the current fixtures count requests
  and avoid claiming a wall-clock speedup in production.
- Run the Android preview on a phone and desktop tools against a real test
  workspace; verify workspace switching, auth expiry and reconnect behavior.
- Verify server-side token expiry/revocation, session isolation across tenants,
  and rate limits before changing the auth protocol or rolling out shared chat.
- Decide whether the existing web bearer persistence should move to an
  HttpOnly, same-site session through a first-party proxy; this is not shipped.
- Finish live image upload/captioning, worker approval UI, and controlled
  rollback before replacing the current chat routes.
