package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/service"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

const (
	oauthProtectedResourcePath   = "/.well-known/oauth-protected-resource"
	oauthAuthorizationServerPath = "/.well-known/oauth-authorization-server"
	oauthRegisterPath            = "/oauth/register"
	oauthAuthorizePath           = "/oauth/authorize"
	oauthTokenPath               = "/oauth/token"
	oauthRevokePath              = "/oauth/revoke"
	oauthScope                   = service.OAuthScope
	oauthBodyLimit               = 1 << 16
)

var oauthConsentPage = template.Must(template.New("oauth_consent").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize housing</title>
<style>
body{font-family:system-ui,sans-serif;max-width:36rem;margin:3rem auto;padding:0 1rem;line-height:1.5;color:#111;background:#fff}
.card{border:1px solid #ddd;border-radius:.75rem;padding:1.5rem}
button{font:inherit;padding:.5rem 1rem;border-radius:.45rem;border:1px solid #999;background:#fff;cursor:pointer;margin-right:.5rem}
button.primary{background:#111;color:#fff;border-color:#111}
.hint{color:#555;font-size:.9rem}
code{overflow-wrap:anywhere}
</style>
</head>
<body>
<div class="card">
<h1>Authorize {{.ClientName}}</h1>
<p>{{.ClientName}} wants to access your housing account.</p>
<p>It will be redirected to <code>{{.RedirectHost}}</code>.</p>
<ul>
<li>Read your collections, listings, jobs and profiles</li>
<li>Queue runs and change collections and profiles</li>
</ul>
<p>Signed in as {{.Name}}{{if .Email}} ({{.Email}}){{end}}.</p>
<form method="post" action="/oauth/authorize">
<input type="hidden" name="response_type" value="code">
<input type="hidden" name="client_id" value="{{.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
<input type="hidden" name="state" value="{{.State}}">
<input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
<input type="hidden" name="code_challenge_method" value="S256">
<input type="hidden" name="scope" value="{{.Scope}}">
<input type="hidden" name="resource" value="{{.Resource}}">
<button class="primary" type="submit" name="decision" value="approve">Allow</button>
<button type="submit" name="decision" value="deny">Deny</button>
</form>
<p class="hint">Only allow this if you started this request from your MCP client.</p>
</div>
</body>
</html>
`))

type oauthAuthorizeRequest struct {
	ClientID            string
	RedirectURI         string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Scope               string
	Resource            string
	ResponseType        string
}

type oauthConsentData struct {
	ClientName    string
	ClientID      string
	RedirectURI   string
	RedirectHost  string
	State         string
	CodeChallenge string
	Scope         string
	Resource      string
	Name          string
	Email         string
}

type oauthRegistrationRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	Scope                   string   `json:"scope"`
}

type oauthServerMetadata struct {
	Issuer                                     string   `json:"issuer"`
	AuthorizationEndpoint                      string   `json:"authorization_endpoint"`
	TokenEndpoint                              string   `json:"token_endpoint"`
	RegistrationEndpoint                       string   `json:"registration_endpoint"`
	RevocationEndpoint                         string   `json:"revocation_endpoint"`
	ScopesSupported                            []string `json:"scopes_supported"`
	ResponseTypesSupported                     []string `json:"response_types_supported"`
	GrantTypesSupported                        []string `json:"grant_types_supported"`
	TokenEndpointAuthMethodsSupported          []string `json:"token_endpoint_auth_methods_supported"`
	CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported"`
	AuthorizationResponseIssParameterSupported bool     `json:"authorization_response_iss_parameter_supported"`
}

type oauthProtectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name,omitempty"`
}

func (a *App) oauthBaseURL() string {
	if a.OIDC == nil {
		return ""
	}
	return a.OIDC.PublicURL()
}

func (a *App) oauthResource() string {
	return a.oauthBaseURL() + mcpPath
}

func (a *App) oauthMetadataURL() string {
	return a.oauthBaseURL() + oauthProtectedResourcePath + "/api/mcp"
}

func (a *App) oauthProtectedResource(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if a.OIDC == nil {
		a.notFound(w, r)
		return
	}
	base := a.oauthBaseURL()
	resource := base
	if r.URL.Path == oauthProtectedResourcePath+"/api/mcp" {
		resource = base + mcpPath
	}
	writeOAuthJSON(w, http.StatusOK, oauthProtectedResourceMetadata{
		Resource:               resource,
		AuthorizationServers:   []string{base},
		ScopesSupported:        []string{oauthScope},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "housing MCP",
	})
}

func (a *App) oauthAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if a.OIDC == nil {
		a.notFound(w, r)
		return
	}
	base := a.oauthBaseURL()
	writeOAuthJSON(w, http.StatusOK, oauthServerMetadata{
		Issuer:                                     base,
		AuthorizationEndpoint:                      base + oauthAuthorizePath,
		TokenEndpoint:                              base + oauthTokenPath,
		RegistrationEndpoint:                       base + oauthRegisterPath,
		RevocationEndpoint:                         base + oauthRevokePath,
		ScopesSupported:                            []string{oauthScope},
		ResponseTypesSupported:                     []string{"code"},
		GrantTypesSupported:                        []string{"authorization_code", "refresh_token"},
		TokenEndpointAuthMethodsSupported:          []string{"none"},
		CodeChallengeMethodsSupported:              []string{"S256"},
		AuthorizationResponseIssParameterSupported: true,
	})
}

func (a *App) oauthRegister(w http.ResponseWriter, r *http.Request) {
	if a.OIDC == nil {
		a.notFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, oauthBodyLimit)
	var in oauthRegistrationRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "request body must be valid JSON")
		return
	}
	if in.TokenEndpointAuthMethod == "" {
		in.TokenEndpointAuthMethod = "none"
	}
	if in.TokenEndpointAuthMethod != "none" {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "only public clients using token_endpoint_auth_method none are supported")
		return
	}
	redirects, err := validOAuthRedirectURIs(in.RedirectURIs)
	if err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
		return
	}
	if len(in.GrantTypes) > 0 {
		for _, g := range in.GrantTypes {
			if g != "authorization_code" && g != "refresh_token" {
				oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported grant_type "+g)
				return
			}
		}
		if !slices.Contains(in.GrantTypes, "authorization_code") {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "authorization_code grant_type is required")
			return
		}
	}
	if len(in.ResponseTypes) > 0 {
		for _, rt := range in.ResponseTypes {
			if rt != "code" {
				oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported response_type "+rt)
				return
			}
		}
	}
	name := strings.TrimSpace(in.ClientName)
	if name == "" {
		name = "MCP client"
	}
	if len(name) > 200 {
		name = name[:200]
	}
	clientID, err := a.svc.CreateOAuthClient(r.Context(), store.OAuthClient{Name: name, RedirectURIs: redirects})
	if err != nil {
		a.log.ErrorContext(r.Context(), "register oauth client", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "could not register client")
		return
	}
	writeOAuthJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  clientID,
		"client_id_issued_at":        a.now().Unix(),
		"client_name":                name,
		"redirect_uris":              redirects,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"scope":                      oauthScope,
	})
}

