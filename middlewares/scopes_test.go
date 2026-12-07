package middlewares

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// meScopesJSON is /auth/me with scopes beside permissions, as auth will send it.
const meScopesJSON = `{"id":"7","uuid":"u-1","roles":["admin"],` +
	`"permissions":{"posts":{"actions":["view","edit"]}},` +
	`"scopes":{"posts":{"actions":{"view":"team","edit":"own"}}}}`

// meNoScopesJSON is /auth/me from an auth that predates scopes.
const meNoScopesJSON = `{"id":"7","uuid":"u-1","roles":["admin"],` +
	`"permissions":{"posts":{"actions":["view","edit"]}}}`

func TestNewAuthMeFuncParsesScopes(t *testing.T) {
	cases := []struct {
		name string
		body string
		want Scopes
	}{
		{"with scopes", meScopesJSON, Scopes{"posts": {"view": "team", "edit": "own"}}},
		{"without the field", meNoScopesJSON, nil},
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

// visibleTeam is a TeamFunc answering a fixed team.
func visibleTeam(uuids ...string) TeamFunc {
	return func(context.Context) ([]string, error) { return uuids, nil }
}

func TestVisible(t *testing.T) {
	user := &User{
		Uuid:        "u-1",
		Permissions: Permissions{"posts": {"view", "edit"}},
		Scopes:      Scopes{"posts": {"view": "team", "edit": "own"}},
	}
	withScope := func(resource, action, scope string) *User {
		return &User{
			Uuid:        "u-1",
			Permissions: Permissions{resource: {action}},
			Scopes:      Scopes{resource: {action: scope}},
		}
	}
	teamErr := errors.New("auth down")
	failing := func(context.Context) ([]string, error) { return nil, teamErr }

	cases := []visibleCase{
		{"all", withScope("posts", "view", ScopeAll), nil, "posts", "view",
			Visibility{All: true}, codes.OK, nil},
		{"own", withScope("posts", "view", ScopeOwn), nil, "posts", "view",
			Visibility{Owners: []string{"u-1"}}, codes.OK, nil},
		{"team", user, visibleTeam("u-2", "u-3"), "posts", "view",
			Visibility{Owners: []string{"u-1", "u-2", "u-3"}}, codes.OK, nil},
		{"team with an empty team", user, visibleTeam(), "posts", "view",
			Visibility{Owners: []string{"u-1"}}, codes.OK, nil},
		{"team without a team func is own", user, nil, "posts", "view",
			Visibility{Owners: []string{"u-1"}}, codes.OK, nil},
		{"team lookup error is returned", user, failing, "posts", "view",
			Visibility{}, codes.Unknown, teamErr},
		{"no action", user, visibleTeam("u-2"), "orders", "view",
			Visibility{}, codes.PermissionDenied, nil},
		{"no caller", nil, nil, "posts", "view",
			Visibility{}, codes.Unauthenticated, nil},
		{"caller without a uuid", &User{Permissions: Permissions{"posts": {"view"}}}, nil, "posts", "view",
			Visibility{}, codes.Unauthenticated, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkVisible(t, c) })
	}
}

// visibleCase is one TestVisible case: a caller, their team, the action asked
// about, and the filter or refusal expected.
type visibleCase struct {
	name     string
	user     *User
	team     TeamFunc
	resource string
	action   string
	want     Visibility
	wantCode codes.Code
	wantErr  error
}

func checkVisible(t *testing.T, c visibleCase) {
	t.Helper()
	ctx := context.Background()
	if c.user != nil {
		ctx = context.WithValue(ctx, UserKey, c.user)
	}
	got, err := Visible(ctx, c.team, c.resource, c.action)
	if c.wantErr != nil {
		if !errors.Is(err, c.wantErr) {
			t.Fatalf("err = %v, want %v", err, c.wantErr)
		}
		if !reflect.DeepEqual(got, Visibility{}) {
			t.Errorf("widened on error: %+v", got)
		}
		return
	}
	if code := status.Code(err); code != c.wantCode {
		t.Fatalf("code = %v (%v), want %v", code, err, c.wantCode)
	}
	if !reflect.DeepEqual(got, c.want) {
		t.Errorf("visible = %+v, want %+v", got, c.want)
	}
}

// teamServer answers GET /api/v1/auth/me/team by bearer token and counts the
// calls it gets per token. "flaky" fails once, then succeeds.
type teamServer struct {
	mu    sync.Mutex
	calls map[string]int
}

func (s *teamServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token := r.Header.Get("Authorization")
	if s.calls == nil {
		s.calls = map[string]int{}
	}
	s.calls[token]++
	switch {
	case token == "Bearer good" || token == "Bearer other":
		_, _ = w.Write([]byte(`{"uuids":["u-2","u-3"]}`))
	case token == "Bearer flaky" && s.calls[token] == 1:
		w.WriteHeader(http.StatusInternalServerError)
	case token == "Bearer flaky":
		_, _ = w.Write([]byte(`{"uuids":["u-9"]}`))
	default:
		w.WriteHeader(http.StatusUnauthorized)
	}
}

func (s *teamServer) count(token string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[token]
}

func ctxWithToken(token string) context.Context {
	return context.WithValue(context.Background(), tokenKey, token)
}

// newTeamFixture serves teams over HTTP and returns the server, to count its
// calls, and a TeamFunc asking it.
func newTeamFixture(t *testing.T) (*teamServer, TeamFunc) {
	t.Helper()
	srv := &teamServer{}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, NewAuthTeamFunc(ts.URL+"/api/v1/auth/me/team", nil)
}

func TestNewAuthTeamFuncAnswersTheCallersTeam(t *testing.T) {
	_, team := newTeamFixture(t)
	uuids, err := team(ctxWithToken("good"))
	if err != nil || !reflect.DeepEqual(uuids, []string{"u-2", "u-3"}) {
		t.Fatalf("uuids %v err %v", uuids, err)
	}
}

func TestNewAuthTeamFuncCachesPerToken(t *testing.T) {
	srv, team := newTeamFixture(t)
	for range 3 {
		if _, err := team(ctxWithToken("other")); err != nil {
			t.Fatal(err)
		}
	}
	if n := srv.count("Bearer other"); n != 1 {
		t.Errorf("a team was fetched %d times, want 1", n)
	}
	// Another token has its own entry.
	if _, err := team(ctxWithToken("good")); err != nil {
		t.Fatal(err)
	}
	if n := srv.count("Bearer good"); n != 1 {
		t.Errorf("second token fetched %d times, want 1", n)
	}
}

func TestNewAuthTeamFuncDoesNotCacheAnError(t *testing.T) {
	srv, team := newTeamFixture(t)
	if _, err := team(ctxWithToken("flaky")); err == nil {
		t.Fatal("first call succeeded, want the 500 to fail")
	}
	uuids, err := team(ctxWithToken("flaky"))
	if err != nil || !reflect.DeepEqual(uuids, []string{"u-9"}) {
		t.Fatalf("after the error: uuids %v err %v", uuids, err)
	}
	if n := srv.count("Bearer flaky"); n != 2 {
		t.Errorf("flaky fetched %d times, want 2", n)
	}
}

func TestNewAuthTeamFuncRejectedTokenIsNotCached(t *testing.T) {
	srv, team := newTeamFixture(t)
	for range 2 {
		if _, err := team(ctxWithToken("bad")); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("err %v", err)
		}
	}
	if n := srv.count("Bearer bad"); n != 2 {
		t.Errorf("a refusal was cached: %d calls, want 2", n)
	}
}

