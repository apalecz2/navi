package mcpserver

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

// Server is the MCP endpoint and the small OAuth server claude.ai needs to
// reach it. A client that can send a header (Claude Code) uses the key
// directly; one that cannot signs in on a page that asks for the same key.
type Server struct {
	st      *store.Store
	log     *slog.Logger
	key     string
	base    string // public origin, "" to take it from the request
	mcp     http.Handler
	attempt chan struct{}
}

const (
	accessTTL  = time.Hour
	refreshTTL = 90 * 24 * time.Hour
	codeTTL    = 2 * time.Minute
	maxClients = 50
)

// New returns a Server. key is the owner's access key.
func New(ws *workspace.Service, log *slog.Logger, key, publicURL string) *Server {
	x := &srv{ws: ws, st: ws.Store(), log: log}
	server := mcp.NewServer(&mcp.Implementation{Name: "navi", Title: "Navi", Version: "1"}, &mcp.ServerOptions{Instructions: instructions})
	x.register(server)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true,
		// The bearer token is what keeps a rebound page out, and a tunnel on
		// this machine legitimately arrives over loopback with a public Host.
		DisableLocalhostProtection: true,
	})
	return &Server{st: ws.Store(), log: log, key: key, base: strings.TrimRight(publicURL, "/"), mcp: h, attempt: make(chan struct{}, 1)}
}

// Mount adds the routes.
func (s *Server) Mount(mux *http.ServeMux) {
	mux.Handle("/mcp", s.auth(s.mcp))
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		mux.HandleFunc("GET "+p, s.resource)
	}
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.metadata)
	mux.HandleFunc("POST /oauth/register", s.register)
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/authorize", s.approve)
	mux.HandleFunc("POST /oauth/token", s.token)
}

func (s *Server) origin(r *http.Request) string {
	if s.base != "" {
		return s.base
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) isKey(v string) bool {
	return s.key != "" && subtle.ConstantTimeCompare([]byte(v), []byte(s.key)) == 1
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if strings.EqualFold(scheme, "Bearer") && token != "" {
			if s.isKey(token) {
				next.ServeHTTP(w, r)
				return
			}
			if g, err := s.st.CheckGrant(r.Context(), token, "access"); err == nil && (g.Resource == "" || sameURL(g.Resource, s.origin(r)+"/mcp")) {
				next.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.origin(r)+`/.well-known/oauth-protected-resource"`)
		reply(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
	})
}

func sameURL(a, b string) bool { return strings.TrimRight(a, "/") == strings.TrimRight(b, "/") }

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, code, text string) {
	reply(w, http.StatusBadRequest, map[string]string{"error": code, "error_description": text})
}

func (s *Server) resource(w http.ResponseWriter, r *http.Request) {
	o := s.origin(r)
	reply(w, http.StatusOK, map[string]any{"resource": o + "/mcp", "authorization_servers": []string{o}, "bearer_methods_supported": []string{"header"}, "resource_name": "Navi"})
}

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	o := s.origin(r)
	reply(w, http.StatusOK, map[string]any{
		"issuer": o, "authorization_endpoint": o + "/oauth/authorize", "token_endpoint": o + "/oauth/token", "registration_endpoint": o + "/oauth/register",
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
	})
}

