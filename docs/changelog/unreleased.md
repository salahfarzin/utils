# Unreleased

Changes merged into `dev` since [v1.12.0](v1.12.0.md). When tagging, rename this file to the
new version, set the heading and date, and start a fresh `unreleased.md`.

## Features

- `printer` (#821): prints HTML to PDF through Gotenberg (`NewGotenberg(url, Options)`,
  `PDF(ctx, Document{HTML, Footer})`). At most `Options.Concurrency` prints at once, the rest
  wait until their context ends (`ErrBusy`). `Options.WaitForExpression` waits for a page its
  own script renders; `Options.Outline` gives the PDF bookmarks from the page's headings,
  titled from the hint the page puts in its title (`OutlinePrefix`), so right-to-left headings
  aren't reversed. It moved here from the assessments engine's `pkg/printer`, which payment
  had copied.

## Breaking changes

- `go.mod` now requires Go 1.27.5 (was 1.27.4). Consumers must build with Go 1.27.5 or
  newer.

## Upgrade notes

- Upgrading a module whose `go.mod` says an older `go` line raises it to 1.27.5. Its
  Docker image and CI need Go 1.27.5 or newer. `golang:1.27-alpine` and `setup-go` with
  `go-version-file: go.mod` already provide that.
- `github.com/google/uuid` stays in `go.mod` as an indirect requirement. This module
  doesn't import it, but the OpenTelemetry SDK, its exporters and `grpc` do.
- assessments-engine and payment now import `printer` from here (their own `pkg/printer`
  is gone), so their `go.mod` needs this version; their `GOWORK=off` (Docker/CI) builds fail
  until it's bumped.
