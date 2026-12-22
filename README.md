<div align="center">
  <img src="assets/banner.svg" alt="CaptureAgent Banner" width="100%" />

  <br /><br />

  <p>
    <a href="https://github.com/IceWaterThermos/CaptureAndSend/actions/workflows/ci.yml">
      <img src="https://github.com/IceWaterThermos/CaptureAndSend/actions/workflows/ci.yml/badge.svg" alt="CI Status" />
    </a>
    <a href="https://github.com/IceWaterThermos/CaptureAndSend/releases">
      <img src="https://img.shields.io/github/v/release/IceWaterThermos/CaptureAndSend?include_prereleases&style=flat&color=38BDF8" alt="Latest Release" />
    </a>
    <img src="https://img.shields.io/badge/platform-Windows%2010%20%2F%2011-0078D6?logo=windows&logoColor=white" alt="Windows 10/11" />
    <img src="https://img.shields.io/badge/macOS-14%2B%20(preview)-111827?logo=apple&logoColor=white" alt="macOS 14+ (preview)" />
    <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+" />
    <img src="https://img.shields.io/badge/dependencies-zero-22C55E" alt="Zero Dependencies" />
    <a href="LICENSE">
      <img src="https://img.shields.io/badge/license-Apache%202.0-blue" alt="Apache 2.0 License" />
    </a>
  </p>

  <p>
    <strong>Press <code>Win + Shift + A</code> (<code>⌘⇧A</code> on macOS). Capture. Annotate. Send.</strong><br />
    <strong>CaptureAgent</strong> is a lightweight, zero-dependency tray utility for capturing multiple screen regions and 15-second video clips into independent floating windows — with <strong>always-on-top pinning</strong>, <strong>numbered annotations</strong>, <strong>automatic refresh folders</strong>, and one-click pasting straight into <strong>Antigravity, Claude, and Codex</strong> desktop chats.
  </p>

  <p>
    <a href="#see-it-in-action">Demo</a> •
    <a href="#why-captureagent">Why?</a> •
    <a href="#features">Features</a> •
    <a href="#quick-start">Quick Start</a> •
    <a href="#controls">Controls</a> •
    <a href="#capture-folders">Capture Folders</a> •
    <a href="#ai-chat">AI Chat</a> •
    <a href="#architecture">Architecture</a> •
    <a href="#building-from-source">Build</a> •
    <a href="#macos-preview">macOS</a>
  </p>
</div>

---

## See It in Action

<p align="center">
  <img src="assets/demo-workflow.gif" alt="CaptureAgent workflow: Win+Shift+A region select, numbered annotations, multi-capture pinning, and one-click paste to Claude" width="100%" />
</p>

<p align="center">
  <sub>
    <strong>1.</strong> Press <code>Win + Shift + A</code> &amp; drag a region &nbsp;→&nbsp;
    <strong>2.</strong> Draw numbered callouts &amp; pin <code>#1</code> &nbsp;→&nbsp;
    <strong>3.</strong> Capture <code>#2</code> side-by-side &nbsp;→&nbsp;
    <strong>4.</strong> Press <code>Ctrl + Enter</code> in AI Chat to paste all captures &amp; notes straight into Claude, Antigravity, or Codex.
  </sub>
</p>

| 1. Region Select Overlay (`Win + Shift + A`) | 2. Floating Viewers & Numbered Callouts |
| :---: | :---: |
| <img src="assets/shot-overlay.png" alt="Dimmed selection overlay with Screenshot/Video mode bar, size badge, and neon-green crosshair" width="100%" /> | <img src="assets/shot-annotate.png" alt="Two pinned floating capture windows side-by-side with numbered rectangle, arrow, and ellipse annotations" width="100%" /> |
| Dimmed freeze overlay with top **Screenshot / Video** bar, neon-green crosshair, bright cutout, and live `W × H` badge. | Multiple independent pinned windows with sky-blue bezels, numbered marks (`#1 - 1`, `#1 - 2`, `#2 - 1`), and color/stroke toolbar. |

---

## Why CaptureAgent?

Built-in tools like Windows `Win + Shift + S` are great for a single screenshot — but when you need to **compare several regions side-by-side, mark numbered callouts, record a short bug clip, and send all of them with notes to an AI coding chat**, switching windows, saving files, and pasting one by one breaks flow.

| Workflow | Built-in `Win + Shift + S` | **CaptureAgent (`Win + Shift + A` / `⌘⇧A`)** |
| :--- | :--- | :--- |
| **Multiple side-by-side references** | Overwrites clipboard or forces saving/opening editor | Spawns an independent floating window per capture immediately |
| **Keep reference above active app** | Manual window management | One-click **Always-on-Top** pin/unpin (plus **Pin all / Unpin all**) |
| **Resize cleanly to compare** | Heavy editor chrome | Minimal slim caption bar + smooth **aspect-ratio-locked resize** |
| **Annotate & reference callouts** | Unnumbered drawings | Numbered rectangles, ellipses, and arrows (`#1 - 1`, `#1 - 2`, …) synced to AI Chat |
| **Record short UI bugs** | Separate recording flow | Instant 15-second H.264 MP4 region clip from the same overlay (`S` / `V`) |
| **Send to AI desktop chats** | Copy, switch apps, paste, explain manually | One-click paste + Enter into **Antigravity, Claude, or Codex** with attachment order |
| **Automatic history** | Manual save dialogs | Auto-saved per refresh in `Pictures\CaptureAgent` with configurable auto-cleanup |
| **Footprint** | UWP/WinUI app + background services | Single **~3.9 MB** native `.exe` (Windows) / native `.app` (macOS preview), zero external dependencies |

