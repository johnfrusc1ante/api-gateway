package auth

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"diplo/internal/plugin"
)

const Name = "auth"

var ErrUnauthorized = errors.New("unauthorized")

type Auth struct {
	config Config
	keys   map[string]struct{}
}

func New(cfg map[string]any) (plugin.Plugin, error) {
	config, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}

	auth := &Auth{
		config: config,
	}

	if config.Type == TypeAPIKey {
		auth.keys = make(map[string]struct{}, len(config.Keys))
		for _, key := range config.Keys {
			auth.keys[key] = struct{}{}
		}
	}

	return auth, nil
}

func (a *Auth) Name() string {
	return Name
}

func (a *Auth) Handle(ctx *plugin.Context, next plugin.NextFunc) error {
	token, err := a.extractToken(ctx.Request)
	if err != nil {
		slog.Default().Info("auth failed", "route", ctx.Route.Name, "reason", err.Error())
		return ctx.Abort(http.StatusUnauthorized, ErrUnauthorized.Error())
	}

	switch a.config.Type {
	case TypeJWT:
		if err := a.validateJWT(ctx, token); err != nil {
			slog.Default().Info("auth failed", "route", ctx.Route.Name, "reason", err.Error())
			return ctx.Abort(http.StatusUnauthorized, ErrUnauthorized.Error())
		}

	case TypeAPIKey:
		if err := a.validateAPIKey(token); err != nil {
			slog.Default().Info("auth failed", "route", ctx.Route.Name, "reason", err.Error())
			return ctx.Abort(http.StatusUnauthorized, ErrUnauthorized.Error())
		}
	}

	return next(ctx)
}

func (a *Auth) extractToken(req *http.Request) (string, error) {
	if req == nil {
		return "", fmt.Errorf("request is nil")
	}

	headerValue := req.Header.Get(a.config.Header)
	if headerValue == "" {
		return "", fmt.Errorf("missing %s header", a.config.Header)
	}

	if a.config.Scheme == "" {
		return strings.TrimSpace(headerValue), nil
	}

	parts := strings.SplitN(headerValue, " ", 2)
	if len(parts) != 2 {
		return "", fmt.Errorf("malformed %s header", a.config.Header)
	}

	if !strings.EqualFold(parts[0], a.config.Scheme) {
		return "", fmt.Errorf("unsupported auth scheme: %s", parts[0])
	}

	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", fmt.Errorf("empty token")
	}

	return token, nil
}

func (a *Auth) validateJWT(ctx *plugin.Context, tokenString string) error {
	claims := &jwt.RegisteredClaims{}

	token, err := jwt.ParseWithClaims(tokenString, claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != a.config.Algorithm {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(a.config.Secret), nil
	})

	if err != nil {
		return fmt.Errorf("invalid token: %w", err)
	}

	if !token.Valid {
		return fmt.Errorf("invalid token")
	}

	if claims.Subject != "" {
		ctx.Set("user_id", claims.Subject)
	}

	if claims.ExpiresAt != nil {
		ctx.Set("jwt_exp", claims.ExpiresAt.Time)
	}

	if claims.IssuedAt != nil {
		ctx.Set("jwt_iat", claims.IssuedAt.Time)
	}

	if claims.Issuer != "" {
		ctx.Set("jwt_iss", claims.Issuer)
	}

	return nil
}

func (a *Auth) validateAPIKey(key string) error {
	for storedKey := range a.keys {
		if subtle.ConstantTimeCompare([]byte(key), []byte(storedKey)) == 1 {
			return nil
		}
	}

	return errors.New("invalid api key")
}
