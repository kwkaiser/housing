package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

const (
	OAuthScope      = "mcp"
	OAuthCodeTTL    = 60 * time.Second
	OAuthAccessTTL  = 30 * time.Minute
	OAuthRefreshTTL = 30 * 24 * time.Hour
)

func (s *Service) CreateOAuthClient(ctx context.Context, c store.OAuthClient) (string, error) {
	if c.ID == "" {
		c.ID = randomToken(16)
	}
	c.CreatedAt = s.cfg.Now().UTC()
	return c.ID, s.db.CreateOAuthClient(ctx, c)
}

func (s *Service) OAuthClient(ctx context.Context, id string) (store.OAuthClient, bool, error) {
	c, err := s.db.OAuthClient(ctx, id)
	if errors.Is(err, store.ErrOAuthClientNotFound) {
		return store.OAuthClient{}, false, nil
	}
	if err != nil {
		return store.OAuthClient{}, false, err
	}
	return c, true, nil
}

func (s *Service) CreateOAuthCode(ctx context.Context, c store.OAuthCode) (string, error) {
	code := randomToken(32)
	c.ExpiresAt = s.cfg.Now().UTC().Add(OAuthCodeTTL)
	if err := s.db.CreateOAuthCode(ctx, hashToken(code), c); err != nil {
		return "", err
	}
	return code, nil
}

func (s *Service) RedeemOAuthCode(ctx context.Context, code, clientID, redirectURI, verifier string) (store.OAuthCode, bool, error) {
	if code == "" {
		return store.OAuthCode{}, false, nil
	}
	c, err := s.db.TakeOAuthCode(ctx, hashToken(code))
	if errors.Is(err, store.ErrOAuthCodeNotFound) {
		return store.OAuthCode{}, false, nil
	}
	if err != nil {
		return store.OAuthCode{}, false, err
	}
	if !s.cfg.Now().Before(c.ExpiresAt) || c.ClientID != clientID || c.RedirectURI != redirectURI || !validPKCE(verifier, c.Challenge) {
		return store.OAuthCode{}, false, nil
	}
	return c, true, nil
}

func (s *Service) IssueOAuthTokens(ctx context.Context, c store.OAuthCode) (access, refresh string, err error) {
	base := store.OAuthToken{
		ClientID: c.ClientID, Subject: c.Subject, Name: c.Name, Email: c.Email, Scope: c.Scope, Resource: c.Resource,
	}
	if access, err = s.issueOAuthToken(ctx, "access", base, OAuthAccessTTL); err != nil {
		return "", "", err
	}
	if refresh, err = s.issueOAuthToken(ctx, "refresh", base, OAuthRefreshTTL); err != nil {
		return "", "", err
	}
	return access, refresh, nil
}

func (s *Service) OAuthAccessToken(ctx context.Context, raw string) (store.OAuthToken, bool, error) {
	if raw == "" {
		return store.OAuthToken{}, false, nil
	}
	t, err := s.db.OAuthToken(ctx, hashToken(raw))
	if errors.Is(err, store.ErrOAuthTokenNotFound) {
		return store.OAuthToken{}, false, nil
	}
	if err != nil {
		return store.OAuthToken{}, false, err
	}
	if t.Kind != "access" || !s.cfg.Now().Before(t.ExpiresAt) {
		return store.OAuthToken{}, false, nil
	}
	return t, true, nil
}

func (s *Service) RefreshOAuthTokens(ctx context.Context, raw, clientID, resource string) (access, refresh, scope string, ok bool, err error) {
	if raw == "" {
		return "", "", "", false, nil
	}
	t, err := s.db.TakeOAuthToken(ctx, hashToken(raw))
	if errors.Is(err, store.ErrOAuthTokenNotFound) {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, err
	}
	if t.Kind != "refresh" || t.ClientID != clientID || !s.cfg.Now().Before(t.ExpiresAt) || (resource != "" && resource != t.Resource) {
		return "", "", "", false, nil
	}
	if access, err = s.issueOAuthToken(ctx, "access", t, OAuthAccessTTL); err != nil {
		return "", "", "", false, err
	}
	if refresh, err = s.issueOAuthToken(ctx, "refresh", t, OAuthRefreshTTL); err != nil {
		return "", "", "", false, err
	}
	return access, refresh, t.Scope, true, nil
}

func (s *Service) RevokeOAuthToken(ctx context.Context, raw, clientID string) error {
	if raw == "" {
		return nil
	}
	hash := hashToken(raw)
	t, err := s.db.OAuthToken(ctx, hash)
	if errors.Is(err, store.ErrOAuthTokenNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if t.ClientID != clientID {
		return nil
	}
	return s.db.DeleteOAuthToken(ctx, hash)
}

func (s *Service) issueOAuthToken(ctx context.Context, kind string, base store.OAuthToken, ttl time.Duration) (string, error) {
	raw := randomToken(32)
	now := s.cfg.Now().UTC()
	base.Kind = kind
	base.CreatedAt = now
	base.ExpiresAt = now.Add(ttl)
	if err := s.db.CreateOAuthToken(ctx, hashToken(raw), base); err != nil {
		return "", err
	}
	return raw, nil
}

func randomToken(n int) string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(n))
}

func validPKCE(verifier, challenge string) bool {
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}