func (a *App) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	if a.OIDC == nil {
		a.notFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		if crossOrigin.Check(r) != nil {
			http.Error(w, "cross-site request rejected", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, oauthBodyLimit)
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	q := r.Form
	req := oauthAuthorizeRequest{
		ClientID:            q.Get("client_id"),
		RedirectURI:         q.Get("redirect_uri"),
		State:               q.Get("state"),
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"),
		Scope:               q.Get("scope"),
		Resource:            q.Get("resource"),
		ResponseType:        q.Get("response_type"),
	}
	client, ok, err := a.svc.OAuthClient(r.Context(), req.ClientID)
	if err != nil {
		a.log.ErrorContext(r.Context(), "oauth client", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !ok || !slices.Contains(client.RedirectURIs, req.RedirectURI) {
		http.Error(w, "invalid client or redirect_uri", http.StatusBadRequest)
		return
	}
	fail := func(code, desc string) {
		a.oauthRedirectError(w, r, req.RedirectURI, req.State, code, desc)
	}
	if req.ResponseType != "code" {
		fail("invalid_request", "response_type must be code")
		return
	}
	if req.CodeChallengeMethod != "S256" || !validChallenge(req.CodeChallenge) {
		fail("invalid_request", "PKCE S256 code_challenge is required")
		return
	}
	if req.Resource != "" && strings.TrimSuffix(req.Resource, "/") != strings.TrimSuffix(a.oauthResource(), "/") {
		fail("invalid_target", "resource is not this MCP server")
		return
	}
	if r.Method == http.MethodGet {
		session, ok, err := a.sessionFromRequest(r)
		if err != nil {
			a.log.ErrorContext(r.Context(), "oauth session", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !ok {
			http.Redirect(w, r, "/auth/login?rd="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			return
		}
		host := req.RedirectURI
		if u, err := url.Parse(req.RedirectURI); err == nil && u.Host != "" {
			host = u.Host
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Frame-Options", "DENY")
		oauthConsentPage.Execute(w, oauthConsentData{
			ClientName: client.Name, ClientID: req.ClientID, RedirectURI: req.RedirectURI, RedirectHost: host,
			State: req.State, CodeChallenge: req.CodeChallenge, Scope: oauthScope, Resource: a.oauthResource(),
			Name: session.Name, Email: session.Email,
		})
		return
	}
	session, ok, err := a.sessionFromRequest(r)
	if err != nil {
		a.log.ErrorContext(r.Context(), "oauth session", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "not signed in", http.StatusUnauthorized)
		return
	}
	if q.Get("decision") != "approve" {
		fail("access_denied", "the user denied the request")
		return
	}
	code, err := a.svc.CreateOAuthCode(r.Context(), store.OAuthCode{
		ClientID: req.ClientID, RedirectURI: req.RedirectURI, Subject: session.Subject, Name: session.Name, Email: session.Email,
		Scope: oauthScope, Resource: a.oauthResource(), Challenge: req.CodeChallenge,
	})
	if err != nil {
		a.log.ErrorContext(r.Context(), "oauth code", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	a.oauthRedirect(w, r, req.RedirectURI, req.State, code)
}

func (a *App) oauthToken(w http.ResponseWriter, r *http.Request) {
	if a.OIDC == nil {
		a.notFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, oauthBodyLimit)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	q := r.Form
	clientID := q.Get("client_id")
	_, ok, err := a.svc.OAuthClient(r.Context(), clientID)
	if err != nil {
		a.log.ErrorContext(r.Context(), "oauth client", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	if !ok {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "unknown client")
		return
	}
	resource := q.Get("resource")
	if resource != "" && strings.TrimSuffix(resource, "/") != strings.TrimSuffix(a.oauthResource(), "/") {
		oauthError(w, http.StatusBadRequest, "invalid_target", "resource is not this MCP server")
		return
	}
	switch q.Get("grant_type") {
	case "authorization_code":
		code, ok, err := a.svc.RedeemOAuthCode(r.Context(), q.Get("code"), clientID, q.Get("redirect_uri"), q.Get("code_verifier"))
		if err != nil {
			a.log.ErrorContext(r.Context(), "oauth redeem", "err", err)
			oauthError(w, http.StatusInternalServerError, "server_error", "internal error")
			return
		}
		if !ok {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired authorization code")
			return
		}
		if resource != "" && strings.TrimSuffix(resource, "/") != strings.TrimSuffix(code.Resource, "/") {
			oauthError(w, http.StatusBadRequest, "invalid_target", "resource does not match grant")
			return
		}
		access, refresh, err := a.svc.IssueOAuthTokens(r.Context(), code)
		if err != nil {
			a.log.ErrorContext(r.Context(), "oauth issue", "err", err)
			oauthError(w, http.StatusInternalServerError, "server_error", "internal error")
			return
		}
		writeOAuthToken(w, access, refresh, code.Scope)
	case "refresh_token":
		access, refresh, scope, ok, err := a.svc.RefreshOAuthTokens(r.Context(), q.Get("refresh_token"), clientID, resource)
		if err != nil {
			a.log.ErrorContext(r.Context(), "oauth refresh", "err", err)
			oauthError(w, http.StatusInternalServerError, "server_error", "internal error")
			return
		}
		if !ok {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired refresh token")
			return
		}
		writeOAuthToken(w, access, refresh, scope)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "unsupported grant type")
	}
}

func (a *App) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	if a.OIDC == nil {
		a.notFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, oauthBodyLimit)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
		return
	}
	if err := a.svc.RevokeOAuthToken(r.Context(), r.Form.Get("token"), r.Form.Get("client_id")); err != nil {
		a.log.ErrorContext(r.Context(), "oauth revoke", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (a *App) requireMCPAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.NoAuth {
			next.ServeHTTP(w, r)
			return
		}
		meta := a.oauthMetadataURL()
		challenge := func(w http.ResponseWriter, code string) {
			value := fmt.Sprintf("Bearer resource_metadata=%q", meta)
			if code != "" {
				value += fmt.Sprintf(", error=%q", code)
			}
			w.Header().Set("WWW-Authenticate", value)
			http.Error(w, "an access token is required", http.StatusUnauthorized)
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			challenge(w, "")
			return
		}
		tok, ok, err := a.svc.OAuthAccessToken(r.Context(), token)
		if err != nil {
			a.log.ErrorContext(r.Context(), "mcp auth", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !ok || tok.Scope != oauthScope || tok.Resource != a.oauthResource() {
			challenge(w, "invalid_token")
			return
		}
		u := APIUser{Auth: "token", Name: tok.Name, Email: tok.Email}
		r = r.WithContext(context.WithValue(r.Context(), userKey{}, u))
		next.ServeHTTP(w, r)
	})
}

func (a *App) sessionFromRequest(r *http.Request) (store.Session, bool, error) {
	c, err := r.Cookie(a.cookieName(sessionCookie))
	if err != nil {
		return store.Session{}, false, nil
	}
	s, ok, err := a.svc.Session(r.Context(), c.Value)
	return s, ok, err
}

func (a *App) oauthRedirect(w http.ResponseWriter, r *http.Request, redirectURI, state, code string) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	q := u.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", a.oauthBaseURL())
	u.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (a *App) oauthRedirectError(w http.ResponseWriter, r *http.Request, redirectURI, state, code, description string) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	q := u.Query()
	q.Set("error", code)
	q.Set("error_description", description)
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", a.oauthBaseURL())
	u.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func validOAuthRedirectURIs(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("redirect_uris must contain at least one URI")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		if value == "" || len(value) > 2048 {
			return nil, errors.New("redirect_uris contains an invalid URI")
		}
		u, err := url.Parse(value)
		if err != nil || u.Scheme == "" || u.Host == "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("redirect_uri %q is not valid", value)
		}
		if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
			return nil, fmt.Errorf("redirect_uri %q must use https, or http on a loopback host", value)
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out, nil
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func writeOAuthToken(w http.ResponseWriter, access, refresh, scope string) {
	writeOAuthJSON(w, http.StatusOK, struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token,omitempty"`
		Scope        string `json:"scope,omitempty"`
	}{
		AccessToken:  access,
		TokenType:    "Bearer",
		ExpiresIn:    int64(service.OAuthAccessTTL / time.Second),
		RefreshToken: refresh,
		Scope:        scope,
	})
}

func writeOAuthJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code, description string) {
	writeOAuthJSON(w, status, struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description,omitempty"`
	}{Error: code, ErrorDescription: description})
}
