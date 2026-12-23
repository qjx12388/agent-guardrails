#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::env;
#[cfg(unix)]
use std::path::Path;
use std::path::PathBuf;
use std::process::Command;
use tauri::menu::{Menu, MenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, WindowEvent};

#[derive(Debug, Serialize, Deserialize)]
struct CliInstallStatus {
    installed: bool,
    target_path: String,
    source_path: String,
    in_path: bool,
}

fn augmented_path() -> std::ffi::OsString {
    let mut parts: Vec<PathBuf> = Vec::new();
    #[cfg(unix)]
    {
        if let Some(home) = env::var_os("HOME").map(PathBuf::from) {
            for rel in [".local/bin", ".opencode/bin", ".kimi-code/bin", ".npm-global/bin"] {
                parts.push(home.join(rel));
            }
        }
        for sys in ["/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"] {
            parts.push(PathBuf::from(sys));
        }
    }
    #[cfg(windows)]
    {
        if let Some(local) = env::var_os("LOCALAPPDATA").map(PathBuf::from) {
            parts.push(local.join("AgentGuardrails").join("bin"));
        }
        if let Some(profile) = env::var_os("USERPROFILE").map(PathBuf::from) {
            parts.push(profile.join(".local").join("bin"));
        }
    }
    if let Some(cur) = env::var_os("PATH") {
        for seg in env::split_paths(&cur) {
            if !seg.as_os_str().is_empty() && !parts.contains(&seg) {
                parts.push(seg);
            }
        }
    }
    env::join_paths(&parts).unwrap_or_else(|_| env::var_os("PATH").unwrap_or_default())
}

fn resolve_aguard_bin() -> Result<PathBuf, String> {
    if let Ok(explicit) = env::var("AGUARD_BIN") {
        let p = PathBuf::from(explicit);
        if p.is_file() {
            return Ok(p);
        }
    }
    if let Ok(exe) = env::current_exe() {
        if let Some(dir) = exe.parent() {
            let sibling = dir.join(if cfg!(windows) { "aguard.exe" } else { "aguard" });
            if sibling.is_file() {
                return Ok(sibling);
            }
        }
    }
    for seg in env::split_paths(&augmented_path()) {
        let cand = seg.join(if cfg!(windows) { "aguard.exe" } else { "aguard" });
        if cand.is_file() {
            return Ok(cand);
        }
    }
    Err("Could not locate `aguard` CLI binary next to the app or on PATH.".to_string())
}

fn run_aguard_cmd(args: &[&str]) -> Result<std::process::Output, String> {
    let bin = resolve_aguard_bin()?;
    let mut cmd = Command::new(bin);
    cmd.args(args)
        .env("PATH", augmented_path())
        .env("NO_PROXY", "127.0.0.1,localhost,::1")
        .env("no_proxy", "127.0.0.1,localhost,::1");
    cmd.output().map_err(|e| format!("failed to run aguard: {e}"))
}

fn run_aguard_json(args: &[&str]) -> Result<Value, String> {
    let out = run_aguard_cmd(args)?;
    let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
    let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
    if stdout.is_empty() {
        if !out.status.success() {
            return Err(if stderr.is_empty() {
                format!("aguard exited with {:?}", out.status.code())
            } else {
                stderr
            });
        }
        return Ok(serde_json::json!({ "ok": true }));
    }
    let parsed: Value = serde_json::from_str(&stdout).map_err(|e| {
        if !out.status.success() && !stderr.is_empty() {
            stderr.clone()
        } else {
            format!("invalid JSON from aguard: {e}")
        }
    })?;
    if !out.status.success() {
        return Err(if stderr.is_empty() {
            parsed.to_string()
        } else {
            stderr
        });
    }
    Ok(parsed)
}

#[tauri::command]
async fn harness_detect(port: Option<u16>) -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let p = port.unwrap_or(18080).to_string();
        run_aguard_json(&["harness", "detect", "--port", &p, "--json"])
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn harness_configure(
    ids: Vec<String>,
    all_detected: bool,
    dry_run: bool,
    uninstall: bool,
    port: Option<u16>,
) -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let p = port.unwrap_or(18080).to_string();
        let mut args: Vec<String> = vec![
            "harness".into(),
            "configure".into(),
            "--port".into(),
            p,
            "--json".into(),
        ];
        if all_detected {
            args.push("--all-detected".into());
        }
        if dry_run {
            args.push("--dry-run".into());
        }
        if uninstall {
            args.push("--uninstall".into());
        }
        for id in ids {
            args.push(id);
        }
        let refs: Vec<&str> = args.iter().map(|s| s.as_str()).collect();
        run_aguard_json(&refs)
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
fn get_proxy_status() -> Result<Value, String> {
    let out = run_aguard_cmd(&["proxy", "status", "--json"])?;
    let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
    if let Ok(v) = serde_json::from_str::<Value>(&stdout) {
        return Ok(v);
    }
    Ok(serde_json::json!({ "running": false, "port": 18080 }))
}

