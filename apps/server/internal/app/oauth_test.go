package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	authpkg "git.kwkaiser.io/kwkaiser/housing/internal/auth"
	"git.kwkaiser.io/kwkaiser/housing/internal/config"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

func oauthTestApp(t *testing.T) (*App, *httptest.Server) {
	t.Helper()
	idp := newFakeIdP(t)
	a := seededApp(t)
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	o, err := authpkg.New(t.Context(), config.OIDC{Issuer: idp.URL, ClientID: testClientID, ClientSecret: "secret", PublicURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	a.OIDC = o
	return a, srv
}

func noRedirectClient(srv *httptest.Server) *http.Client {
	return &http.Client{
		Transport: srv.Client().Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func oauthDo(t *testing.T, client *http.Client, method, target string, body io.Reader, contentType string, cookie *http.Cookie) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func readJSON[T any](t *testing.T, res *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func oauthSessionCookie(t *testing.T, a *App) *http.Cookie {
	t.Helper()
	session, err := a.svc.CreateSession(t.Context(), store.Session{Subject: "user-1", Name: "Karl", Email: "karl@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: a.cookieName(sessionCookie), Value: session}
}

func TestOAuthDiscovery(t *testing.T) {
	_, srv := oauthTestApp(t)
	client := srv.Client()

	res := oauthDo(t, client, http.MethodPost, srv.URL+"/api/mcp", strings.NewReader(`{}`), "application/json", nil)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated mcp = %d", res.StatusCode)
	}
	challenge := res.Header.Get("WWW-Authenticate")
	wantMetadata := srv.URL + "/.well-known/oauth-protected-resource/api/mcp"
	if !strings.Contains(challenge, `resource_metadata="`+wantMetadata+`"`) {
		t.Errorf("WWW-Authenticate = %q, want resource_metadata %q", challenge, wantMetadata)
	}

	prm, err := oauthex.GetProtectedResourceMetadata(t.Context(), wantMetadata, srv.URL+"/api/mcp", client)
	if err != nil {
		t.Fatalf("protected resource metadata: %v", err)
	}
	if !slices.Equal(prm.AuthorizationServers, []string{srv.URL}) || !slices.Equal(prm.ScopesSupported, []string{oauthScope}) || !slices.Equal(prm.BearerMethodsSupported, []string{"header"}) {
		t.Errorf("protected resource metadata = %+v", prm)
	}

	asm, err := mcpauth.GetAuthServerMetadata(t.Context(), srv.URL, client)
	if err != nil {
		t.Fatalf("authorization server metadata: %v", err)
	}
	if asm == nil || asm.Issuer != srv.URL || asm.AuthorizationEndpoint != srv.URL+oauthAuthorizePath || asm.TokenEndpoint != srv.URL+oauthTokenPath || asm.RegistrationEndpoint != srv.URL+oauthRegisterPath || asm.RevocationEndpoint != srv.URL+oauthRevokePath {
		t.Errorf("authorization server metadata = %+v", asm)
	}
	if !slices.Contains(asm.CodeChallengeMethodsSupported, "S256") || !slices.Equal(asm.TokenEndpointAuthMethodsSupported, []string{"none"}) || !asm.AuthorizationResponseIssParameterSupported {
		t.Errorf("authorization server metadata capabilities = %+v", asm)
	}
}

func TestOAuthFlow(t *testing.T) {
	a, srv := oauthTestApp(t)
	client := noRedirectClient(srv)
	redirectURI := "http://127.0.0.1:9999/callback"

	res := oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthRegisterPath, strings.NewReader(`{"client_name":"Test MCP","redirect_uris":["`+redirectURI+`"],"token_endpoint_auth_method":"none","grant_types":["authorization_code","refresh_token"],"response_types":["code"]}`), "application/json", nil)
	if res.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("register = %d %s", res.StatusCode, b)
	}
	reg := readJSON[struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}](t, res)
	if reg.ClientID == "" || reg.ClientName != "Test MCP" || !slices.Equal(reg.RedirectURIs, []string{redirectURI}) {
		t.Fatalf("registration = %+v", reg)
	}

	if res := oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthRegisterPath, strings.NewReader(`{"redirect_uris":["http://evil.example/callback"]}`), "application/json", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad redirect uri registration = %d", res.StatusCode)
	}

	cookie := oauthSessionCookie(t, a)
	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	state := "state-1"
	resource := srv.URL + "/api/mcp"
	authParams := url.Values{
		"response_type":         {"code"},
		"client_id":             {reg.ClientID},
		"redirect_uri":          {redirectURI},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {oauthScope},
		"resource":              {resource},
	}

	res = oauthDo(t, client, http.MethodGet, srv.URL+oauthAuthorizePath+"?"+authParams.Encode(), nil, "", nil)
	if res.StatusCode != http.StatusFound || !strings.HasPrefix(res.Header.Get("Location"), "/auth/login?rd=") {
		t.Errorf("authorize without session = %d %q", res.StatusCode, res.Header.Get("Location"))
	}

	res = oauthDo(t, client, http.MethodGet, srv.URL+oauthAuthorizePath+"?"+authParams.Encode(), nil, "", cookie)
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("authorize consent page = %d %s", res.StatusCode, b)
	}
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), "Test MCP") || !strings.Contains(string(body), "127.0.0.1:9999") {
		t.Errorf("consent page missing client details:\n%s", body)
	}

	form := url.Values{}
	for k, v := range authParams {
		form[k] = v
	}
	form.Set("decision", "approve")
	res = oauthDo(t, client, http.MethodPost, srv.URL+oauthAuthorizePath, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", cookie)
	if res.StatusCode != http.StatusFound {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("authorize approve = %d %s", res.StatusCode, b)
	}
	location, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Scheme != "http" || location.Host != "127.0.0.1:9999" || location.Path != "/callback" {
		t.Fatalf("redirect = %q", location)
	}
	if location.Query().Get("state") != state || location.Query().Get("iss") != srv.URL {
		t.Errorf("redirect query = %v", location.Query())
	}
	code := location.Query().Get("code")
	if code == "" {
		t.Fatal("authorization response has no code")
	}

	tokenForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {reg.ClientID},
		"code_verifier": {verifier},
		"resource":      {resource},
	}
	res = oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthTokenPath, strings.NewReader(tokenForm.Encode()), "application/x-www-form-urlencoded", nil)
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("token exchange = %d %s", res.StatusCode, b)
	}
	tokens := readJSON[struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}](t, res)
	if tokens.AccessToken == "" || tokens.RefreshToken == "" || tokens.TokenType != "Bearer" || tokens.ExpiresIn <= 0 || tokens.Scope != oauthScope {
		t.Fatalf("tokens = %+v", tokens)
	}

	cs, err := mcpSession(t, srv, tokens.AccessToken)
	if err != nil {
		t.Fatalf("mcp with oauth token: %v", err)
	}
	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Fatalf("list tools: %v", err)
	}

	refreshForm := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokens.RefreshToken},
		"client_id":     {reg.ClientID},
		"resource":      {resource},
	}
	res = oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthTokenPath, strings.NewReader(refreshForm.Encode()), "application/x-www-form-urlencoded", nil)
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("refresh = %d %s", res.StatusCode, b)
	}
	refreshed := readJSON[struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}](t, res)
	if refreshed.AccessToken == "" || refreshed.RefreshToken == "" || refreshed.RefreshToken == tokens.RefreshToken {
		t.Fatalf("refreshed = %+v", refreshed)
	}
	res = oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthTokenPath, strings.NewReader(refreshForm.Encode()), "application/x-www-form-urlencoded", nil)
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("reused refresh token = %d", res.StatusCode)
	}

	revokeForm := url.Values{"token": {refreshed.AccessToken}, "client_id": {reg.ClientID}}
	res = oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthRevokePath, strings.NewReader(revokeForm.Encode()), "application/x-www-form-urlencoded", nil)
	if res.StatusCode != http.StatusOK {
		t.Errorf("revoke = %d", res.StatusCode)
	}
	if _, err := mcpSession(t, srv, refreshed.AccessToken); err == nil {
		t.Error("revoked access token was accepted")
	}
}

