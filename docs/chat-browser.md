# Chat browser control

Vectra chat can finish a small browser task by itself, on the bot's own desktop browser, without starting a workspace job. Examples are opening a page and reading it, clicking through one link, filling and submitting one short form, or showing the person a screenshot.

## How it works

1. `tryRustTurn` adds `browserBrief()` to the chat system prompt. The prompt lists the allowed actions and says when to dispatch instead.
2. To act, the model replies with `VECTRA_BROWSER_V1` followed by one JSON action. `parseBrowserAction` accepts it only if it is exactly one allowed action with only that action's fields.
3. `browserTurn` (`backend/chat_browser.go`) runs the loop:
   - It connects to the bot's Chromium over the Chrome DevTools Protocol. The main desktop uses 127.0.0.1:9222; bot slot N uses 12000+N, the same ports the image's `browser-runtime/start.sh` assigns.
   - It runs the action and posts it as a normal tool card, titled for example "Browser: open example.com" with kind `fetch`. Screenshots are attached to the card as chat images.
   - It sends the result back to the model as untrusted page data in `<browser_result>`, marked with `browserStep`.
   - It repeats until the model answers in plain text, returns `VECTRA_DISPATCH_SUPERCHARGE_V1`, or hits a limit.
4. `vectra-chat` (cloud-infra `tools/vectra-chat/src/browser.rs`) never stores raw action JSON or full page text. History keeps `[Browser step: open https://…]` and a result capped at 1,500 bytes, labelled as browser data rather than as the person's words. A worker review that asks for a browser step is rejected.

## Allowed actions

| Action | Arguments | What it does |
|---|---|---|
| `open` | `url` (http or https) | Loads the page, waits until it is ready, and returns its text and numbered elements. |
| `read` | none | Reads the page again with fresh refs. |
| `click` | `ref` (`e1`…) | Scrolls the element into view and clicks it with a real pointer event. |
| `fill` | `fields`: 1–6 items of `{ref, value}` | Types plain text up to 500 characters per field, or picks a `<select>` option. |
| `press` | `key`: `Enter`, `Tab` or `Escape` | Sends one key. |
| `screenshot` | none | Shows the person a JPEG of the page. |

The model never gets page scripts, `evaluate`, downloads, uploads, file URLs or tab management.

## Limits and safety

- **Steps:** at most 6 actions per turn. Going past that posts a notice and hands the task to a workspace job.
- **Time:** 2 minutes for the whole loop and 25 seconds per action. A timeout hands the task to a workspace job. Stop in the app cancels the loop like any chat turn.
- **Human checks:** a page whose text looks like a CAPTCHA, Turnstile, "verify you are human" or an "unusual traffic" wall ends the loop and goes to a workspace job. The worker follows the full site rules in `sandboxBrief`: it solves puzzles, stops at banned addresses and region walls, and uses `browser_handoff` for scored challenges. Chat never tries these itself.
- **The person's secrets:** password, file, one-time-code, card, CVV, IBAN and similar fields are refused before typing. The model is told to dispatch, and the worker hands sign-ins and payments to the person. Values that look like API keys or tokens are rejected, typed values never appear on tool cards, and secrets in page text are redacted before they reach the model.
- **Addresses:** only http and https are allowed. Link-local and metadata addresses are refused. On loopback and private addresses, the workspace's own ports are refused: the host on 8790, DevTools on 9222, the sidecars on 9223 and 9224, VNC, envd, and the per-bot range 10000–13300. The person's own dev servers, such as localhost:3000, are allowed.
- **Prompt injection:** observations are wrapped as untrusted data and capped at about 6 KB per step.

## Tests

- `backend/chat_browser_test.go` covers parsing and the allowlist, the URL guard, port mapping, observation bounds, and card redaction. It also has end-to-end routing tests with a fake bridge and browser: a small task answered in chat, the step cap dispatching, a human check dispatching, and the model escalating mid-task. The DevTools driver is tested against a fake DevTools websocket.
- `backend/chat_browser_live_test.go` drives a real Chromium. It is skipped unless `VECTRABOT_LIVE_CDP` is set. Run it inside a workspace sandbox with a local form page on port 8000:

  ```sh
  VECTRABOT_LIVE_CDP=http://127.0.0.1:9222 VECTRABOT_LIVE_WEB=https://example.com ./host.test -test.run TestLiveChatBrowser -test.v
  ```