#[tauri::command]
async fn proxy_start(
    port: Option<u16>,
    max_session: Option<String>,
    max_day: Option<String>,
) -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let bin = resolve_aguard_bin()?;
        let p = port.unwrap_or(18080).to_string();
        let mut cmd = Command::new(bin);
        cmd.arg("proxy")
            .arg("start")
            .arg("--port")
            .arg(&p)
            .env("PATH", augmented_path())
            .env("NO_PROXY", "127.0.0.1,localhost,::1")
            .env("no_proxy", "127.0.0.1,localhost,::1");
        if let Some(ms) = max_session.filter(|s| !s.trim().is_empty()) {
            cmd.arg("--max-session-usd").arg(ms);
        }
        if let Some(md) = max_day.filter(|s| !s.trim().is_empty()) {
            cmd.arg("--max-day-usd").arg(md);
        }
        let out = cmd
            .output()
            .map_err(|e| format!("failed to start proxy: {e}"))?;
        if !out.status.success() {
            let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
            let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
            return Err(if !stderr.is_empty() {
                stderr
            } else if !stdout.is_empty() {
                stdout
            } else {
                format!("aguard proxy start exited with {:?}", out.status.code())
            });
        }
        get_proxy_status()
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
fn proxy_stop() -> Result<Value, String> {
    let out = run_aguard_cmd(&["proxy", "stop"])?;
    if !out.status.success() {
        let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
        if !stderr.is_empty() {
            return Err(stderr);
        }
    }
    get_proxy_status()
}

#[tauri::command]
fn get_spend(since: Option<String>) -> Result<Value, String> {
    if let Some(s) = since.filter(|v| !v.trim().is_empty()) {
        run_aguard_json(&["spend", "--since", &s, "--json"])
    } else {
        run_aguard_json(&["spend", "--today", "--json"])
    }
}

#[tauri::command]
fn get_history(limit: Option<u32>, repo: Option<String>) -> Result<Value, String> {
    let lim = limit.unwrap_or(25).to_string();
    let mut args: Vec<String> = vec!["history".into(), "--limit".into(), lim, "--json".into()];
    if let Some(r) = repo.filter(|v| !v.trim().is_empty()) {
        args.push("--repo".into());
        args.push(r);
    } else {
        args.push("--all".into());
    }
    let refs: Vec<&str> = args.iter().map(|s| s.as_str()).collect();
    run_aguard_json(&refs)
}