func TestOAuthWithMCPClient(t *testing.T) {
	a, srv := oauthTestApp(t)
	cookie := oauthSessionCookie(t, a)
	client := noRedirectClient(srv)
	redirectURI := "http://127.0.0.1:9999/callback"
	fetcher := func(ctx context.Context, args *mcpauth.AuthorizationArgs) (*mcpauth.AuthorizationResult, error) {
		authURL, err := url.Parse(args.URL)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, args.URL, nil)
		if err != nil {
			return nil, err
		}
		req.AddCookie(cookie)
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, &oauthFlowError{"consent page", res.StatusCode}
		}
		form := authURL.Query()
		form.Set("decision", "approve")
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+oauthAuthorizePath, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		res, err = client.Do(req)
		if err != nil {
			return nil, err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusFound {
			return nil, &oauthFlowError{"consent submit", res.StatusCode}
		}
		location, err := url.Parse(res.Header.Get("Location"))
		if err != nil {
			return nil, err
		}
		return &mcpauth.AuthorizationResult{Code: location.Query().Get("code"), State: location.Query().Get("state"), Iss: location.Query().Get("iss")}, nil
	}
	handler, err := mcpauth.NewAuthorizationCodeHandler(&mcpauth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &mcpauth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				RedirectURIs:            []string{redirectURI},
				ClientName:              "SDK test",
				GrantTypes:              []string{"authorization_code", "refresh_token"},
				ResponseTypes:           []string{"code"},
				TokenEndpointAuthMethod: "none",
			},
		},
		RedirectURL:              redirectURI,
		AuthorizationCodeFetcher: fetcher,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/api/mcp", OAuthHandler: handler}, nil)
	if err != nil {
		t.Fatalf("connect with OAuth handler: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Fatalf("list tools: %v", err)
	}
}

