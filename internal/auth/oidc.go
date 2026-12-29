package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
)

// Single sign-on (OpenID Connect): apps such as the photo album redirect to YesNAS to log in, then return with the identity, so no separate account is needed.

const (
	clientsKey = "oidc_clients"
	signKey    = "oidc_key"
	codeLife   = time.Minute
	tokenLife  = time.Hour
	ssoSource  = "Single sign-on"
)

// Client is an app that can log in with a YesNAS account.
type Client struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Secret    string   `json:"secret,omitempty"` // SHA-256 of the secret; not given to the web page
	Redirects []string `json:"redirects"`        // addresses it may return to after login; a bare path (/apps/x/callback) is that path on the YesNAS site in use
	Groups    []string `json:"groups"`           // which groups may use it; when this and Users are both empty, all users may
	Users     []int64  `json:"users"`            // users individually allowed
	Created   int64    `json:"created"`
}

type grant struct {
	client, redirect, nonce, challenge, method, issuer string
	user                                               int64
	name, role                                         string
	at                                                 time.Time
}

type access struct {
	user       int64
	name, role string
	expires    time.Time
}

type provider struct {
	mu     sync.Mutex
	codes  map[string]grant
	tokens map[string]access
	key    *rsa.PrivateKey
}

// GroupsOf returns the user's self-made groups, as ID to name.
type GroupsOf func(id int64) map[string]string

func (s *Service) ssoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/openid-configuration", s.discovery)
	mux.HandleFunc("GET /oidc/jwks", s.jwks)
	mux.HandleFunc("GET /oidc/authorize", s.authorize)
	mux.HandleFunc("POST /oidc/token", s.token)
	mux.HandleFunc("GET /oidc/userinfo", s.userinfo)
	mux.HandleFunc("POST /oidc/userinfo", s.userinfo)

	// management apps: the path is not in the feature table, so only admins can use it
	mux.HandleFunc("GET /api/v1/oidc/clients", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.clients(r.Context())
		if err != nil {
			unavailable(w, err)
			return
		}
		for i := range list {
			list[i].Secret = ""
		}
		httpx.JSON(w, map[string]any{"clients": list, "issuer": issuer(r)})
	})
	mux.HandleFunc("POST /api/v1/oidc/clients", func(w http.ResponseWriter, r *http.Request) {
		s.saveClient(w, r, "")
	})
	mux.HandleFunc("PUT /api/v1/oidc/clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.saveClient(w, r, r.PathValue("id"))
	})
	mux.HandleFunc("POST /api/v1/oidc/clients/{id}/secret", func(w http.ResponseWriter, r *http.Request) {
		secret := rand.Text()
		name, err := s.editClient(r.Context(), r.PathValue("id"), func(c *Client) error { c.Secret = hash(secret); return nil })
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.rec.Record(events.Info, ssoSource, fmt.Sprintf("Regenerated the secret for %s", name))
		httpx.JSON(w, map[string]string{"secret": secret})
	})
	mux.HandleFunc("DELETE /api/v1/oidc/clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.clients(r.Context())
		if err != nil {
			unavailable(w, err)
			return
		}
		i := slices.IndexFunc(list, func(c Client) bool { return c.ID == r.PathValue("id") })
		if i < 0 {
			httpx.Fail(w, http.StatusNotFound, "App not found. Refresh the page.")
			return
		}
		name := list[i].Name
		if err := s.prefs.Save(r.Context(), clientsKey, slices.Delete(list, i, i+1)); err != nil {
			unavailable(w, err)
			return
		}
		s.rec.Record(events.Info, ssoSource, "Deleted app "+name)
		httpx.JSON(w, map[string]bool{"ok": true})
	})
}

func (s *Service) clients(ctx context.Context) ([]Client, error) {
	list := []Client{}
	err := s.prefs.Load(ctx, clientsKey, &list)
	return list, err
}

type clientForm struct {
	Name      string   `json:"name"`
	Redirects []string `json:"redirects"`
	Groups    []string `json:"groups"`
	Users     []int64  `json:"users"`
}

