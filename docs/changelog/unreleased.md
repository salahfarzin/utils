# Unreleased

Changes merged into `dev` since [v1.10.0](v1.10.0.md). When tagging, rename this file to the
new version, set the heading and date, and start a fresh `unreleased.md`.

## Breaking

- `middlewares`: the team comes with the caller. auth's `/auth/me` now carries `team` (the
  members of the teams the caller leads, auth's Teams) whenever one of their scopes is `team`, and it is
  read into `User.Team`. `Visible(ctx, resource, action)` takes no `TeamFunc` and makes no call:
  a `team` scope is the caller plus `User.Team`. `TeamFunc`, `NewAuthTeamFunc` and `CachedTeam`
  are removed, with auth's `GET /auth/me/team` they called. The team is cached with the caller,
  for the minute `CachedAuth` keeps them.

## Upgrading

- content-manager, the only caller of `Visible`: drop its `TeamFunc` (`AUTH_TEAM_URL`,
  `NewAuthTeamFunc`, `WithTeam`) and call `Visible(ctx, resource, action)`.
- Needs the auth that sends `team` on `/auth/me`. Against an older auth, `User.Team` is empty
  and a `team` scope reads as the caller's own, never wider.
