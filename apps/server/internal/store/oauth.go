package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrOAuthClientNotFound = errors.New("oauth client not found")
	ErrOAuthCodeNotFound   = errors.New("oauth code not found")
	ErrOAuthTokenNotFound  = errors.New("oauth token not found")
)

type OAuthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	CreatedAt    time.Time
}

type OAuthCode struct {
	ClientID    string
	RedirectURI string
	Subject     string
	Name        string
	Email       string
	Scope       string
	Resource    string
	Challenge   string
	ExpiresAt   time.Time
}

type OAuthToken struct {
	Kind      string
	ClientID  string
	Subject   string
	Name      string
	Email     string
	Scope     string
	Resource  string
	ExpiresAt time.Time
	CreatedAt time.Time
}

func (s *Store) CreateOAuthClient(ctx context.Context, c OAuthClient) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES (?, ?, ?, ?)`,
		c.ID, c.Name, string(uris), timestamp(c.CreatedAt))
	return err
}

func (s *Store) OAuthClient(ctx context.Context, id string) (OAuthClient, error) {
	var (
		c       OAuthClient
		uris    string
		created string
	)
	err := s.db.QueryRowContext(ctx, `SELECT id, name, redirect_uris, created_at FROM oauth_clients WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &uris, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthClient{}, ErrOAuthClientNotFound
	}
	if err != nil {
		return OAuthClient{}, err
	}
	if err := json.Unmarshal([]byte(uris), &c.RedirectURIs); err != nil {
		return OAuthClient{}, err
	}
	if c.CreatedAt, err = parseJobTime(created); err != nil {
		return OAuthClient{}, err
	}
	return c, nil
}

func (s *Store) CreateOAuthCode(ctx context.Context, hash string, c OAuthCode) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO oauth_codes (hash, client_id, redirect_uri, subject, name, email, scope, resource, challenge, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hash, c.ClientID, c.RedirectURI, c.Subject, c.Name, c.Email, c.Scope, c.Resource, c.Challenge, timestamp(c.ExpiresAt))
	return err
}

func (s *Store) TakeOAuthCode(ctx context.Context, hash string) (OAuthCode, error) {
	var (
		c       OAuthCode
		expires string
	)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
			DELETE FROM oauth_codes WHERE hash = ?
			RETURNING client_id, redirect_uri, subject, name, email, scope, resource, challenge, expires_at`, hash).
			Scan(&c.ClientID, &c.RedirectURI, &c.Subject, &c.Name, &c.Email, &c.Scope, &c.Resource, &c.Challenge, &expires)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthCode{}, ErrOAuthCodeNotFound
	}
	if err != nil {
		return OAuthCode{}, err
	}
	if c.ExpiresAt, err = parseJobTime(expires); err != nil {
		return OAuthCode{}, err
	}
	return c, nil
}

func (s *Store) CreateOAuthToken(ctx context.Context, hash string, t OAuthToken) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO oauth_tokens (hash, kind, client_id, subject, name, email, scope, resource, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hash, t.Kind, t.ClientID, t.Subject, t.Name, t.Email, t.Scope, t.Resource, timestamp(t.ExpiresAt), timestamp(t.CreatedAt))
	return err
}

func (s *Store) OAuthToken(ctx context.Context, hash string) (OAuthToken, error) {
	var (
		t                OAuthToken
		expires, created string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT kind, client_id, subject, name, email, scope, resource, expires_at, created_at
		FROM oauth_tokens WHERE hash = ?`, hash).
		Scan(&t.Kind, &t.ClientID, &t.Subject, &t.Name, &t.Email, &t.Scope, &t.Resource, &expires, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthToken{}, ErrOAuthTokenNotFound
	}
	if err != nil {
		return OAuthToken{}, err
	}
	if t.ExpiresAt, err = parseJobTime(expires); err != nil {
		return OAuthToken{}, err
	}
	if t.CreatedAt, err = parseJobTime(created); err != nil {
		return OAuthToken{}, err
	}
	return t, nil
}

func (s *Store) TakeOAuthToken(ctx context.Context, hash string) (OAuthToken, error) {
	var (
		t                OAuthToken
		expires, created string
	)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
			DELETE FROM oauth_tokens WHERE hash = ?
			RETURNING kind, client_id, subject, name, email, scope, resource, expires_at, created_at`, hash).
			Scan(&t.Kind, &t.ClientID, &t.Subject, &t.Name, &t.Email, &t.Scope, &t.Resource, &expires, &created)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthToken{}, ErrOAuthTokenNotFound
	}
	if err != nil {
		return OAuthToken{}, err
	}
	if t.ExpiresAt, err = parseJobTime(expires); err != nil {
		return OAuthToken{}, err
	}
	if t.CreatedAt, err = parseJobTime(created); err != nil {
		return OAuthToken{}, err
	}
	return t, nil
}

func (s *Store) DeleteOAuthToken(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE hash = ?`, hash)
	return err
}
