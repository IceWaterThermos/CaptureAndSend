# Contributing to MultiCaptureScreenShot

Thanks for your interest in contributing to **MultiCaptureScreenShot**!

## Design Principles

- **Zero external dependencies**: CaptureAgent uses only the Go standard library and native Win32 APIs (`syscall.NewLazyDLL`) so it stays lightweight, auditable, and easy to build without CGO.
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

## Submitting a Pull Request

1. Create a feature branch from `main` (e.g., `feat/copy-shortcut` or `fix/multi-monitor-dpi`).
2. Add or update unit tests covering your changes.
3. Ensure `go vet ./...` and `go test -count=1 -v ./...` pass cleanly with zero warnings.
4. Open a pull request describing the motivation, changes, and how you tested them.