// allowedRedirect limits where a code can be sent to Claude itself and to a
// program on the owner's own machine. Registration is open, as the protocol
// needs, so this is what stops a stranger registering somewhere else.
func allowedRedirect(v string) bool {
	u, err := url.Parse(v)
	if err != nil || u.User != nil || u.Fragment != "" {
		return false
	}
	switch u.Hostname() {
	case "claude.ai", "claude.com":
		return u.Scheme == "https" && u.Port() == "" && u.Path == "/api/mcp/auth_callback"
	case "localhost", "127.0.0.1", "::1":
		return u.Scheme == "http"
	}
	return false
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string   `json:"client_name"`
		URIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || len(in.URIs) == 0 || len(in.URIs) > 10 {
		oauthError(w, "invalid_client_metadata", "redirect_uris is required")
		return
	}
	if slices.ContainsFunc(in.URIs, func(u string) bool { return !allowedRedirect(u) }) {
		oauthError(w, "invalid_redirect_uri", "only Claude and programs on this computer can connect")
		return
	}
	if n, err := s.st.CountOAuthClients(r.Context()); err != nil || n >= maxClients {
		oauthError(w, "invalid_client_metadata", "too many connected clients; sign them out in Navi's settings")
		return
	}
	if len(in.Name) > 80 {
		in.Name = in.Name[:80]
	}
	c := store.OAuthClient{ID: domain.NewID(), Name: cmp.Or(in.Name, "Unnamed client"), RedirectURIs: in.URIs}
	if err := s.st.PutOAuthClient(r.Context(), c); err != nil {
		s.log.Error("oauth register", "err", err)
		oauthError(w, "invalid_client_metadata", "could not register")
		return
	}
	reply(w, http.StatusCreated, map[string]any{"client_id": c.ID, "client_name": c.Name, "redirect_uris": c.RedirectURIs,
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
}

type ask struct {
	Client, ClientID, Redirect, State, Challenge, Resource, Host, Error string
}

var page = template.Must(template.New("").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Connect to Navi</title>
<style>:root{color-scheme:light dark}body{font:16px/1.5 system-ui,sans-serif;max-width:26rem;margin:12vh auto;padding:0 1.25rem}input,button{font:inherit;width:100%;box-sizing:border-box;padding:.7rem;border-radius:.5rem;border:1px solid #8888}button{margin-top:.75rem;background:#2f5bea;color:#fff;border:0;font-weight:600}.e{color:#c0392b}small{opacity:.75}</style></head><body>
<h1>Connect {{.Client}}</h1><p>It will be able to read and change everything in your workspace, including your calendar.</p>
{{if .Error}}<p class="e" role="alert">{{.Error}}</p>{{end}}
<form method="post" action="/oauth/authorize"><input type="hidden" name="client_id" value="{{.ClientID}}"><input type="hidden" name="redirect_uri" value="{{.Redirect}}"><input type="hidden" name="state" value="{{.State}}"><input type="hidden" name="code_challenge" value="{{.Challenge}}"><input type="hidden" name="resource" value="{{.Resource}}">
<label for="key">Your Navi access key</label><input id="key" name="key" type="password" autocomplete="off" autofocus required>
<button>Allow</button></form><p><small>The key is in Navi under Settings, Connect Claude. You will be sent back to {{.Host}}.</small></p></body></html>`))

// check validates an authorization request before anything is shown. A request
// that fails is never redirected: its redirect address is what is in doubt.
func (s *Server) check(r *http.Request, v url.Values) (ask, string) {
	c, err := s.st.GetOAuthClient(r.Context(), v.Get("client_id"))
	if err != nil {
		return ask{}, "This connection is not known here. Remove it in Claude and add it again."
	}
	a := ask{Client: c.Name, ClientID: c.ID, Redirect: v.Get("redirect_uri"), State: v.Get("state"), Challenge: v.Get("code_challenge"), Resource: v.Get("resource")}
	u, err := url.Parse(a.Redirect)
	if err != nil || !allowedRedirect(a.Redirect) || !slices.ContainsFunc(c.RedirectURIs, func(reg string) bool { return matches(reg, u) }) {
		return ask{}, "The return address does not match the one that was registered."
	}
	if len(a.Challenge) < 43 {
		return ask{}, "The request is missing its PKCE challenge."
	}
	if a.Resource != "" && !sameURL(a.Resource, s.origin(r)+"/mcp") && !sameURL(a.Resource, s.origin(r)) {
		return ask{}, "The request is for a different server."
	}
	a.Host = u.Host
	return a, ""
}

// matches compares exactly, except that a program on this computer may pick a
// new port each time, as RFC 8252 allows.
func matches(registered string, u *url.URL) bool {
	reg, err := url.Parse(registered)
	if err != nil {
		return false
	}
	if reg.Scheme == "http" {
		return reg.Hostname() == u.Hostname() && reg.Path == u.Path && u.Scheme == "http"
	}
	return registered == u.String()
}

func show(w http.ResponseWriter, status int, a ask) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = page.Execute(w, a)
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	a, bad := s.check(r, q)
	if bad == "" && (q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256") {
		bad = "The request is not one Navi understands."
	}
	if bad != "" {
		http.Error(w, bad, http.StatusBadRequest)
		return
	}
	show(w, http.StatusOK, a)
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	a, bad := s.check(r, r.PostForm)
	if bad != "" {
		http.Error(w, bad, http.StatusBadRequest)
		return
	}
	if !s.isKey(strings.TrimSpace(r.PostForm.Get("key"))) {
		// One wrong guess at a time, a second each.
		s.attempt <- struct{}{}
		time.Sleep(time.Second)
		<-s.attempt
		a.Error = "That key is not right."
		show(w, http.StatusForbidden, a)
		return
	}
	code := newToken()
	if err := s.st.PutGrant(r.Context(), code, store.OAuthGrant{Kind: "code", ClientID: a.ClientID, RedirectURI: a.Redirect, Challenge: a.Challenge, Resource: resourceOf(a.Resource, s.origin(r)), ExpiresAt: time.Now().Add(codeTTL)}); err != nil {
		s.log.Error("oauth approve", "err", err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	u, _ := url.Parse(a.Redirect)
	q := u.Query()
	q.Set("code", code)
	if a.State != "" {
		q.Set("state", a.State)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// resourceOf normalises a client that names the origin rather than /mcp.
func resourceOf(v, origin string) string {
	if v == "" || sameURL(v, origin) {
		return origin + "/mcp"
	}
	return v
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, "invalid_request", "unreadable form")
		return
	}
	f := r.PostForm
	var g store.OAuthGrant
	var err error
	switch f.Get("grant_type") {
	case "authorization_code":
		if g, err = s.st.TakeGrant(r.Context(), f.Get("code"), "code"); err == nil {
			sum := sha256.Sum256([]byte(f.Get("code_verifier")))
			if g.ClientID != f.Get("client_id") || g.RedirectURI != f.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(sum[:]) != g.Challenge {
				err = store.ErrNotFound
			}
		}
	case "refresh_token":
		if g, err = s.st.TakeGrant(r.Context(), f.Get("refresh_token"), "refresh"); err == nil && g.ClientID != f.Get("client_id") {
			err = store.ErrNotFound
		}
	default:
		oauthError(w, "unsupported_grant_type", "")
		return
	}
	if err != nil {
		oauthError(w, "invalid_grant", "that code or token is not valid any more")
		return
	}
	access, refresh, err := s.issue(r.Context(), g)
	if err != nil {
		s.log.Error("oauth token", "err", err)
		reply(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	reply(w, http.StatusOK, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(accessTTL.Seconds()), "refresh_token": refresh})
}

func (s *Server) issue(ctx context.Context, g store.OAuthGrant) (access, refresh string, err error) {
	access, refresh = newToken(), newToken()
	n := store.OAuthGrant{Kind: "access", ClientID: g.ClientID, Resource: g.Resource, ExpiresAt: time.Now().Add(accessTTL)}
	if err = s.st.PutGrant(ctx, access, n); err != nil {
		return
	}
	n.Kind, n.ExpiresAt = "refresh", time.Now().Add(refreshTTL)
	return access, refresh, s.st.PutGrant(ctx, refresh, n)
}
