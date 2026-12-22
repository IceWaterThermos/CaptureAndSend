# Changelog

All notable changes to **CaptureAgent** will be documented in this file.

## [1.2.0] - 2026-12-22

The release download is Windows only. Build the macOS app with `build/macos/build.sh`.

### Added
- macOS: drawing tools on capture windows — numbered rectangles, ellipses and arrows, five colors, three stroke widths, undo/redo, undoable **Clear all**, `Shift` constraints and the **⋮** menu on narrow windows, with the same keys as on Windows (`⌘Z`, `⇧⌘Z` / `⌘Y`). Copies and saved captures include the marks, and the last color and stroke width are remembered.
- macOS: region video clips. A **Screenshot / Video** bar at the top of the selection overlay (`S` / `V`) and **Record Region Video (15s)** in the menu record a region for up to 15 seconds as an H.264 MP4, with a red frame around the region and a bar with a **Stop** button. The clip opens as a card (pin, play, close) and is saved in the same refresh folder as the captures.
- macOS: **Open at Login** in the menu bar menu. If macOS needs your approval first, the menu says so and opens System Settings.

### Changed
- Long arrows on large captures are drawn much faster, so dragging one stays smooth. The drawn pixels are unchanged.
- macOS: capture windows are now set to appear on the screen of a full-screen app when you capture over it.
- AI Chat: the lines CaptureAgent adds to a sent message are now in English like the rest of the app, e.g. `[Attachment order] image 1 = #1 (marks 1-2), video 1 = #2 (6.4s)`.

### Fixed
- AI Chat: Antigravity's message box is now recognized when you pick it, so the dot turns green and the focus is checked before pasting. It used to stay amber (**spot only**). Pick the input box once more after updating.
- AI Chat: an input box is still found when the app changes its placeholder text, as Codex does. Pasting used to stop with a focus error until you picked the box again.

## [1.1.1] - 2026-12-22

### Changed
- **Pin all / Unpin all** in the AI Chat caption bar now includes the AI Chat window itself along with all open capture windows and video clip cards, keeping AI Chat in front when pinning all and toggling all windows together (works even with no open captures).
- Unified remaining `MultiCaptureScreenShot` branding across the repository banner (`assets/banner.svg`), CI/release artifacts (`CaptureAgent.exe`, `CaptureAgent-windows-amd64.exe`), documentation (`CONTRIBUTING.md`, `CHANGELOG.md`, `docs/decisions.md`), and Win32 window classes (`CaptureAgentOverlayClass`, `CaptureAgentViewerClass`) to **CaptureAgent**.

## [1.1.0] - 2026-12-22

### Added
- macOS preview (stage 1, macOS 14 or later): a menu bar app with `⌘⇧A` region capture on one display, floating capture windows (pin, copy, reset (`↻1`), aspect-ratio resize) and the same refresh-folder saving under `~/Pictures/CaptureAgent`. `build/macos/build.sh` builds `dist/CaptureAgent.app`; the release download is Windows only.
- Captures and clips are saved automatically, one folder per refresh (app start or **Reset numbering**) under `Pictures\CaptureAgent`, as `01.png`, `02.mp4`, … Screenshots include their annotations and are rewritten after each change. Folders are deleted at start and on reset 7 days after their last use (last save or end of the refresh; only CaptureAgent's own files). New tray item **Open Captures Folder**. The folder and the number of days (`0` = never delete) can be changed in `%LOCALAPPDATA%\CaptureAgent\storage_config.json`, opened with the new tray item **Open Settings File** (changes apply after a restart).
- AI Chat target menu listing open Antigravity / Claude / Codex windows by title, a click-to-pick input box for each app, and an attachment-order line in the pasted message.
- Green / amber / red dot on the AI Chat target button (and in the target menu) showing whether the app's input box is set (amber: only the spot is saved and the focus can't be checked).
- AI Chat re-finds the picked input box through Windows UI Automation when the app's layout changes, and pastes only after that box has the keyboard focus. Picking a terminal inside the app is refused, and pasting stops if a click puts the focus in a terminal.
- **Unpin all**: when every capture window and clip card is pinned, the AI Chat **Pin all** button turns blue and unpins them all.
- AI Chat caption buttons **Close all captures** and **Reset numbering**.
- AI Chat caption buttons **Capture** (starts a region selection) and **Pin all** (pins every open screenshot window and video clip card on top and brings them forward).
- Pushpin button on video clip cards to keep a clip on top, and tooltips on the clip card buttons.
- Capture windows, video clip cards and the AI Chat window are left out of the frozen screenshot and of recordings. They stay visible on screen.
- A red frame outlines the region while it is being recorded. It is left out of the clip and clicks pass through it; on the edge of the screen that side is drawn just inside the region.
- **Screenshot / Video** bar at the top of the selection overlay, so `Win + Shift + A` can also start a region recording.
- Neon-green crosshair cursor in the selection overlay, visible on white and dark screens.
- Narrow capture windows fold the colors and stroke widths (and the drawing tools when the caption bar has no room) into a vertical **⋮** menu.
- New capture windows keep the last chosen pen color and stroke width (also across restarts).
- Undo/redo for **Clear all**; copy failure indicator.
- The executable has the app icon (16–256 px), generated from the tray icon design with `go generate`.
- Starting a second instance shows a notification from the running one.
- AI Chat restores the clipboard text about 3 seconds after sending (skipped if something else was copied) and keeps pasted content out of Windows clipboard history.

