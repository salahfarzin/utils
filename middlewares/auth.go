package middlewares

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/salahfarzin/utils/rest"
	"github.com/salahfarzin/utils/tracing"
	"google.golang.org/grpc/metadata"
)

type User struct {
	ID    string
	Uuid  string
	Email string
	Roles []string
	// Permissions are set when the user came from auth's /auth/me (see
	// NewAuthMeFunc); they are not forwarded in x-user-* headers.
	Permissions Permissions `json:"permissions"`
	// Scopes say whose records each granted action covers (see Scope). Like
	// Permissions they come from auth's /auth/me only: a user built from the
	// x-user-* headers has none, so every action then reads as own.
	Scopes Scopes `json:"scopes"`
	// Team is the uuids of the members of the teams the user leads, for a scope
	// of team (see Visible). auth's /auth/me sends it only when one of Scopes is
	// team; it is empty otherwise, and for a user built from headers.
	Team      []string  `json:"team"`
	IsActive  *bool     `json:"is_active"`
	Mobile    *string   `json:"mobile"`
	FirstName *string   `json:"first_name"`
	LastName  *string   `json:"last_name"`
	Gender    *string   `json:"gender"`
	Birthdate *string   `json:"birthdate"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Avatar    *string   `json:"avatar"`
}

// Context key for user info
var UserKey = &struct{}{}

// tokenContextKey is the context key of the access token AuthMiddleware verified,
// for handlers that pass the caller's token on to another service (see
// TokenFromContext). Its own type: pointers to zero-size values such as UserKey
// can share an address, so they must not be used as keys alongside it.
type tokenContextKey struct{}

var tokenKey = tokenContextKey{}

// GetUser retrieves user info from context
func GetUser(ctx context.Context) (*User, bool) {
	user, ok := ctx.Value(UserKey).(*User)
	return user, ok
}

// AuthServiceFunc checks token and returns user info (mock signature)
type AuthServiceFunc func(token string) (*User, error)

// AuthMiddleware validates access_token and injects user info into context
func AuthMiddleware(authService AuthServiceFunc) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			traceID := tracing.GetTraceIDFromContext(r.Context())

			token := ExtractToken(r)
			if token == "" {
				rest.WriteJSONError(w, http.StatusUnauthorized, "missing access token", traceID)
				return
			}

			user, err := authService(token)
			if err != nil {
				rest.WriteJSONError(w, http.StatusUnauthorized, "invalid access token", traceID)
				return
			}

			// Set user and token in context for HTTP handlers
			ctx := context.WithValue(r.Context(), UserKey, user)
			ctx = context.WithValue(ctx, tokenKey, token)

			// Set headers for gRPC-Gateway to forward as metadata
			r.Header.Set("x-user-id", user.ID)
			r.Header.Set("x-user-uuid", user.Uuid)
			r.Header.Set("x-user-roles", strings.Join(user.Roles, ","))

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// TokenFromContext is the caller's access token: the one AuthMiddleware verified
// for an HTTP request, or the one AuthUnaryInterceptor and AuthStreamInterceptor
// find on a gRPC call. "" when there is none.
func TokenFromContext(ctx context.Context) string {
	if token, ok := ctx.Value(tokenKey).(string); ok && token != "" {
		return token
	}
	return TokenFromIncomingContext(ctx)
}

func ExtractToken(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if authHeader != "" && len(authHeader) > 7 && authHeader[:7] == "Bearer " {
		return authHeader[7:]
	}
	if cookie, err := r.Cookie("access_token"); err == nil {
		return cookie.Value
	}
	return ""
}

// GetUserFromContext tries to extract user info and roles from context or gRPC metadata
func GetUserFromContext(ctx context.Context) User {
	// Try context first (HTTP)
	if user, ok := GetUser(ctx); ok && user != nil {
		return *user
	}
	// Try gRPC metadata (gRPC-Gateway)
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		// Try x-user-id, x-user-uuid, x-user-roles (string fields)
		id := ""
		uuid := ""
		email := ""
		roles := []string{}
		if ids := md.Get("x-user-id"); len(ids) > 0 {
			id = ids[0]
		}
		if uuids := md.Get("x-user-uuid"); len(uuids) > 0 {
			uuid = uuids[0]
		}
		if emails := md.Get("x-user-email"); len(emails) > 0 {
			email = emails[0]
		}
		if r := md.Get("x-user-roles"); len(r) > 0 {
			roles = strings.Split(r[0], ",")
		}
		// If at least id or uuid is present, return a User
		if id != "" || uuid != "" {
			return User{ID: id, Uuid: uuid, Email: email, Roles: roles}
		}
	}

	return User{}
}

// TestAuthMiddleware is a simplified auth middleware for E2E testing
// It extracts user info from headers without calling an external auth service
func TestAuthMiddleware() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Extract user info from test headers
			userID := r.Header.Get("X-User")
			userUUID := r.Header.Get("X-User-Uuid")
			rolesHeader := r.Header.Get("X-User-Roles")

			// Parse roles
			var roles []string
			if rolesHeader != "" {
				roles = strings.Split(rolesHeader, ",")
			}

			// Create test user
			user := &User{
				ID:    userID,
				Uuid:  userUUID,
				Email: userID + "@test.com",
				Roles: roles,
			}

			// Set user in context for HTTP handlers
			ctx := context.WithValue(r.Context(), UserKey, user)

			// Set headers for gRPC-Gateway to forward as metadata
			r.Header.Set("x-user-id", user.ID)
			r.Header.Set("x-user-uuid", user.Uuid)
			r.Header.Set("x-user-roles", strings.Join(user.Roles, ","))

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