func (f *clientForm) check() error {
	f.Name = strings.TrimSpace(f.Name)
	if n := utf8.RuneCountInString(f.Name); n == 0 || n > 30 {
		return errors.New("Name must be 1–30 characters")
	}
	var out []string
	for _, u := range f.Redirects {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		p, err := url.Parse(u)
		path := strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") // the same path on whichever YesNAS address is used
		if err != nil || p.Fragment != "" || !path && (p.Scheme == "" || (p.Scheme == "http" || p.Scheme == "https") && p.Host == "") {
			return errors.New("Invalid redirect URL: " + u)
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	if len(out) == 0 || len(out) > 10 {
		return errors.New("Enter 1–10 redirect URLs")
	}
	f.Redirects = out
	if f.Groups == nil {
		f.Groups = []string{}
	}
	if f.Users == nil {
		f.Users = []int64{}
	}
	return nil
}

func (s *Service) saveClient(w http.ResponseWriter, r *http.Request, id string) {
	var f clientForm
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&f); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if err := f.check(); err != nil {
		httpx.Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if id != "" {
		if _, err := s.editClient(r.Context(), id, func(c *Client) error {
			c.Name, c.Redirects, c.Groups, c.Users = f.Name, f.Redirects, f.Groups, f.Users
			return nil
		}); err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		s.rec.Record(events.Info, ssoSource, "Edited app "+f.Name)
		httpx.JSON(w, map[string]bool{"ok": true})
		return
	}
	list, err := s.clients(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	secret := rand.Text()
	c := Client{ID: strings.ToLower(rand.Text()[:16]), Name: f.Name, Secret: hash(secret), Redirects: f.Redirects, Groups: f.Groups, Users: f.Users, Created: time.Now().Unix()}
	if err := s.prefs.Save(r.Context(), clientsKey, append(list, c)); err != nil {
		unavailable(w, err)
		return
	}
	s.rec.Record(events.Info, ssoSource, "Added app "+f.Name)
	httpx.JSON(w, map[string]string{"id": c.ID, "secret": secret})
}

// returns says whether the app may be sent back to this address. site is the YesNAS address the person is using,
// which a redirect given as a bare path stays on.
func (c Client) returns(to, site string) bool {
	return slices.ContainsFunc(c.Redirects, func(u string) bool {
		if strings.HasPrefix(u, "/") {
			return !strings.HasPrefix(u, "//") && site+u == to
		}
		return u == to
	})
}

// AddClient registers an app for single sign-on that every user may use, and returns its ID and secret.
// The secret is only known now; YesNAS keeps a hash of it.
func (s *Service) AddClient(ctx context.Context, name string, redirects []string) (id, secret string, err error) {
	f := clientForm{Name: name, Redirects: redirects}
	if err := f.check(); err != nil {
		return "", "", err
	}
	list, err := s.clients(ctx)
	if err != nil {
		return "", "", err
	}
	secret = rand.Text()
	c := Client{ID: strings.ToLower(rand.Text()[:16]), Name: f.Name, Secret: hash(secret), Redirects: f.Redirects, Groups: f.Groups, Users: f.Users, Created: time.Now().Unix()}
	if err := s.prefs.Save(ctx, clientsKey, append(list, c)); err != nil {
		return "", "", err
	}
	s.rec.Record(events.Info, ssoSource, "Added app "+f.Name)
	return c.ID, secret, nil
}

func (s *Service) editClient(ctx context.Context, id string, edit func(*Client) error) (string, error) {
	list, err := s.clients(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(c Client) bool { return c.ID == id })
	if i < 0 {
		return "", errors.New("App not found. Refresh the page.")
	}
	if err := edit(&list[i]); err != nil {
		return "", err
	}
	return list[i].Name, s.prefs.Save(ctx, clientsKey, list)
}

func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// issuer is the YesNAS address the app sees; when passing through the local reverse proxy, it uses the address the proxy forwards.
func issuer(r *http.Request) string {
	scheme, host := "http", r.Host
	if r.TLS != nil {
		scheme = "https"
	}
	if ip, _, _ := net.SplitHostPort(r.RemoteAddr); net.ParseIP(ip) != nil && net.ParseIP(ip).IsLoopback() {
		if p := r.Header.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
			scheme = p
		}
		if h := r.Header.Get("X-Forwarded-Host"); h != "" {
			host = h
		}
	}
	return scheme + "://" + host
}

func (s *Service) discovery(w http.ResponseWriter, r *http.Request) {
	iss := issuer(r)
	httpx.JSON(w, map[string]any{
		"issuer":                                iss,
		"authorization_endpoint":                iss + "/oidc/authorize",
		"token_endpoint":                        iss + "/oidc/token",
		"userinfo_endpoint":                     iss + "/oidc/userinfo",
		"jwks_uri":                              iss + "/oidc/jwks",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"scopes_supported":                      []string{"openid", "profile", "email", "groups"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":      []string{"S256", "plain"},
		"claims_supported":                      []string{"sub", "name", "preferred_username", "email", "email_verified", "groups", "role"},
	})
}

// signer is the key used for signing, generated and saved on first use.
func (s *Service) signer(ctx context.Context) (*rsa.PrivateKey, error) {
	s.op.mu.Lock()
	defer s.op.mu.Unlock()
	if s.op.key != nil {
		return s.op.key, nil
	}
	var text string
	if err := s.prefs.Load(ctx, signKey, &text); err != nil {
		return nil, err
	}
	if b, _ := pem.Decode([]byte(text)); b != nil {
		if k, err := x509.ParsePKCS1PrivateKey(b.Bytes); err == nil {
			s.op.key = k
			return k, nil
		}
	}
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	text = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	if err := s.prefs.Save(ctx, signKey, text); err != nil {
		return nil, err
	}
	s.op.key = k
	return k, nil
}

var b64 = base64.RawURLEncoding

func kid(k *rsa.PublicKey) string {
	sum := sha256.Sum256(k.N.Bytes())
	return b64.EncodeToString(sum[:8])
}

func (s *Service) jwks(w http.ResponseWriter, r *http.Request) {
	k, err := s.signer(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	pub := &k.PublicKey
	httpx.JSON(w, map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid(pub),
		"n": b64.EncodeToString(pub.N.Bytes()),
		"e": b64.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

func sign(k *rsa.PrivateKey, claims map[string]any) (string, error) {
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid(&k.PublicKey)})
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	text := b64.EncodeToString(head) + "." + b64.EncodeToString(body)
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return text + "." + b64.EncodeToString(sig), nil
}

// authorize is where apps send the user: if not logged in, go to the login page first; if logged in, return to the app with a one-time code.
func (s *Service) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.clients(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	i := slices.IndexFunc(list, func(c Client) bool { return c.ID == q.Get("client_id") })
	if i < 0 || !list[i].returns(q.Get("redirect_uri"), issuer(r)) {
		// if the callback address doesn't match, don't redirect back, so it can't be used to trick people
		http.Error(w, i18n.R(r, "This app isn't registered in YesNAS, or its redirect URL doesn't match. Check it in YesNAS under System → Users → Single sign-on."), http.StatusBadRequest)
		return
	}
	c := list[i]
	back := func(v url.Values) {
		if st := q.Get("state"); st != "" {
			v.Set("state", st)
		}
		u, _ := url.Parse(q.Get("redirect_uri")) // one of the client's own, checked above
		old := u.Query()
		for k, x := range v {
			old[k] = x
		}
		u.RawQuery = old.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	}
	fail := func(code, desc string) { back(url.Values{"error": {code}, "error_description": {i18n.R(r, desc)}}) }
	method := q.Get("code_challenge_method")
	switch {
	case q.Get("response_type") != "code":
		fail("unsupported_response_type", "Only code is supported")
		return
	case !slices.Contains(strings.Fields(q.Get("scope")), "openid"):
		fail("invalid_scope", "openid is required")
		return
	case q.Get("code_challenge") != "" && method != "" && method != "S256" && method != "plain":
		fail("invalid_request", "Unsupported code_challenge_method")
		return
	}
	got, err := s.lookup(r)
	if err != nil {
		unavailable(w, err)
		return
	}
	if got.name == "" || time.Now().After(got.expires) {
		if q.Get("prompt") == "none" {
			fail("login_required", "Not signed in")
			return
		}
		next := r.URL.Query()
		next.Del("prompt")
		http.Redirect(w, r, "/?oidc="+url.QueryEscape("/oidc/authorize?"+next.Encode()), http.StatusFound)
		return
	}
	if !got.perm.Remote && !inside(r.Context(), visitor(r)) {
		fail("access_denied", "This account can only sign in from the local network")
		return
	}
	if !MayApp(got.role, got.perm, appOf(q.Get("redirect_uri"))) {
		s.rec.Record(events.Warn, ssoSource, fmt.Sprintf("%s doesn't have permission to use %s", got.name, c.Name))
		fail("access_denied", got.name+" doesn't have permission to use this app")
		return
	}
	if got.role != Admin && len(c.Groups)+len(c.Users) > 0 && !slices.Contains(c.Users, got.id) {
		mine := map[string]string{}
		if s.GroupsOf != nil {
			mine = s.GroupsOf(got.id)
		}
		if !slices.ContainsFunc(c.Groups, func(g string) bool { _, ok := mine[g]; return ok }) {
			s.rec.Record(events.Warn, ssoSource, fmt.Sprintf("%s doesn't have permission to use %s", got.name, c.Name))
			fail("access_denied", got.name+" doesn't have permission to use this app")
			return
		}
	}
	code := rand.Text()
	s.op.mu.Lock()
	if s.op.codes == nil {
		s.op.codes, s.op.tokens = map[string]grant{}, map[string]access{}
	}
	now := time.Now()
	for k, g := range s.op.codes {
		if now.Sub(g.at) > codeLife {
			delete(s.op.codes, k)
		}
	}
	s.op.codes[code] = grant{client: c.ID, redirect: q.Get("redirect_uri"), nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), method: cmpOr(method, "plain"), issuer: issuer(r), user: got.id, name: got.name, role: got.role, at: now}
	s.op.mu.Unlock()
	done := events.Acting(got.name)
	s.rec.Record(events.Info, ssoSource, fmt.Sprintf("%s signed in to %s", got.name, c.Name))
	done()
	back(url.Values{"code": {code}})
}

// appOf is the embedded app a return address belongs to (/apps/<id>/…), empty for an app that runs elsewhere.
func appOf(redirect string) string {
	u, err := url.Parse(redirect)
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(u.Path, "/apps/")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, "/")
	return id
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func tokenFail(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": desc})
}

// token is called by the app's server: it exchanges the one-time code for an identity token.
func (s *Service) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		tokenFail(w, http.StatusBadRequest, "invalid_request", i18n.R(r, "Invalid request"))
		return
	}
	id, secret, ok := r.BasicAuth()
	if ok {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	list, err := s.clients(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	i := slices.IndexFunc(list, func(c Client) bool { return c.ID == id })
	if i < 0 || subtle.ConstantTimeCompare([]byte(hash(secret)), []byte(list[i].Secret)) != 1 {
		tokenFail(w, http.StatusUnauthorized, "invalid_client", i18n.R(r, "Incorrect client ID or secret"))
		return
	}
	if r.PostForm.Get("grant_type") != "authorization_code" {
		tokenFail(w, http.StatusBadRequest, "unsupported_grant_type", i18n.R(r, "Only authorization_code is supported"))
		return
	}
	s.op.mu.Lock()
	g, found := s.op.codes[r.PostForm.Get("code")]
	delete(s.op.codes, r.PostForm.Get("code")) // can be used only once
	s.op.mu.Unlock()
	switch {
	case !found || time.Since(g.at) > codeLife || g.client != id:
		tokenFail(w, http.StatusBadRequest, "invalid_grant", i18n.R(r, "The code is invalid or has expired"))
		return
	case g.redirect != r.PostForm.Get("redirect_uri"):
		tokenFail(w, http.StatusBadRequest, "invalid_grant", i18n.R(r, "The redirect URL doesn't match"))
		return
	case g.challenge != "" && !pkce(g, r.PostForm.Get("code_verifier")):
		tokenFail(w, http.StatusBadRequest, "invalid_grant", i18n.R(r, "Invalid code_verifier"))
		return
	}
	k, err := s.signer(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	now := time.Now()
	claims := s.claims(g.user, g.name, g.role)
	claims["iss"], claims["aud"], claims["iat"], claims["exp"], claims["auth_time"] = g.issuer, id, now.Unix(), now.Add(tokenLife).Unix(), g.at.Unix()
	if g.nonce != "" {
		claims["nonce"] = g.nonce
	}
	idToken, err := sign(k, claims)
	if err != nil {
		unavailable(w, err)
		return
	}
	at := rand.Text()
	s.op.mu.Lock()
	for t, a := range s.op.tokens {
		if now.After(a.expires) {
			delete(s.op.tokens, t)
		}
	}
	s.op.tokens[hash(at)] = access{user: g.user, name: g.name, role: g.role, expires: now.Add(tokenLife)}
	s.op.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": int(tokenLife.Seconds()), "id_token": idToken, "scope": "openid profile email groups"})
}

func pkce(g grant, verifier string) bool {
	if g.method == "S256" {
		sum := sha256.Sum256([]byte(verifier))
		verifier = b64.EncodeToString(sum[:])
	}
	return verifier != "" && subtle.ConstantTimeCompare([]byte(verifier), []byte(g.challenge)) == 1
}

func (s *Service) userinfo(w http.ResponseWriter, r *http.Request) {
	t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.op.mu.Lock()
	a, found := s.op.tokens[hash(strings.TrimSpace(t))]
	s.op.mu.Unlock()
	if !ok || !found || time.Now().After(a.expires) {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		tokenFail(w, http.StatusUnauthorized, "invalid_token", i18n.R(r, "The token is invalid or has expired"))
		return
	}
	httpx.JSON(w, s.claims(a.user, a.name, a.role))
}

// claims is the identity told to the app: the ID never changes while the username can; there is no email, so a fixed one is made up from the username.
func (s *Service) claims(id int64, name, role string) map[string]any {
	groups := []string{}
	if s.GroupsOf != nil {
		for _, g := range s.GroupsOf(id) {
			groups = append(groups, g)
		}
	}
	slices.Sort(groups)
	if role == Admin {
		groups = append([]string{i18n.AdminGroup}, groups...) // the group name apps match on; kept as older versions sent it
	}
	host, _ := os.Hostname()
	r := "user"
	if role == Admin {
		r = "admin"
	}
	return map[string]any{
		"sub":                strconv.FormatInt(id, 10),
		"name":               name,
		"preferred_username": name,
		"email":              strings.ToLower(name) + "@" + cmpOr(host, "yesnas") + ".local",
		"email_verified":     true,
		"groups":             groups,
		"role":               r,
	}
}