func TestNewAuthTeamFuncWithoutATokenMakesNoCall(t *testing.T) {
	srv, team := newTeamFixture(t)
	_, err := team(context.Background())
	if code := status.Code(err); code != codes.Unauthenticated {
		t.Errorf("code %v (%v)", code, err)
	}
	if n := srv.count("Bearer "); n != 0 {
		t.Errorf("asked auth %d times without a token", n)
	}
}

func TestCachedTeamExpires(t *testing.T) {
	calls := 0
	team := CachedTeam(func(context.Context) ([]string, error) {
		calls++
		return []string{"u-2"}, nil
	}, 50*time.Millisecond)

	ctx := ctxWithToken("t")
	for range 2 {
		if _, err := team(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("calls %d, want 1", calls)
	}
	time.Sleep(60 * time.Millisecond)
	if _, err := team(ctx); err != nil || calls != 2 {
		t.Errorf("an expired team was trusted: %v, %d calls", err, calls)
	}
}

func TestTokenFromContext(t *testing.T) {
	t.Run("the REST middleware stores the verified token", func(t *testing.T) {
		var got string
		h := AuthMiddleware(fakeAuth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = TokenFromContext(r.Context())
		}))
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer good")
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got != "good" {
			t.Errorf("token = %q, want good", got)
		}
	})

	cases := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"gRPC metadata", incoming("authorization", "Bearer abc"), "abc"},
		{"context value", ctxWithToken("xyz"), "xyz"},
		{"neither", context.Background(), ""},
		{"empty context value", ctxWithToken(""), ""},
	}
	for _, c := range cases {
		if got := TokenFromContext(c.ctx); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
