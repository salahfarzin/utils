package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// meScopesJSON is /auth/me with scopes beside permissions, and the team a scope
// of team brings, as auth sends it.
const meScopesJSON = `{"id":"7","uuid":"u-1","roles":["admin"],` +
	`"permissions":{"posts":{"actions":["view","edit"]}},` +
	`"scopes":{"posts":{"actions":{"view":"team","edit":"own"}}},` +
	`"team":["u-2","u-3"]}`

// meNoScopesJSON is /auth/me from an auth that predates scopes.
const meNoScopesJSON = `{"id":"7","uuid":"u-1","roles":["admin"],` +
	`"permissions":{"posts":{"actions":["view","edit"]}}}`

func TestNewAuthMeFuncParsesScopes(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		want     Scopes
		wantTeam []string
	}{
		{"with scopes", meScopesJSON, Scopes{"posts": {"view": "team", "edit": "own"}}, []string{"u-2", "u-3"}},
		{"without the field", meNoScopesJSON, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()

			u, err := NewAuthMeFunc(srv.URL, nil)("good")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(u.Scopes, c.want) {
				t.Errorf("scopes = %v, want %v", u.Scopes, c.want)
			}
			if !reflect.DeepEqual(u.Team, c.wantTeam) {
				t.Errorf("team = %v, want %v", u.Team, c.wantTeam)
			}
			if !u.Can("posts", "view") || !u.Can("posts", "edit") {
				t.Errorf("permissions lost: %v", u.Permissions)
			}
		})
	}
}

func TestUserScope(t *testing.T) {
	u := &User{
		Permissions: Permissions{"posts": {"view", "edit"}, "orders": {"view"}},
		Scopes: Scopes{
			"posts":   {"view": "team", "edit": "all"},
			"orders":  {"view": "sideways"},              // unknown value
			"reports": {"view": "all"},                   // scope without its action
			"users":   {"view": "all"},                   // deny-removed action
			"events":  {"view": "own", "create": "team"}, // action not granted
			"tasks":   {"view": "all", "edit": "all"},    // granted, edit removed below
		},
	}
	u.Permissions["tasks"] = []string{"view"}

	cases := []struct {
		name, resource, action, want string
	}{
		{"granted with a scope", "posts", "view", ScopeTeam},
		{"granted with another scope", "posts", "edit", ScopeAll},
		{"granted without a scope recorded", "orders", "view", ScopeOwn},
		{"unknown scope value is own", "orders", "view", ScopeOwn},
		{"scope without the action is empty", "reports", "view", ""},
		{"deny-removed action is empty", "users", "view", ""},
		{"scope for a not-granted action is empty", "events", "view", ""},
		{"a not-granted action is empty", "events", "create", ""},
		{"removed action with a recorded scope is empty", "tasks", "edit", ""},
		{"unknown resource is empty", "invoices", "view", ""},
	}
	for _, c := range cases {
		if got := u.Scope(c.resource, c.action); got != c.want {
			t.Errorf("%s: Scope(%s, %s) = %q, want %q", c.name, c.resource, c.action, got, c.want)
		}
	}

	var nobody *User
	if got := nobody.Scope("posts", "view"); got != "" {
		t.Errorf("nil user scope = %q", got)
	}
}

func TestVisible(t *testing.T) {
	withTeam := func(team ...string) *User {
		return &User{
			Uuid:        "u-1",
			Permissions: Permissions{"posts": {"view", "edit"}},
			Scopes:      Scopes{"posts": {"view": "team", "edit": "own"}},
			Team:        team,
		}
	}
	withScope := func(resource, action, scope string) *User {
		return &User{
			Uuid:        "u-1",
			Permissions: Permissions{resource: {action}},
			Scopes:      Scopes{resource: {action: scope}},
		}
	}
	cases := []visibleCase{
		{"all", withScope("posts", "view", ScopeAll), "posts", "view",
			Visibility{All: true}, codes.OK},
		{"own", withScope("posts", "view", ScopeOwn), "posts", "view",
			Visibility{Owners: []string{"u-1"}}, codes.OK},
		{"team", withTeam("u-2", "u-3"), "posts", "view",
			Visibility{Owners: []string{"u-1", "u-2", "u-3"}}, codes.OK},
		{"team with an empty team", withTeam(), "posts", "view",
			Visibility{Owners: []string{"u-1"}}, codes.OK},
		{"own ignores the team", withTeam("u-2"), "posts", "edit",
			Visibility{Owners: []string{"u-1"}}, codes.OK},
		{"no action", withTeam("u-2"), "orders", "view",
			Visibility{}, codes.PermissionDenied},
		{"no caller", nil, "posts", "view",
			Visibility{}, codes.Unauthenticated},
		{"caller without a uuid", &User{Permissions: Permissions{"posts": {"view"}}}, "posts", "view",
			Visibility{}, codes.Unauthenticated},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkVisible(t, c) })
	}
}

// visibleCase is one TestVisible case: a caller with their team, the action
// asked about, and the filter or refusal expected.
type visibleCase struct {
	name     string
	user     *User
	resource string
	action   string
	want     Visibility
	wantCode codes.Code
}

func checkVisible(t *testing.T, c visibleCase) {
	t.Helper()
	ctx := context.Background()
	if c.user != nil {
		ctx = context.WithValue(ctx, UserKey, c.user)
	}
	got, err := Visible(ctx, c.resource, c.action)
	if code := status.Code(err); code != c.wantCode {
		t.Fatalf("code = %v (%v), want %v", code, err, c.wantCode)
	}
	if !reflect.DeepEqual(got, c.want) {
		t.Errorf("visible = %+v, want %+v", got, c.want)
	}
}
