# Vektail Vault proposal

The desktop client owns the approval surface. The VM and model are untrusted. A worker with shell access can inspect its own environment, browser, filesystem and network tools. Never deliver a reusable secret to that VM, including through browser autofill.

## What the person sees

Settings → Vault has Logins, Payments, Contact info and API connections. Each entry shows an alias, permitted sites and actions, expiry, recent use and a revoke button. Only a trusted account surface outside the workspace can create or change entries. Chief may request an action by alias. The app shows the actual destination, action, bot, thread, scope and expiry before approval. Declining returns a denial and leaves the task paused for alternatives.

## How a request works

1. A separate service authenticates the account and checks workspace and bot ownership. Keep values encrypted under a managed key outside the VM. Return only scoped aliases to Chief.
2. Bind a single-use approval to a canonical operation and input digest, user, bot, run, destination, amount and currency where applicable. Reject changed inputs, redirects, expired grants, replay and cross-account requests.
3. Execute a predefined operation inside the service. Use fixed provider endpoints and typed parameters. No arbitrary URLs, shell environment injection or raw response forwarding. Return a minimal allowlisted receipt. Audit grants and results without payloads.
4. Use provider-hosted checkout and payment-method references for a supported merchant integration. Require explicit approval per charge. Never collect card numbers or security codes in Vektail. This does not enable arbitrary third-party checkout. Use user takeover for unsupported sites, without claiming the shared VM isolates login secrets.
5. For login integrations prefer delegated provider APIs. For private interactive logins a separate isolated browser is required. Keep browser state, cookies, DOM and screenshots away from the worker. For routines default to no access and request a fresh approval when sensitive steps arise.

## Release checks

Start with a mock provider and synthetic canaries. Test malicious page instructions, worker shell access, changed destination, redirect, replay, concurrent use, revocation, account switching and reconnect. Search chat, logs, exports, screenshots and error responses for canaries. Require independent security review before accepting real data.
