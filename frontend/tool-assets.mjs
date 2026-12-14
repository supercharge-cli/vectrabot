// Keep interactive desktop/terminal dependencies off the sign-in and chat path.
const pending = new Map();
function load(path, css = false) {
  const url = new URL(path, import.meta.url).href;
  if (pending.has(url)) return pending.get(url);
  const element = document.createElement(css ? "link" : "script");
  if (css) { element.rel = "stylesheet"; element.href = url; }
  else { element.src = url; }
  const task = new Promise((resolve, reject) => {
    element.onload = resolve;
    element.onerror = () => reject(new Error("Could not load " + path));
    document.head.append(element);
  }).catch(error => {
    pending.delete(url);
    element.remove();
    throw error;
  });
  pending.set(url, task);
  return task;
}

export const loadDesktopAssets = () => load("vendor/novnc/rfb-bundle.js");
export const loadTerminalAssets = () => Promise.all([
  load("vendor/xterm/xterm.css", true),
  load("vendor/xterm/xterm.js").then(() => load("vendor/xterm/addon-fit.js")),
]);