type oauthFlowError struct {
	stage  string
	status int
}

func (e *oauthFlowError) Error() string {
	return e.stage + " returned HTTP " + http.StatusText(e.status)
}

func TestOAuthRejectsInvalidRequests(t *testing.T) {
	_, srv := oauthTestApp(t)
	client := noRedirectClient(srv)
	redirectURI := "https://client.example/callback"

	res := oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthRegisterPath, strings.NewReader(`{"client_name":"Test","redirect_uris":["`+redirectURI+`"],"token_endpoint_auth_method":"none"}`), "application/json", nil)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("register = %d", res.StatusCode)
	}
	reg := readJSON[struct {
		ClientID string `json:"client_id"`
	}](t, res)
	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	params := url.Values{
		"response_type":         {"code"},
		"client_id":             {reg.ClientID},
		"redirect_uri":          {redirectURI},
		"state":                 {"s"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {"https://other.example/mcp"},
	}
	res = oauthDo(t, client, http.MethodGet, srv.URL+oauthAuthorizePath+"?"+params.Encode(), nil, "", nil)
	if res.StatusCode != http.StatusFound {
		t.Fatalf("authorize wrong resource = %d", res.StatusCode)
	}
	location, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Query().Get("error") != "invalid_target" || location.Query().Get("iss") != srv.URL {
		t.Errorf("wrong resource redirect = %q", location)
	}

	res = oauthDo(t, srv.Client(), http.MethodPost, srv.URL+oauthRegisterPath, strings.NewReader(`{"client_name":"Secret","redirect_uris":["`+redirectURI+`"],"token_endpoint_auth_method":"client_secret_basic"}`), "application/json", nil)
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("confidential registration = %d", res.StatusCode)
	}
}