#[tauri::command]
async fn get_snapshot_diff(snapshot_id: String, repo: Option<String>) -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let mut args: Vec<String> = vec!["diff".into(), "--json".into()];
        if let Some(r) = repo.filter(|v| !v.trim().is_empty()) {
            args.push("--repo".into());
            args.push(r);
        }
        args.push(snapshot_id);
        let refs: Vec<&str> = args.iter().map(|s| s.as_str()).collect();
        run_aguard_json(&refs)
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn run_undo(snapshot_id: String, dry_run: bool, repo: Option<String>) -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let mut args: Vec<String> = vec!["undo".into(), "--yes".into()];
        if dry_run {
            args.push("--dry-run".into());
        }
        if let Some(r) = repo.filter(|v| !v.trim().is_empty()) {
            args.push("--repo".into());
            args.push(r);
        }
        args.push(snapshot_id);
        let refs: Vec<&str> = args.iter().map(|s| s.as_str()).collect();
        let out = run_aguard_cmd(&refs)?;
        let stdout = String::from_utf8_lossy(&out.stdout).to_string();
        let stderr = String::from_utf8_lossy(&out.stderr).to_string();
        if !out.status.success() {
            return Err(format!("{stderr}{stdout}").trim().to_string());
        }
        Ok(serde_json::json!({ "ok": true, "output": stdout, "dry_run": dry_run }))
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn run_doctor() -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(|| {
        let out = run_aguard_cmd(&["doctor", "--json"])?;
        let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
        serde_json::from_str(&stdout).map_err(|e| format!("doctor JSON error: {e}"))
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
fn get_policy() -> Result<Value, String> {
    run_aguard_json(&["policy", "show", "--json"])
}

#[tauri::command]
fn get_logs(errors_only: bool) -> Result<Value, String> {
    let mut args = vec!["logs", "--json"];
    if errors_only {
        args.push("--errors-only");
    }
    let out = run_aguard_cmd(&args)?;
    let stdout = String::from_utf8_lossy(&out.stdout);
    let mut rows: Vec<Value> = Vec::new();
    for line in stdout.lines().rev().take(40) {
        if let Ok(v) = serde_json::from_str::<Value>(line) {
            rows.push(v);
        }
    }
    Ok(Value::Array(rows))
}

#[cfg(unix)]
fn preferred_cli_target() -> PathBuf {
    let usr_local = Path::new("/usr/local/bin");
    if usr_local.is_dir() && std::fs::metadata(usr_local).map(|m| !m.permissions().readonly()).unwrap_or(false) {
        let test_path = usr_local.join(".aguard-write-check");
        if std::fs::write(&test_path, b"").is_ok() {
            let _ = std::fs::remove_file(&test_path);
            return usr_local.join("aguard");
        }
    }
    let home = env::var_os("HOME").map(PathBuf::from).unwrap_or_else(|| PathBuf::from("."));
    home.join(".local").join("bin").join("aguard")
}

#[cfg(windows)]
fn preferred_cli_target() -> PathBuf {
    if let Some(local) = env::var_os("LOCALAPPDATA").map(PathBuf::from) {
        return local.join("AgentGuardrails").join("bin").join("aguard.exe");
    }
    let home = env::var_os("USERPROFILE")
        .or_else(|| env::var_os("HOME"))
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("."));
    home.join(".local").join("bin").join("aguard.exe")
}

#[tauri::command]
fn get_cli_install_status() -> Result<CliInstallStatus, String> {
    let src = resolve_aguard_bin()?;
    let target = preferred_cli_target();
    #[cfg(unix)]
    let chosen = {
        let alt = PathBuf::from("/usr/local/bin/aguard");
        if alt.exists() { alt } else { target }
    };
    #[cfg(windows)]
    let chosen = target;
    let path_env = env::var_os("PATH").unwrap_or_default();
    let in_path = chosen
        .parent()
        .map(|dir| env::split_paths(&path_env).any(|p| p == dir))
        .unwrap_or(false);
    Ok(CliInstallStatus {
        installed: chosen.exists(),
        target_path: chosen.to_string_lossy().to_string(),
        source_path: src.to_string_lossy().to_string(),
        in_path,
    })
}

#[tauri::command]
fn install_cli_symlink() -> Result<CliInstallStatus, String> {
    let src = resolve_aguard_bin()?;
    let target = preferred_cli_target();
    if let Some(parent) = target.parent() {
        std::fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    if target.exists() || target.symlink_metadata().is_ok() {
        std::fs::remove_file(&target).map_err(|e| e.to_string())?;
    }
    #[cfg(unix)]
    std::os::unix::fs::symlink(&src, &target).map_err(|e| e.to_string())?;
    #[cfg(windows)]
    std::fs::copy(&src, &target).map_err(|e| e.to_string())?;
    get_cli_install_status()
}

fn show_main(app: &AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.show();
        let _ = win.set_focus();
    }
}

fn main() {
    tauri::Builder::default()
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .setup(|app| {
            let open_item = MenuItem::with_id(app, "open", "Open AgentGuardrails", true, None::<&str>)?;
            let stop_item = MenuItem::with_id(app, "stop_proxy", "Stop Proxy", true, None::<&str>)?;
            let quit_item = MenuItem::with_id(app, "quit", "Quit", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&open_item, &stop_item, &quit_item])?;

            let mut builder = TrayIconBuilder::new()
                .menu(&menu)
                .tooltip("AgentGuardrails — Local Spend Firewall & CoW /undo")
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "open" => show_main(app),
                    "stop_proxy" => {
                        let _ = proxy_stop();
                    }
                    "quit" => app.exit(0),
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click {
                        button: MouseButton::Left,
                        button_state: MouseButtonState::Up,
                        ..
                    } = event
                    {
                        show_main(tray.app_handle());
                    }
                });

            if let Ok(icon) = tauri::image::Image::from_bytes(include_bytes!("../icons/tray-icon.png")) {
                builder = builder.icon(icon);
            } else if let Some(icon) = app.default_window_icon() {
                builder = builder.icon(icon.clone());
            }
            let _ = builder.build(app)?;
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            harness_detect,
            harness_configure,
            get_proxy_status,
            proxy_start,
            proxy_stop,
            get_spend,
            get_history,
            get_snapshot_diff,
            run_undo,
            run_doctor,
            get_policy,
            get_logs,
            get_cli_install_status,
            install_cli_symlink,
        ])
        .run(tauri::generate_context!())
        .expect("error while running AgentGuardrails Desktop");
}
