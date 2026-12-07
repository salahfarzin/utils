package middlewares

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The scopes a grant can carry: whose records its action covers.
const (
	// ScopeOwn covers the records the user created or that belong to them.
	ScopeOwn = "own"
	// ScopeTeam covers own records and those of every user under the user.
	ScopeTeam = "team"
	// ScopeAll covers everyone's records.
	ScopeAll = "all"
)

// teamCacheTTL is how long a caller's team is trusted without asking auth again.
// Like the grants, it is kept at most a minute, so a moved sub-user takes effect
// within a minute in every service.
const teamCacheTTL = time.Minute

// Scopes maps a resource to the scope of each action, e.g.
// {"posts": {"view": "team", "edit": "own"}}. auth's /auth/me returns them beside
// the permissions. An action with no entry here is own (see Scope).
type Scopes map[string]map[string]string

// TeamFunc returns the uuids of every user under the caller, at any depth, not
// the caller. It reads the caller's token from ctx (see TokenFromContext).
type TeamFunc func(ctx context.Context) ([]string, error)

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
//   - ScopeTeam: Owners is the caller's uuid plus team's uuids. A nil team
//     widens nothing and gives the caller's own. A failed team lookup is returned
//     as an error, never as a narrower or wider answer, so the request fails.
//
// The service then adds `owner IN (Owners)` to its query unless All.
func Visible(ctx context.Context, team TeamFunc, resource, action string) (Visibility, error) {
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
		if team == nil {
			return Visibility{Owners: []string{user.Uuid}}, nil
		}
		uuids, err := team(ctx)
		if err != nil {
			return Visibility{}, fmt.Errorf("team of %s: %w", user.Uuid, err)
		}
		return Visibility{Owners: append([]string{user.Uuid}, uuids...)}, nil
	default:
		return Visibility{Owners: []string{user.Uuid}}, nil
	}
}

// teamResponse is auth's GET /auth/me/team body.
type teamResponse struct {
	UUIDs []string `json:"uuids"`
}

// NewAuthTeamFunc returns a TeamFunc that asks auth for the caller's team at
// teamURL, e.g. "http://auth:8082/api/v1/auth/me/team", with the caller's own
// token from ctx. Answers are cached per token for a minute; errors are never
// cached. A nil client means a 5-second timeout. A rejected token is
// ErrUnauthenticated.
func NewAuthTeamFunc(teamURL string, client *http.Client) TeamFunc {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	fetch := func(ctx context.Context) ([]string, error) {
		token := TokenFromContext(ctx)
		if token == "" {
			return nil, status.Error(codes.Unauthenticated, "missing access token")
		}
		var team teamResponse
		if err := getFromAuth(ctx, client, teamURL, token, &team); err != nil {
			return nil, err
		}
		return team.UUIDs, nil
	}
	return CachedTeam(fetch, teamCacheTTL)
}
