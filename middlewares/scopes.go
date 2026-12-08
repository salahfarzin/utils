package middlewares

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The scopes a grant can carry: whose records its action covers.
const (
	// ScopeOwn covers the records the user created or that belong to them.
	ScopeOwn = "own"
	// ScopeTeam covers own records and those of the members of the teams the
	// user leads (see User.Team).
	ScopeTeam = "team"
	// ScopeAll covers everyone's records.
	ScopeAll = "all"
)

// Scopes maps a resource to the scope of each action, e.g.
// {"posts": {"view": "team", "edit": "own"}}. auth's /auth/me returns them beside
// the permissions. An action with no entry here is own (see Scope).
type Scopes map[string]map[string]string

// Scope is whose records the user's grant of action on resource covers: ScopeOwn,
// ScopeTeam or ScopeAll. It is "" when the user lacks the action, so a scope
// recorded for an action that isn't granted (or that a deny removed) never
// widens anything. A granted action with no scope recorded, or an unknown one,
// is ScopeOwn: the least a grant can cover.
func (u *User) Scope(resource, action string) string {
	if !u.Can(resource, action) {
		return ""
	}
	switch s := u.Scopes[resource][action]; s {
	case ScopeOwn, ScopeTeam, ScopeAll:
		return s
	default:
		return ScopeOwn
	}
}

// Visibility says which records a caller's query may cover.
type Visibility struct {
	// All is true when the caller's scope covers everyone's records: no owner
	// filter is needed.
	All bool
	// Owners are the uuids whose records the caller may see: their own, and for
	// ScopeTeam, their team's. Filter by owner IN (Owners) unless All.
	Owners []string
}

// Visible resolves the caller's scope for action on resource into the filter a
// list or statistic applies. Services call it rather than read the scope
// themselves, so every service applies a scope the same way:
//
//   - no caller, or one without a uuid: codes.Unauthenticated;
//   - no such action for the caller: codes.PermissionDenied;
//   - ScopeAll: Visibility{All: true};
//   - ScopeOwn: Owners is the caller's uuid;
//   - ScopeTeam: Owners is the caller's uuid plus User.Team, which came with
//     them from /auth/me: no call is made here. An empty team gives the
//     caller's own.
//
// The service then adds `owner IN (Owners)` to its query unless All.
func Visible(ctx context.Context, resource, action string) (Visibility, error) {
	user, ok := GetUser(ctx)
	if !ok || user == nil || user.Uuid == "" {
		return Visibility{}, status.Error(codes.Unauthenticated, "missing or invalid token")
	}
	switch user.Scope(resource, action) {
	case "":
		return Visibility{}, status.Errorf(codes.PermissionDenied, "requires %s on %s", action, resource)
	case ScopeAll:
		return Visibility{All: true}, nil
	case ScopeTeam:
		return Visibility{Owners: append([]string{user.Uuid}, user.Team...)}, nil
	default:
		return Visibility{Owners: []string{user.Uuid}}, nil
	}
}
