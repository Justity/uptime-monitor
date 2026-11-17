package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Justity/uptime-monitor/internal/config"
)

type Role string

const (
	RoleViewer   Role = "viewer"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

func roleRank(r Role) int {
	switch r {
	case RoleViewer:
		return 1
	case RoleOperator:
		return 2
	case RoleAdmin:
		return 3
	default:
		return 0
	}
}

type Identity struct {
	Name string
	Role Role
}

const identityKey ctxKey = "auth_identity"

func IdentityFromContext(ctx context.Context) Identity {
	if id, ok := ctx.Value(identityKey).(Identity); ok {
		return id
	}
	return Identity{Name: "anonymous", Role: RoleViewer}
}

type hashedKey struct {
	name   string
	role   Role
	digest [sha256.Size]byte
}

type Authenticator struct {
	enabled bool
	keys    []hashedKey
}

func NewAuthenticator(cfg config.AuthConfig) (*Authenticator, error) {
	if !cfg.Enabled {
		return &Authenticator{enabled: false}, nil
	}

	keys := make([]hashedKey, 0, len(cfg.APIKeys))
	for _, k := range cfg.APIKeys {
		var digest [sha256.Size]byte
		if k.Key != "" {
			digest = sha256.Sum256([]byte(k.Key))
		} else {
			raw, err := hex.DecodeString(k.KeySHA256)
			if err != nil || len(raw) != sha256.Size {
				return nil, fmt.Errorf("api key %q has invalid key_sha256", k.Name)
			}
			copy(digest[:], raw)
		}
		keys = append(keys, hashedKey{
			name:   k.Name,
			role:   Role(k.Role),
			digest: digest,
		})
	}
	return &Authenticator{
		enabled: true,
		keys:    keys,
	}, nil
}

func (a *Authenticator) Enabled() bool {
	return a != nil && a.enabled
}

func (a *Authenticator) authenticate(token string) (Identity, bool) {
	if !a.Enabled() {
		return Identity{Name: "anonymous", Role: RoleAdmin}, true
	}
	if token == "" {
		return Identity{}, false
	}

	candidate := sha256.Sum256([]byte(token))
	var matched Identity
	found := false

	// Scan every entry without early break to keep comparison timing uniform.
	for _, k := range a.keys {
		if subtle.ConstantTimeCompare(candidate[:], k.digest[:]) == 1 {
			matched = Identity{Name: k.name, Role: k.role}
			found = true
		}
	}
	return matched, found
}

func (s *Server) requireRole(minRole Role, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil || !s.auth.Enabled() {
			ctx := context.WithValue(r.Context(), identityKey, Identity{Name: "anonymous", Role: RoleAdmin})
			next(w, r.WithContext(ctx))
			return
		}

		token, ok := extractBearerToken(r.Header.Get("Authorization"))
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or malformed bearer token")
			return
		}

		id, valid := s.auth.authenticate(token)
		if !valid {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid API key")
			return
		}

		if roleRank(id.Role) < roleRank(minRole) {
			writeError(w, http.StatusForbidden, "forbidden", "insufficient permissions")
			return
		}

		ctx := context.WithValue(r.Context(), identityKey, id)
		next(w, r.WithContext(ctx))
	}
}

func extractBearerToken(header string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	tok := strings.TrimSpace(parts[1])
	if tok == "" {
		return "", false
	}
	return tok, true
}

func (s *Server) audit(r *http.Request, action, target string) {
	id := IdentityFromContext(r.Context())
	s.opts.Logger.Info("audit",
		slog.Bool("audit", true),
		slog.String("request_id", RequestIDFromContext(r.Context())),
		slog.String("actor", id.Name),
		slog.String("role", string(id.Role)),
		slog.String("action", action),
		slog.String("target", target),
	)
}
