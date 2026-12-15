use tauri::WebviewUrl;
use tauri::WebviewWindowBuilder;

/// Open a URL in a small in-app browser window instead of the system browser.
/// Keep-alive is not needed: the window is its own webview and closing it
/// destroys it.
#[tauri::command]
fn open_in_app_browser(app: tauri::AppHandle, url: String) -> Result<(), String> {
    use std::sync::atomic::{AtomicU64, Ordering};
    static COUNTER: AtomicU64 = AtomicU64::new(0);
    let n = COUNTER.fetch_add(1, Ordering::Relaxed);
    let label = format!("link-viewer-{n}");
    WebviewWindowBuilder::new(&app, &label, WebviewUrl::External(url.parse().map_err(|e| format!("bad url: {e}"))?))
        .title("Vectrabot — Link")
        .inner_size(1024.0, 768.0)
        .min_inner_size(420.0, 320.0)
        .build()
        .map_err(|e| format!("could not open link: {e}"))?;
    Ok(())
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_opener::init())
        .invoke_handler(tauri::generate_handler![open_in_app_browser])
        .run(tauri::generate_context!())
        .expect("Vectrabot failed to start");
}