### Changed
- AI Chat sends only by pasting into the desktop app; the focus is checked before every paste and before Enter. A conversation change needs a second Send only if it happened after the target button was last drawn; the button now follows the chat window's title while the composer is open.
- AI Chat no longer pastes without clicking the app's input box first. Without a saved input box, Send asks you to click it once and then sends.
- New pushpin icon (tilted outline when off, upright filled when pinned) on capture windows, clip cards and AI Chat, and a speech-bubble icon for the AI Chat button.
- Korean (and other IME) text being composed in the AI Chat editor is underlined instead of highlighted. `Ctrl + Z` removes a run of IME-typed text at once.
- **Reset numbering** (capture window, tray, AI Chat) now closes all captures and clips before the next capture becomes `#1`.
- Video clips are recorded to a temporary file and moved into the refresh folder when finished; closing a clip card no longer deletes the clip. Unfinished temporary recordings of this version are removed at start, and quitting cancels a running recording. Clips named by earlier versions are not deleted.
- Product name shown in the tray and the startup entry is now **CaptureAgent**.
- Small captures open enlarged until the longer side is 330 px; narrow captures keep empty space at the sides. Capture windows can now shrink to 172 px wide (was 332 px).
- **Record Region Video** in the tray opens the selection overlay in Video mode.
- In Video mode, a selection smaller than 16 × 16 px is cancelled instead of showing a recording error.
- The drawing cursor over a capture is the same neon-green crosshair as the selection overlay.
- The Screenshot / Video bar and the crosshair cursor follow the scaling of the monitor they are on.
- Capture windows have a thicker bezel on all four sides (the top one is the caption bar's accent line): 2 px at 100% scaling (about 0.5 mm), scaled with the monitor (was 1 px).

### Removed
- AI Chat CLI mode, working-folder picker and session ID field.

### Fixed
- AI Chat: sending to a chat window whose message box was moved off the screen stopped with "Stopped before Enter" (the click landed on the screen edge, such as the taskbar). The window is now moved into view while sending and put back afterwards.
- AI Chat: the editor lost the keyboard focus after sending (and after a failed send). A pinned composer now comes back to the front with the focus in the editor, and so does the composer after a failed send.
- AI Chat: typing Korean (and other IME) text no longer redraws the whole editor on every keystroke, which made it flicker.
- AI Chat could paste into another pane of the chat app (for example the Claude app's terminal) and press Enter there, when that pane had the focus last.
- GDI objects leaked by every capture overlay.
- Notes written under a template line moved to the end of the AI Chat editor.
- Pastes could go to a browser tab whose title matched the app name.
- Video timeline used frame counts instead of elapsed time.
- `--console` logging wrote nothing to the log file in GUI builds.
- Notes on a capture were lost when marks were drawn, removed or undone on it.
- Minimized chat windows were missing from the AI Chat target menu.
- Tall, narrow captures (for example 40 × 300) opened as tall as the screen, and dragging their side edge made the window jump in size.
- Double-clicking the caption bar of an enlarged capture moved the window each time.

## [1.0.0] - 2026-12-16

### Added
- Global `Win + Shift + A` region capture hotkey with `RegisterHotKey` + automatic `WH_KEYBOARD_LL` hook fallback when Windows Shell reserves the chord.
- Full virtual-screen multi-monitor capture with Per-Monitor V2 DPI awareness and flicker-free dimmed crosshair drag overlay.
- Independent floating capture viewer windows supporting multiple simultaneous captures without saving files to disk.
- Custom anti-aliased slim caption bar with live dimensions / zoom `%`, one-click **Always-on-Top Pin** toggle, double-click reset to 100% size, and close button.
- Smooth aspect-ratio-preserving edge/corner resizing with high-quality `HALFTONE` scaling and Windows 11 DWM rounded corners & drop shadow.
- Native Windows system tray icon with menu controls (`Capture Region`, `Close All Captures`, `Launch on Windows Startup`, `Quit`) and single-instance mutex protection.
- Automated GitHub Actions CI and tag-triggered Windows release workflows.

### Fixed
- Measured overlay hint banner and selection size badge text dynamically via `DrawTextW(..., DT_CALCRECT)` and monitor DPI scaling so text never clips on any display scaling.
