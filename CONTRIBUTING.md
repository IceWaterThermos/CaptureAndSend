# Contributing to CaptureAgent

Thanks for your interest in contributing to **CaptureAgent**!

## Design Principles

- **Zero external dependencies**: CaptureAgent uses only the Go standard library and native Win32 APIs (`syscall.NewLazyDLL`) so it stays lightweight, auditable, and easy to build without CGO. The macOS preview (`*_darwin.go`, `*_darwin.m`) uses cgo with Apple's system frameworks only; build it on a Mac with `bash build/macos/build.sh`.
- **Minimal, distraction-free UI**: Floating capture windows are designed for quick side-by-side comparison — keep the caption bar compact and uncluttered.
- **Clean Win32 resource hygiene**: Every `HDC`, `HBITMAP`, `HFONT`, `HPEN`, `HBRUSH`, and `HICON` must be released deterministically on teardown, and UI message loops must remain pinned via `runtime.LockOSThread()`.

## Development Setup

1. Install **Go 1.26+** on Windows.
2. Fork and clone the repository:
   ```powershell
   git clone https://github.com/<your-username>/CaptureAndSend.git
   cd CaptureAndSend
   ```
3. Run checks and tests:
   ```powershell
   go vet ./...
   go test -count=1 -v ./...
   ```
4. Build and run locally with console logging:
   ```powershell
   go build -o CaptureAgent.exe .
   .\CaptureAgent.exe --console
   ```

### macOS

On a Mac, `go vet ./...` and `go test -count=1 ./...` run the unit tests. The GUI tests (`*_gui_darwin_test.go`, build tag `guitest`) open real windows, so they have to run in the session of the user who is logged in at the Mac (the screen may be locked):

```bash
bash build/macos/guitest.sh                    # every package with GUI tests
bash build/macos/guitest.sh -out /tmp/shots ./internal/macviewer   # one package, saving window snapshots
```

The script also works over SSH as long as that user is logged in at the Mac. The tests send their own mouse and key events to their own windows and do not need the Screen Recording permission: recordings use frames made by the tests, or (macOS 14.4 or later) only the test app's own windows. In the GUI test build, copies go to a private, named pasteboard instead of the user's clipboard, and notifications are only logged, so a test run never asks for the notification permission.

Some paths are driven directly by the tests rather than through real input, so try them by hand when you change them:

- the app coming to the front and keys reaching the key window (`[NSApp activate]`, ⌘C, ⌘W, ⌘Z and ⇧⌘Z through `performKeyEquivalent:`, Esc on the overlay), and the caption color when the key window changes
- a real ⌘⇧A key press reaching the Carbon hotkey handler
- hover and tooltips from the mouse tracking areas of the capture window, the ⋮ menu, the recording bar and the clip card, and cursor shapes (the green cross over the image while a drawing tool is on)
- **Open at Login** really registering the app and starting it at the next sign-in (the GUI test build uses a stand-in and never changes the login items)
- edge resizing and caption dragging with the real pointer, and dragging the recording bar and the clip card
- recording other apps' windows, with the red frame, the recording bar and CaptureAgent's other windows left out of the clip, and stopping the recording from the macOS menu bar
- playing a clip from its card in the default video player
- the overlay hint following the real pointer to another display, and a real screen freeze (ScreenCaptureKit)
- keys going back to the app you were using after the last capture window closes, and a capture or clip taken over a full-screen app opening on that screen
- Retina (2x) and multi-display setups, when the test Mac has a single 1x display

## Submitting a Pull Request

1. Create a feature branch from `main` (e.g., `feat/copy-shortcut` or `fix/multi-monitor-dpi`).
2. Add or update unit tests covering your changes.
3. Ensure `go vet ./...` and `go test -count=1 -v ./...` pass cleanly with zero warnings.
4. Open a pull request describing the motivation, changes, and how you tested them.
