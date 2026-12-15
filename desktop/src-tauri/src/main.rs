#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    // Fedora's WebKitGTK renderer can create a gray window when DMA-BUF
    // rendering is enabled. Set the workaround before Tauri initializes GTK.
    #[cfg(target_os = "linux")]
    if std::env::var_os("WEBKIT_DISABLE_DMABUF_RENDERER").is_none() {
        std::env::set_var("WEBKIT_DISABLE_DMABUF_RENDERER", "1");
    }
    vectrabot_lib::run()
}
