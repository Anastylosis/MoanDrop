## What

<!-- One or two sentences: what does this change do? -->

## Why

<!-- The problem it solves or the behavior it fixes. Link issues. -->

## Checklist

- [ ] `go test -race -count=1 ./...` passes with no display and no network
- [ ] `golangci-lint run` clean
- [ ] The window and the command line say the same thing about the same result (`internal/core`)
- [ ] README updated if behavior changed