---

## Features

| Capability | Details |
| :--- | :--- |
| **Instant Region Capture (`Win + Shift + A`)** | Freezes all connected monitors into a crisp Snipping-Tool-style dimmed overlay with a neon-green crosshair cursor (visible on white and dark screens), bright selection cutout, and auto-sized `W × H` badge. A **Screenshot / Video** bar at the top of the screen chooses what the drag does. Open capture windows, clips and the AI Chat window stay on screen but are left out of the frozen image and of recordings. |
| **Multi-Monitor & High-DPI Native** | Per-Monitor V2 DPI awareness captures exact physical pixels across mixed-scaling monitors (including negative virtual coordinates) with zero blur or offset. The Screenshot / Video bar and the crosshair cursor match the scaling of the monitor they are on. |
| **Reliable Global Hotkey** | Uses `RegisterHotKey` first and automatically falls back to a zero-overhead `WH_KEYBOARD_LL` hook when Windows Shell already reserves `Win + Shift + A`. |
| **Independent Floating Viewers** | Open as many simultaneous captures (`Capture #1`, `Capture #2`, …) as you need. No save dialog: every capture is kept automatically in its [refresh folder](#capture-folders). Each window has a thin bezel (2 px at 100% scaling, about 0.5 mm) on all four sides, the top one being the caption bar's accent line, so light captures stand out from the desktop; it turns blue while the window is pinned. |
| **Minimal Custom Caption Bar** | Sleek dark title bar with capture ID & dimensions (or live zoom `%`), an anti-aliased **Pushpin** toggle button, and a **Close (`×`)** button. |
| **Aspect-Ratio-Locked Resize** | Drag any of the 4 edges or 4 corners to resize smoothly with `HALFTONE` scaling and zero image distortion. Double-click the caption bar to snap back to the opening size. Small captures open enlarged until the longer side is 330 px; tall, narrow captures keep empty space at the sides instead of growing to fill the window width. When a window has empty space at the sides, dragging the left or right edge changes only that space; drag a corner or the top or bottom edge to resize the image. |
| **Compact Narrow Windows** | Windows can shrink to 172 px wide. When the toolbar does not fit, the colors and stroke widths fold into a vertical **⋮** menu, which also holds the drawing tools when the caption bar has no room for them. |
| **Numbered Annotations** | Draw rectangles, ellipses and arrows with numbered badges (`#N - K` = mark K on capture #N). The last chosen color and stroke width carry over to new captures and restarts. Undo/redo, undoable **Clear all**, and copy to clipboard. |
| **Region Video Clips** | Record a selected region for up to 15 seconds as an H.264 MP4. While recording, a red frame outlines the region. The frame is left out of the clip and clicks pass through it; where the region touches the edge of the screen, that side of the frame is drawn just inside the region. A finished clip is moved into its [refresh folder](#capture-folders) and stays there after you close its card. Clip cards can be pinned on top like capture windows. |
| **AI Chat Paste** | Paste the open captures, clips and your notes straight into a chosen **Antigravity, Claude or Codex** desktop chat and press Enter for you — see [AI Chat](#ai-chat). |
| **Numbering Reset** | **Reset numbering** closes every capture and clip and makes the next capture `#1` in a new folder, so numbers never repeat while an older capture is still open. |
| **Capture Folders** | Captures (with their annotations) and clips are saved as `01.png`, `02.mp4`, … in one folder per refresh under `Pictures\CaptureAgent`. A folder is removed 7 days after its refresh was last used — see [Capture Folders](#capture-folders). |
| **Native Windows Tray App** | Pure Go + direct Win32 syscalls (`user32.dll`, `gdi32.dll`, `dwmapi.dll`, `shell32.dll`, `advapi32.dll`). Single-instance lock and optional **Launch on Windows Startup** toggle. |

---

## Quick Start

### Windows
1. **Download the `.exe` or build `CaptureAgent.exe`** (see [Releases](https://github.com/IceWaterThermos/CaptureAndSend/releases) or [Building from Source](#building-from-source)).
2. **Double-click the `.exe`** — no installer required. A small blue viewfinder icon appears in your Windows system tray.
3. **Press `Win + Shift + A`** anywhere to enter capture mode.
4. **Drag to select a region** (press `Esc` or right-click to cancel). To record a 15-second clip instead, click **Video** in the top bar (or press `V`) first.
5. **Annotate, pin, or compare** — your capture opens right over the selected region with rectangle/ellipse/arrow callouts (`R` / `O` / `A`), always-on-top pinning, and aspect-ratio resize. Press `Win + Shift + A` again anytime to add more captures.
6. **Send to AI Chat (optional)** — click the **AI** button on any capture window (or **Open AI Agent Chat** in the tray) to write notes for `#1 - 1`, `#2`, etc. and paste everything straight into **Antigravity, Claude, or Codex**.

> **Tip:** Click the system tray icon and check **Launch on Windows Startup** so `Win + Shift + A` is always ready after sign-in. On macOS 14+, use **Open at Login** in the menu bar menu — see [macOS (Preview)](#macos-preview) (`⌘⇧A`).

---

## Controls

### During Region Selection (`Win + Shift + A`)
| Action | Effect |
| :--- | :--- |
| **Left-click & drag** | Select region and spawn a floating capture window (Screenshot) or start recording it (Video) |
| **Click Screenshot / Video in the top bar, or press `S` / `V`** | Choose what the drag does. Video is dimmed while another recording is running; pointing at it shows why |
| **`Esc`, Right-click or `×` in the top bar** | Cancel capture |

### On Any Floating Capture Window
| Action | Effect |
| :--- | :--- |
| **Drag caption bar** | Move the capture window |
| **Click Pushpin button** | Toggle **Always-on-Top** (upright filled pin on blue = pinned, tilted outline pin = normal stacking) |
| **Drag any edge or corner** | Resize smoothly while preserving exact image aspect ratio |
| **Double-click caption bar** | Reset window to its opening size (1:1 pixels, or enlarged for small captures) |
| **Click `⋮` (narrow windows)** | Open the vertical menu of colors, stroke widths and, if hidden, drawing tools. It stays open for several picks; click elsewhere or press `Esc` to close it |
| **`R` / `1`, `O` / `E` / `2`, `A` / `3`** | Rectangle / ellipse / arrow tool (over the image the pointer becomes the same neon-green crosshair as the selection overlay) |
| **Hold `Shift` while dragging a shape** | Constrain rectangle/ellipse to 1:1 (square/circle) or snap arrow to 45° angles |
| **`Esc`** | Close the `⋮` menu, cancel the current drag, or deselect the active drawing tool |
| **`Ctrl + Z` / `Ctrl + Y` (or `Ctrl + Shift + Z`)** | Undo / redo (also undoes **Clear all**) |
| **`Ctrl + C`** | Copy the annotated capture to the clipboard |
| **Click the reset (`↻1`) button** | Close all captures and clips and restart numbering at `#1` in a new folder |
| **Click the AI button** (speech bubble with a sparkle) | Open the [AI Chat](#ai-chat) composer |
| **Click `×` or `Alt + F4`** | Close this capture window |

### On a Video Clip Card
| Action | Effect |
| :--- | :--- |
| **Click Pushpin button** | Toggle **Always-on-Top** (upright filled pin on blue = pinned, tilted outline pin = normal stacking) |
| **Click `▶` or double-click the card** | Play the clip in the default video player |
| **Click `×`** | Close the card. The clip file stays in its refresh folder (if it couldn't be saved there, the temporary file is deleted) |

### System Tray Menu
- **Capture Region (`Win + Shift + A`)** — Start a new capture directly from the tray.
- **Record Region Video (15s)** / **Stop Video Recording** — Open the selection overlay in Video mode and record a region clip (stop it with the stop button or let it end after 15 seconds), or stop the running recording.
- **Open AI Agent Chat** — Open the AI Chat composer.
- **Open Captures Folder** — Open the current refresh folder in File Explorer (or `Pictures\CaptureAgent` before the first capture of a refresh).
- **Open Settings File** — Open `storage_config.json` ([Folder Settings](#folder-settings)) in the app that opens `.json` files, or Notepad if there is none. Restart CaptureAgent after saving it to apply the changes.
- **Close All Captures** — Close every capture window and clip (a running recording is cancelled).
- **Reset Numbering (Close All, Next #1)** — Close everything and make the next capture `#1` in a new folder.
- **Launch on Windows Startup** — Register/unregister in `HKCU\...\Run`.
- **Quit** — Cancel a running recording, close all captures and clips, release the global hotkey, and exit cleanly.

---

## Capture Folders

Every capture and clip is saved on its own; there is nothing to click.

- **One folder per refresh.** A refresh starts when CaptureAgent starts and each time you **Reset numbering**. Its folder is created at its first capture and named after that moment, for example `Pictures\CaptureAgent\20261218_141530`. **Close all** keeps the same folder and numbering.
- **File names follow the capture numbers**: `01.png`, `02.mp4`, `03.png`, … — the same `#N` used in the [AI Chat](#ai-chat) message.
- **Screenshots** are written as soon as they open and rewritten shortly after each annotation change, so the file matches what you see (including numbered badges). Closing a window keeps its file. If another program (an image viewer or File Explorer's preview) is holding the file, CaptureAgent tries again a few times.
- If you delete the current refresh folder, the next capture of that refresh creates it again.
- **Clips** are recorded to a temporary file in `%LOCALAPPDATA%\CaptureAgent\recordings` and moved into the refresh folder when the recording finishes. A cancelled recording leaves no file.
- **Cleanup:** when CaptureAgent starts and on every reset, refresh folders are deleted 7 days (changeable, see below) after their last use — the last save, or the end of the refresh (reset or quit), whichever is later. The current refresh is never deleted. Only CaptureAgent's own files (`01.png`, `02.mp4`, …) are removed; a folder that also holds your own files keeps them. Folders with other names are never touched. Move a refresh folder elsewhere (or rename it) to keep it. Deleted files do not go to the Recycle Bin.
- If your Pictures folder is synced (for example by OneDrive), the captures are synced too.
- If a capture can't be saved (for example, the disk is full), CaptureAgent shows one notification and keeps working; the capture window itself is not affected.

### Folder Settings

The captures folder and how long refresh folders are kept are set in `%LOCALAPPDATA%\CaptureAgent\storage_config.json`. Open it with **Open Settings File** in the tray menu. CaptureAgent creates the file with the default values the first time it starts (and again at the next start, or from the tray item, if the file was deleted):

```json
{
  "folder": "",
  "retention_days": 7
}
```

| Setting | Type | Default | Meaning |
| :--- | :--- | :--- | :--- |
| `folder` | text | empty | Full path of the folder that holds the refresh folders, for example `"D:\\Captures"` or `"D:/Captures"` (in JSON, write `\` as `\\` or use `/`). `%USERPROFILE%`-style environment variables work. Empty or missing means `CaptureAgent` inside your Pictures folder, wherever Windows keeps it (it follows if you move Pictures, for example to OneDrive). The folder is created at the first capture. A drive or share root such as `D:\` is not allowed. |
| `retention_days` | whole number, `0`–`3650` | `7` | Days a refresh folder is kept after its last use. `0` turns automatic deletion off. |

- Both settings are optional; no other keys are allowed. Changes apply the next time CaptureAgent starts: save the file, choose **Quit** in the tray menu, then start CaptureAgent again.
- Pick a folder that only CaptureAgent uses: cleanup deletes `01.png`-style files inside folders named like `20261218_141530`.
- Changing `folder` does not move or clean up the old folder; move its contents yourself if you want them in one place.
- If the file has a mistake (broken JSON, an unknown key such as a typo, a value out of range, a relative path, a drive root, characters a folder name can't use, an unknown environment variable, or a path that is a file), CaptureAgent shows a **Capture Settings Error** notification that names the problem. Until it is fixed, nothing is deleted automatically, and captures go to `folder` if that value is usable, otherwise to the default folder.

---

## AI Chat

<p align="center">
  <img src="assets/shot-aichat.png" alt="AI Chat composer showing auto-synced #1, #2, and #3 video notes, green-dot Claude target selector, and Send button" width="548" />
</p>

The AI Chat composer sends your open captures and notes to a desktop AI chat in one step, so you no longer copy each screenshot, switch apps, paste and explain by hand. It works with the **Antigravity**, **Claude** and **Codex** desktop apps.

1. **Choose the chat window.** Click the target button at the bottom left. The menu lists the open (including minimized) windows of each app by title; the Claude app puts the conversation name in the title. The one you pick is remembered, and the button shows it, e.g. `Claude · Fix login bug`. If several windows of the app are open and none has the saved title, the button shows `choose window`.
2. **Pick the input box (once per app).** Each app in the target menu has its own **Pick input box by clicking…** item; choose it and click that app's message box (right-click cancels). The dot on the target button (and next to each menu item) shows the state: **green** = input box set, **amber** = only the spot is saved (see below), **red** = not set. If it is red when you press Send, CaptureAgent first asks you to click the input box, remembers it and then sends. CaptureAgent also reads which text box you clicked (through Windows UI Automation), so it finds the same box again when the app's layout changes, and it pastes only after that box has the keyboard focus. If the text box can't be read, only the spot is saved: CaptureAgent clicks that spot but can't confirm the focus, so pick it again if the dot stays amber. Clicking a terminal inside the app is refused. Moving or resizing the chat window, or moving it to another monitor, needs no new pick. **Forget input box** in the same menu clears an app's saved input box.
3. **Write notes.** The editor lists one line per open capture: `#N` for a plain capture, `#N - K` for mark K on capture #N, and `#N (video X.Xs)` for a clip. Lines you leave empty are not sent; notes written on the lines below a template line stay attached to it.
4. **Send (`Ctrl + Enter` or the arrow button).** CaptureAgent brings the chat window to the front (it is not a background paste, so a game or other app loses the focus for a moment), clicks the input box and puts the mouse back, pastes each image in capture order, then the video files, then your message, and presses Enter. Anything already typed in the app's input box is sent together with it. The message starts with an attachment-order line such as `[Attachment order] image 1 = #1 (marks 1-2), image 2 = #3`, so the AI knows which pasted image is which capture.
   - If the composer is pinned on top (**Pin always on top**), it stays visible while sending and comes back to the front afterwards with the keyboard focus in the editor, so you can keep typing. Otherwise it hides while sending, and the chat app stays in front.
   - If you moved the chat window partly off the screen so that its message box is outside the screen, CaptureAgent moves the window into view just long enough to send, then puts it back. If a window pinned on top (such as the composer itself) covers the message box there, the chat window is moved once more so the box sits above that window. If sending stops after something was pasted, the window stays in view so you can check its input box.

Safety checks:
- Nothing is pasted until the input box is clicked: a desktop app sends keys to whatever had the focus inside it last (Claude's terminal pane, Antigravity's code editor), so pasting without the click could type into a terminal and press Enter there. If the saved spot is covered by another window (for example a pinned capture window), the input box does not take the focus, or the click puts the focus in a terminal, pasting stops before anything is typed.
- The foreground window is checked before every paste and before Enter. The input box focus is checked right after the click and again before Enter (green dot only). If another window takes focus, pasting stops **without pressing Enter**, and the composer comes back to the front with the error and the keyboard focus in the editor.
- A spot outside the screen is never clicked: moving the mouse there would stop it at the screen edge and click whatever is there, such as the taskbar.
- The target button follows the chat window's title while the composer is open, so after switching conversations in the Claude app the button shows the new one and Send pastes there. Only if the conversation changes after the button was last drawn does the first press just update the target; press Send again to paste there.
- Text that was on your clipboard is restored about 3 seconds after sending, unless you copied something else in the meantime. Images and text put on the clipboard for pasting are kept out of Windows clipboard history.
- If you edited the notes while sending, they are kept; otherwise the editor starts over from a fresh template.

The editor shows Korean (and other IME) text being composed with an underline, like other chat apps, instead of highlighting it. `Ctrl + Z` right after typing with an IME removes the whole run of typed text; pressing it again brings it back.

The caption bar also has **Capture** (starts `Win + Shift + A` selection), **Pin all** (pins every open screenshot window, video clip card, and the AI Chat window itself on top and brings them forward, with AI Chat in front; minimized captures are restored — when every window is already pinned the button turns blue and becomes **Unpin all**), **Close all captures** (screenshots and video clips, cancelling a running recording) and **Reset numbering** buttons. The chosen target is stored in `%LOCALAPPDATA%\CaptureAgent\aichat_config.json`. After upgrading from a build with the CLI mode, choose the chat window once more.

---

## Architecture

```mermaid
flowchart LR
    HK["Win + Shift + A / Cmd+Shift+A<br/>(Global Hotkey / Hook)"] --> OV["Dimmed Selection Overlay<br/>(Screenshot / Video Bar)"]
    OV -->|"Screenshot"| MGR["Floating Capture Viewers<br/>(#1, #2, ... · Pin · Annotate)"]
    OV -->|"Video (<=15s)"| REC["Region Recorder<br/>(Media Foundation / AVFoundation<br/>H.264 MP4)"]
    MGR --> STORE["Capture Store<br/>(Dated Refresh Folders)"]
    REC --> STORE
    MGR --> AI["AI Chat Composer<br/>(Windows · #N - K Notes)"]
    REC --> AI
    AI -->|"UI Automation + Verified Paste + Enter"| APPS["Antigravity / Claude / Codex<br/>Desktop Chat"]
```

### Engineering Highlights
- **Zero External Dependencies**: 100% Go standard library + direct Win32 DLL bindings — fast builds, auditable code, no Electron, no WebView2, no CGO. The macOS preview uses cgo with Apple's system frameworks only.
- **Zero-Flicker Double Buffering**: Both the fullscreen selection overlay and every floating capture window composite into 32-bit top-down DIB backbuffers before blitting to the screen DC.
- **Crisp Vector UI at Any DPI**: Caption bar pushpin and close icons are supersampled (4×4 AA) directly into the DIB buffer, paired with ClearType `Segoe UI` labels and native Windows 11 DWM rounded corners & drop shadow.
- **Clean Resource Lifecycle**: Every GDI `HDC`, `HBITMAP`, `HFONT`, `HPEN`, `HBRUSH`, and `HICON` is deterministically destroyed on window close.

---

## Building from Source

Requires **Go 1.26+** on Windows (no CGO or C compiler required).

```powershell
# Clone the repository
git clone https://github.com/IceWaterThermos/CaptureAndSend.git
cd CaptureAndSend

# Run static analysis and tests
go vet ./...
go test -count=1 -v ./...

# Build standalone Windows GUI executable (no console window)
go build -ldflags "-H=windowsgui -s -w" -o CaptureAgent.exe .
```

The executable's icon comes from `rsrc_windows_amd64.syso`, which `go build` links in automatically on Windows x64. It is drawn from the same design as the tray icon at 16–256 px. After changing the design in `internal/appicon`, regenerate it and `assets/CaptureAgent.ico` with `go generate` (no extra tools needed); a test fails if the committed files are out of date.

### Command-Line Flags

```powershell
# Mirror diagnostic logs to stderr in addition to the log file
.\CaptureAgent.exe --console
```

Diagnostic logs are stored at `%LOCALAPPDATA%\CaptureAgent\captureagent.log`.

---

## macOS (Preview)

The macOS version runs as a menu bar app on **macOS 14 Sonoma or later**. It has no Dock icon; everything starts from the menu bar icon or the hotkey.

- **`⌘⇧A`** (Command + Shift + A) or **Capture Region** in the menu bar menu freezes the screen. Drag a region on one display; `Esc` or a right-click cancels.
- To record a clip of up to 15 seconds instead, click **Video** in the bar at the top of the screen (or press `V`) before dragging, or choose **Record Region Video (15s)** in the menu. A red frame outlines the region while it records; to finish early, click **Stop** on the small bar next to it, press `Esc` after clicking the bar, or choose **Stop Video Recording** in the menu. The frame, the bar and CaptureAgent's other windows are left out of the clip.
- A finished clip is saved as `02.mp4` and so on in the same folder as the captures, and opens as a card. Drag the card's caption to move it, click `▶` or double-click the card to play it, and pin it on top like a capture window. Closing the card (`×`, or `Esc` / `⌘W` after clicking it) keeps the file. Clips have no sound and don't show the pointer. On a Retina display, a region with more pixels than about 4096 × 2304 (9.4 million) is recorded at half resolution.
- Each capture opens in its own floating window. Drag the caption bar to move it, drag an edge or corner to resize it (the aspect ratio is kept), and double-click the caption bar to go back to the starting size. The pin button keeps it on top, `⌘C` copies it, `⌘W` closes it, and the reset (`↻1`) button — **Reset Numbering** in the menu — closes every capture and starts a new folder.
- Every capture window has the same drawing tools as on Windows: numbered rectangles (`R` / `1`), ellipses (`O` / `E` / `2`) and arrows (`A` / `3`), five colors and three stroke widths. Hold `Shift` for squares, circles and 45° arrows; press `Esc` or right-click to cancel the current drag. `⌘Z` undoes, `⇧⌘Z` or `⌘Y` redoes, and the trash button clears every mark (`⌘Z` brings them back). Narrow windows fold the colors, stroke widths and tools into the **⋮** menu. Copies and saved captures include the marks, and new captures start with the last color and stroke width you picked.
- **Open at Login** in the menu bar menu starts CaptureAgent when you sign in. If macOS wants you to allow it first, the menu says so, and choosing the item opens the login items page of System Settings. Move the app to where you want to keep it (such as **Applications**) before turning this on.
- Captures and clips are saved like on Windows, as `~/Pictures/CaptureAgent/<YYYYMMDD_HHMMSS>/01.png`, `02.mp4`, … The settings file is `~/Library/Application Support/CaptureAgent/storage_config.json` with the same keys; `folder` also accepts `~/…` and `$NAME` (an app opened from Finder only gets variables such as `HOME` and `USER`, not the ones set in your shell profile). The top of a disk (such as `/Volumes/Backup`) and, on the startup disk, the folders right under it (such as `/Users`) can't be used; a folder inside another disk (such as `/Volumes/Backup/Captures`) is fine. When an old refresh folder is deleted, the `.DS_Store` and `._01.png`-style files that Finder leaves next to the captures go with it.
- While CaptureAgent runs, `⌘⇧A` is taken from other apps that use the same shortcut (such as **Go → Applications** in Finder).
- Not on macOS yet: AI Chat.

### Building and Testing on macOS

Requires **Go 1.26+** and Xcode 15 or later, or the Xcode command line tools 15 or later (`xcode-select --install`), on a Mac.

```bash
# Run unit tests
go vet ./...
go test -count=1 ./...

# Run macOS GUI tests in the logged-in user session (works over SSH too)
bash build/macos/guitest.sh

# Build dist/CaptureAgent.app (ad-hoc signed)
bash build/macos/build.sh

# Or sign it with your own signing identity
bash build/macos/build.sh --sign "Apple Development: Your Name (TEAMID)"

open dist/CaptureAgent.app
```

You can also mirror diagnostic logs to stderr by running `dist/CaptureAgent.app/Contents/MacOS/CaptureAgent --console`.

### Screen Recording Permission

The first capture or recording asks for permission to record the screen. Turn on **CaptureAgent** in **System Settings → Privacy & Security → Screen & System Audio Recording** (**Screen Recording** on macOS 14), then quit CaptureAgent from the menu bar icon and open it again.

An ad-hoc signed build gets a new signature every time it is rebuilt, so macOS may ask for the permission again after a rebuild. Signing every build with the same identity keeps it.

CaptureAgent reports problems, such as a missing permission or a capture that couldn't be saved, as notifications. macOS asks whether to allow them the first time there is one. If you turn them off, the messages only go to the log below.

Diagnostic logs are stored at `~/Library/Logs/CaptureAgent/captureagent.log`.

---

## Project Structure

```text
CaptureAndSend/
├── main.go                          # Windows app lifecycle, single-instance lock, controller wiring
├── main_test.go                     # Windows controller and capture-exclusion tests
├── main_darwin.go                   # macOS app lifecycle and wiring (menu bar app, capture, capture windows, recording)
├── main_darwin_test.go              # macOS quit-on-signal and single-instance tests
├── main_gui_darwin_test.go          # macOS GUI tests for the whole app flow (build tag guitest)
├── messages.go                      # Tooltip and settings-error notification text shared by both platforms
├── messages_test.go                 # Tests for the shared text
├── logging.go                       # Log file setup shared by both platforms
├── rsrc_windows_amd64.syso          # Executable icon resource (generated by go generate)
├── assets/
│   ├── banner.svg                   # Repository hero banner
│   ├── demo-workflow.gif            # End-to-end capture, annotate & AI Chat workflow demo
│   ├── shot-overlay.png             # Region selection overlay screenshot
│   ├── shot-annotate.png            # Side-by-side pinned viewers & numbered callouts screenshot
│   ├── shot-aichat.png              # AI Chat composer screenshot
│   └── CaptureAgent.ico             # Executable icon, 16–256 px (generated by go generate)
├── build/macos/
│   ├── build.sh                     # Builds, icons and signs dist/CaptureAgent.app on a Mac
│   ├── guitest.sh                   # Runs the macOS GUI tests (build tag guitest) in the logged-in session
│   └── Info.plist                   # macOS app bundle metadata (menu bar only, macOS 14+)
├── docs/
│   └── decisions.md                 # Architecture and design decision records
├── .github/
│   ├── workflows/
│   │   ├── ci.yml                   # Automated Windows vet, test, and build workflow
│   │   └── release.yml              # Tag-triggered Windows release + SHA256SUMS publisher
│   ├── ISSUE_TEMPLATE/              # Bug report & feature request templates
│   └── PULL_REQUEST_TEMPLATE.md     # PR checklist
└── internal/
    ├── capture/
    │   ├── screen_windows.go        # Multi-monitor virtual screen capture (BitBlt + DIB) & cropping
    │   ├── overlay_windows.go       # Flicker-free dimmed fullscreen drag-selection overlay
    │   ├── modebar_windows.go       # Top Screenshot / Video mode selector bar on the overlay
    │   ├── cursor_windows.go        # Per-DPI neon-green crosshair cursor
    │   └── capture_test.go          # Unit tests for cropping, dimming, and GDI DIB blitting
    ├── annotate/
    │   ├── shape.go                 # Drawing tools, shapes, colors, stroke widths, drag-to-shape rules
    │   ├── draw.go                  # Anti-aliased rectangle, ellipse, arrow and number badge drawing
    │   ├── render.go                # Drawing all marks over a shown or exported image
    │   ├── history.go               # Marks with undo, redo and undoable clear
    │   ├── style.go                 # Remembered pen color / stroke width (viewer_config.json)
    │   └── *_test.go                # Shape, drawing, history and style tests (used by both platforms)
    ├── viewer/
    │   ├── viewer_windows.go        # Floating capture window, pin toggle, aspect-ratio resize, numbering, drawing input
    │   ├── annotate_windows.go      # Window-to-image coordinates, marks in PNG exports, clipboard copy
    │   ├── draw_windows.go          # Anti-aliased caption bar, toolbar & vector icons
    │   ├── stylepopup_windows.go    # Compact vertical ⋮ popup for narrow windows
    │   ├── tooltip_windows.go       # Hover tooltips for caption and toolbar buttons
    │   └── *_test.go                # Resize, hit-testing, narrow layout, bezel and annotation tests
    ├── recorder/
    │   ├── session_windows.go       # Region recording HUD, clip windows, close-all / shutdown
    │   ├── frame_windows.go         # Red frame around the region being recorded
    │   ├── pinbutton_windows.go     # Clip card pin button, button tooltips, Pin all
    │   ├── mp4_windows.go           # Media Foundation H.264 MP4 writer
    │   ├── timeline.go              # Wall-clock frame timing, length and encode size limits (used by both platforms)
    │   ├── files.go                 # Temporary recording file names and cleanup (used by both platforms)
    │   └── *_test.go                # Timeline, archive, file, recording frame and lifecycle tests
    ├── capstore/
    │   ├── store.go                 # Refresh folders, delayed image saves, clip import, cleanup
    │   ├── config.go                # Folder and retention settings (storage_config.json)
    │   ├── config_windows.go        # Windows folder rules (%NAME%, drive letters) and settings location
    │   ├── config_darwin.go         # macOS folder rules (~/, $NAME) and settings location
    │   ├── store_windows.go         # Retrying a save while another program holds the file
    │   ├── store_darwin.go          # Removing Finder's .DS_Store and ._ files with old refresh folders
    │   ├── folder_windows.go        # Pictures folder lookup, opening the folder in File Explorer, opening the settings file
    │   ├── folder_darwin.go         # ~/Pictures/CaptureAgent, opening the folder in Finder, opening the settings file
    │   └── *_test.go                # Folder, save-order, cleanup and settings tests
    ├── macapp/
    │   ├── app_darwin.{go,h,m}      # macOS menu bar icon, ⌘⇧A hotkey (Carbon), main-thread calls, notifications, quit
    │   ├── menu_darwin.go           # Menu bar menu items and status line
    │   ├── loginitem_darwin.{go,m}  # Open at Login (SMAppService)
    │   ├── guitest_hook_darwin.go   # GUI-test-only access to the status item, menu and hotkey handler
    │   ├── *_darwin_test.go         # Menu item, status line and login item tests
    │   └── app_gui_darwin_test.go   # GUI tests for the menu bar icon, menu, login item, hotkey and quit (build tag guitest)
    ├── maccapture/
    │   ├── capture_darwin.go        # Freeze-and-select session, permission check, callbacks
    │   ├── modebar_darwin.go        # Screenshot / Video bar: layout, keys, hint text, recording region
    │   ├── shot_darwin.go           # Captured image (Shot): pixels, scale and screen position
    │   ├── overlay_darwin.{h,m}     # ScreenCaptureKit screen freeze, dimmed selection overlay per display
    │   ├── geometry_darwin.go       # Selection clamping, point/pixel conversion, size badge
    │   ├── cursor_darwin.go         # Neon-green crosshair cursor (1x and 2x)
    │   ├── guitest_hook_darwin.go   # GUI-test-only start that uses test images instead of the frozen screen
    │   ├── *_darwin_test.go         # Selection, conversion, badge placement and mode bar tests
    │   ├── overlay_gui_darwin_test.go # GUI tests for the overlay: drag, cancel, clamping (build tag guitest)
    │   └── modebar_gui_darwin_test.go # GUI tests for the Screenshot / Video bar (build tag guitest)
    ├── macguitest/
    │   └── guitest_darwin.{go,h,m}  # Shared helpers for the macOS GUI tests: run loop, events, snapshots
    ├── macrecorder/
    │   ├── manager_darwin.go        # Starting, stopping and cancelling a recording, moving clips to the refresh folder
    │   ├── engine_darwin.{go,h,m}   # ScreenCaptureKit frames to H.264 MP4 (AVAssetWriter) at a steady 15 fps
    │   ├── hud_darwin.{go,h,m}      # Recording bar with the Stop button, red frame around the region
    │   ├── card_darwin.{go,h,m}     # Clip card window: first frame, pin, play, close, tooltips
    │   ├── clip_darwin.go           # Finished clip (Clip) and its temporary file
    │   ├── common_darwin.{go,h,m}   # Screen coordinates shared by the recording windows
    │   ├── appkit_darwin.h          # Coordinate and color helpers for the Objective-C files
    │   ├── *_hook_darwin.go         # GUI-test-only frames in place of the screen, reading videos back, window details
    │   ├── *_darwin_test.go         # Size, bit rate, placement, text and drawing tests
    │   └── *_gui_darwin_test.go     # GUI tests for the engine, bar, frame, card and whole recordings (build tag guitest)
    ├── macviewer/
    │   ├── manager_darwin.go        # Numbering, opening and closing capture windows, PNG export
    │   ├── window_darwin.{go,h,m}   # Floating capture window, caption buttons, move/resize, copy, tooltips
    │   ├── draw_darwin.go           # Drawing input, undo/redo, marks shown on the image and in exports
    │   ├── geometry_darwin.go       # Starting size and place, aspect-ratio resize, caption buttons (same rules as Windows)
    │   ├── layout_darwin.go         # Caption title and tooltip text
    │   ├── render_darwin.go         # Caption bar drawing and pushpin icon
    │   ├── toolbar_darwin.go        # Toolbar layout, drawing and icons (colors, stroke widths, undo, redo, clear)
    │   ├── stylemenu_darwin.go      # Vertical ⋮ menu for narrow windows
    │   ├── guitest_hook_darwin.go   # GUI-test-only window handler calls; keeps tests away from the saved color and stroke width
    │   ├── *_darwin_test.go         # Size, layout, drawing and numbering tests
    │   ├── viewer_gui_darwin_test.go # GUI tests for capture windows: buttons, keys, resize, copy (build tag guitest)
    │   └── draw_gui_darwin_test.go  # GUI tests for the drawing tools, undo/redo and the ⋮ menu (build tag guitest)
    ├── aichat/
    │   ├── window_windows.go        # AI Chat composer window, target menu, send flow
    │   ├── draw_windows.go          # Composer layout, dark card, vector buttons & status dot rendering
    │   ├── target_windows.go        # Finding Antigravity / Claude / Codex windows, input-box picking
    │   ├── uia_windows.go           # UI Automation: re-finding the picked input box, focus check
    │   ├── ime_windows.go           # Composing IME text shown underlined in the editor
    │   ├── paste_windows.go         # Focus checks, clipboard paste, Enter key
    │   ├── provider.go              # Supported apps and the pasted message (attachment-order line)
    │   ├── template.go              # "#N - K : note" template sync with open captures
    │   ├── config.go                # Saved target window and per-app input boxes (aichat_config.json)
    │   └── *_test.go                # Template, message, send, IME, UIA, target and layout tests
    ├── appicon/
    │   ├── appicon.go               # Executable icon drawing, .ico and .syso (COFF resource) writers
    │   ├── genicon/main.go          # go generate command that writes the icon files
    │   ├── geniconset/main.go       # Writes the macOS .iconset PNGs used by build/macos/build.sh
    │   └── appicon_test.go          # Icon drawing, file format and up-to-date tests
    ├── tray/
    │   ├── tray_windows.go          # Hidden Win32 message loop, tray icon & popup menu
    │   ├── hotkey_windows.go        # WH_KEYBOARD_LL fallback for Win+Shift+A on its own thread
    │   ├── icon_windows.go          # Procedural 32x32 app/tray icon (GDI DIB -> HICON)
    │   └── tray_test.go             # Icon, menu and hotkey registration/fallback tests
    ├── glyph/
    │   ├── glyph.go                 # Shared pushpin shape for capture, clip card and AI Chat buttons
    │   └── glyph_test.go            # Pushpin rendering tests
    ├── config/
    │   ├── autostart_windows.go     # HKCU Run registry integration for Windows startup
    │   └── autostart_test.go        # Startup registry tests
    └── win32/
        ├── dpi_windows.go           # Per-Monitor V2 DPI awareness, monitor DPI & work-area helpers
        ├── capture_exclusion_windows.go # Leaves this app's windows out of screenshots and recordings
        └── capture_exclusion_test.go # Capture exclusion tests
```

---

## Troubleshooting

- **`Win + Shift + A` doesn't trigger inside an elevated (Administrator) window**
  - Windows UIPI prevents standard-privilege processes from receiving keyboard hook events while an Administrator window has focus. Click the tray icon → **Capture Region**, or run CaptureAgent with matching privileges if needed.
- **AI Chat says "Stopped before Enter"**
  - Another window took focus while pasting, or the keyboard focus left the chat's message box inside the app. Check the chat app's input box, then press Enter there or send again.
- **AI Chat says "The input box is off screen"**
  - The chat's message box is outside the screen and the chat window couldn't be moved into view (for example, the app runs as Administrator). Move the chat window so its message box is on screen, then send again.
- **AI Chat says "Couldn't click the input box", "Input box didn't take focus" or "The input box spot is a terminal"**
  - The saved input box is covered by another window (move it, or unpin it), or the app's layout changed so much that the box can't be found and the saved spot now belongs to something else. Choose **Pick input box by clicking…** for that app in the target menu again.
- **The target button's dot is red or amber**
  - Red: no input box is saved for that app yet. Press Send and click the app's message box when asked, or pick it from the target menu.
  - Amber: only the spot was saved because the app's text box couldn't be read at that moment. Pick the input box again; the second try usually reads it.
- **Where are my captures?**
  - In `Pictures\CaptureAgent` (or the `folder` in [Folder Settings](#folder-settings)), one folder per refresh. Use **Open Captures Folder** in the tray menu. Folders are deleted 7 days after their last use by default, so move the ones you want to keep or change `retention_days`.
- **Where are logs located?**
  - Check `%LOCALAPPDATA%\CaptureAgent\captureagent.log`.

Design decisions are recorded in [docs/decisions.md](docs/decisions.md).

---

## Contributing

Contributions, bug reports, and feature ideas are welcome! Please see [CONTRIBUTING.md](CONTRIBUTING.md) to get started.

## License

Licensed under the [Apache License 2.0](LICENSE).
