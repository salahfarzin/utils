# Unreleased

Changes merged into `dev` since [v1.11.0](v1.11.0.md). When tagging, rename this file to the
new version, set the heading and date, and start a fresh `unreleased.md`.

## Features

- `jalali` (#814): Gregorian to Jalali (Persian) dates (`FromGregorian`, `Of`), and
  `MonthStart`, the first instant of a Jalali month at midnight in Tehran (`Tehran`), the
  period Iranian banks apply card limits to. It ports jalaali-js, as the dashboard and
  psychometrist use, so all three agree on where a month starts. It moved here from payment.

## Upgrade notes

- payment: its card-to-card monthly limit now uses `jalali.MonthStart`, so its `go.mod` needs
  this release; its `GOWORK=off` (Docker/CI) build fails until it's bumped.
