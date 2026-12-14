// An explicitly enabled local-only path. Never sends a workspace session to a
// remote origin or retries a chat request on an ambiguous failure.
function loopbackOrigin(address) {
  try {
    const url = new URL(address);
    if (!["http:", "https:"].includes(url.protocol) ||
        !["127.0.0.1", "localhost", "[::1]"].includes(url.hostname) ||
        url.username || url.password || url.pathname !== "/" || url.search || url.hash) return null;
    return url.origin;
  } catch { return null; }
}

export function rustPreviewTarget(href, host) {
  const page = loopbackOrigin(new URL("/", href).href);
  if (!page || new URL(href).searchParams.get("rustChat") !== "1") return null;
  return loopbackOrigin(host);
}

export async function sendRustPreview(origin, token, thread, message, transport = fetch) {
  if (!origin || loopbackOrigin(origin) !== origin || !token ||
      !/^[a-zA-Z0-9_-]{1,64}$/.test(thread) || !message.trim()) {
    throw new Error("The local Rust preview is unavailable for this thread.");
  }
  const response = await transport(origin + "/v1/chat/experimental", {
    method: "POST",
    headers: { accept: "application/json", authorization: "Bearer " + token, "content-type": "application/json" },
    body: JSON.stringify({ agent: "default", thread, message }),
    credentials: "omit",
    redirect: "error",
    cache: "no-store",
  });
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(data.error || `Rust chat unavailable (${response.status})`);
  if (typeof data.text !== "string" || !data.text.trim()) throw new Error("The Rust chat returned no reply.");
  return data.text;
}
