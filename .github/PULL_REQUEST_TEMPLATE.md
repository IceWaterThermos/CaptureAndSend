## Summary
<!-- Briefly describe what this PR changes and why. -->

## Type of change
- [ ] Bug fix
- [ ] New feature
- [ ] Documentation / polish
- [ ] Refactor / maintenance

## Verification
- [ ] `go vet ./...` passes with zero warnings
- [ ] `go test -count=1 -v ./...` passes
- [ ] Tested locally on Windows (`go build -ldflags "-H=windowsgui -s -w" -o CaptureAgent.exe .`)
- [ ] For macOS changes: `bash build/macos/guitest.sh` passes on a Mac
