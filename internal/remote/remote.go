// Package remote makes the web page reachable from the internet: an encrypted tunnel, or a public IP plus DDNS, certificates and port mapping.
package remote

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/settings"
)

const (
	key     = "remote"
	certKey = "remote-cert"
	source  = "Remote access"
	renew   = 30 * 24 * time.Hour
)

type DDNS struct {
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"` // aliyun dnspod cloudflare duckdns
	Domain   string `json:"domain"`
	Key      string `json:"key"`
}

type config struct {
	Tunnel bool  `json:"tunnel"`
	DDNS   DDNS  `json:"ddns"`
	UPnP   bool  `json:"upnp"`
	Mapped int   `json:"mapped"` // ports currently open, to be taken back when closing or changing the port
	Extra  []int `json:"extra"`  // ports opened together with "ports reachable from the internet"
	UDP    []int `json:"udp"`    // of those, the ones opened for UDP too; another program's UDP mapping of a port is left alone
}

type Status struct {
	My     MyView `json:"my"`
	Tunnel Tunnel `json:"tunnel"`
	DDNS   struct {
		DDNS
		Saved bool   `json:"saved"` // a key already exists; the key itself is not returned
		IP    string `json:"ip"`
		At    int64  `json:"at"`
		Error string `json:"error"`
	} `json:"ddns"`
	UPnP struct {
		On     bool   `json:"on"`
		Port   int    `json:"port"` // 0 means not yet opened successfully
		Error  string `json:"error"`
		Extra  []int  `json:"extra"`  // other ports opened successfully
		Failed string `json:"failed"` // other ports that failed to open, and the reasons
	} `json:"upnp"`
	WAN struct {
		IP     string `json:"ip"` // the router's internet address; empty means unknown
		Public bool   `json:"public"`
	} `json:"wan"`
	Cert struct {
		Ends  int64  `json:"ends"`
		Busy  bool   `json:"busy"`
		Error string `json:"error"`
	} `json:"cert"`
}

type Recorder interface {
	Record(level events.Level, source, msg string)
}

type Service struct {
	store *settings.Store
	rec   Recorder
	port  func() int   // HTTPS port, 0 if not started
	Ports func() []int // ports reachable from the internet; when UPnP is on they are also opened on the router
	// Protos tells which protocols the router passes on to such a port; nil means TCP only
	Protos func(port int) (tcp, udp bool)
	// AdminOpen tells whether the admin page is reachable from the internet; only then does UPnP open its port. nil means yes
	AdminOpen func() bool
	My        *My
	Inside    func() string // LAN address
	tunnel    *tunnel
	wake      chan struct{}
	ctx       context.Context

	change sync.Mutex // change one item at a time
	mu     sync.Mutex
	cfg    config
	saved  savedCert
	cert   *tls.Certificate
	st     Status // only the run results are used
	tried  time.Time
	looked time.Time
}

func New(ctx context.Context, p *settings.Store, r Recorder, dir string, port func() int) (*Service, error) {
	s := &Service{store: p, rec: r, port: port, wake: make(chan struct{}, 1), ctx: ctx}
	s.cfg.DDNS.Provider = "cloudflare"
	s.tunnel = &tunnel{dir: dir, now: Tunnel{State: "off"}, changed: s.noteTunnel}
	if err := errors.Join(p.Load(ctx, key, &s.cfg), p.Load(ctx, certKey, &s.saved)); err != nil {
		return nil, err
	}
	s.useCert(s.saved)
	var err error
	if s.My, err = newMy(ctx, p); err != nil {
		return nil, err
	}
	s.My.inner = func() string {
		if s.Inside == nil {
			return ""
		}
		return s.Inside()
	}
	s.My.outer = func() string {
		if t := s.tunnel.view(); s.Site() == "" && t.State == "on" {
			return t.URL
		}
		return s.Site()
	}
	return s, nil
}

// Site is the address for opening the web page from the internet; empty when dynamic DNS is not on.
func (s *Service) Site() string {
	s.mu.Lock()
	d := s.cfg.DDNS
	s.mu.Unlock()
	if !d.Enabled || d.Domain == "" {
		return ""
	}
	port := 443
	if s.port != nil {
		port = s.port()
	}
	if port == 0 {
		return ""
	}
	if port == 443 {
		return "https://" + d.Domain
	}
	return fmt.Sprintf("https://%s:%d", d.Domain, port)
}

// Handle sets who handles requests coming in through the tunnel; call it before Run.
func (s *Service) Handle(h http.Handler) { s.tunnel.handler = h }

// Allowed means this domain can be used for access.
func (s *Service) Allowed(host string) bool {
	s.mu.Lock()
	d := s.cfg.DDNS
	s.mu.Unlock()
	return host != "" && (host == s.tunnel.name() || d.Enabled && host == d.Domain)
}

// Cert is the official certificate for this domain; nil if there is none.
func (s *Service) Cert(host string) *tls.Certificate {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cert != nil && strings.EqualFold(host, s.saved.Domain) {
		return s.cert
	}
	return nil
}

func (s *Service) useCert(c savedCert) {
	s.saved, s.cert = c, nil
	if x, err := tls.X509KeyPair([]byte(c.Cert), []byte(c.Key)); err == nil && time.Now().Before(x.Leaf.NotAfter) {
		s.cert = &x
	}
}

func (s *Service) noteTunnel(t Tunnel) {
	switch t.State {
	case "on":
		s.rec.Record(events.OK, source, "Tailscale tunnel connected")
	case "login":
		s.rec.Record(events.Warn, source, "The Tailscale tunnel needs you to sign in to Tailscale")
	}
}

func (s *Service) Run(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.My.run(ctx)
	}()
	defer func() { <-done }()
	s.change.Lock()
	if s.config().Tunnel {
		s.tunnel.start(s.ctx)
	}
	s.change.Unlock()
	for {
		wait := 5 * time.Minute
		if s.config().UPnP && s.port() == 0 { // just started; HTTPS is not ready yet
			wait = 3 * time.Second
		}
		s.refresh(ctx)
		select {
		case <-ctx.Done():
			s.change.Lock()
			defer s.change.Unlock()
			s.tunnel.close()
			return nil
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

func (s *Service) config() config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Refresh makes the background reopen ports right away, for example when "ports reachable from the internet" changed.
func (s *Service) Refresh() { s.poke() }

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// refresh updates port mappings and DNS, and renews the certificate when it is about to expire.
func (s *Service) refresh(ctx context.Context) {
	c := s.config()
	if c.UPnP || c.Mapped != 0 || len(c.Extra) > 0 {
		s.mapPort(ctx)
	} else { // the page shows the public IP even when no port is opened
		ask, cancel := context.WithTimeout(ctx, 10*time.Second)
		if g, err := findGateway(ask); err == nil {
			s.sawWAN(ask, g)
		}
		cancel()
	}
	if !c.DDNS.Enabled {
		return
	}
	ip, err := myIP(ctx)
	s.mu.Lock()
	same := ip == s.st.DDNS.IP && s.st.DDNS.Error == ""
	s.mu.Unlock()
	if err == nil && !same {
		err = setRecord(ctx, c.DDNS.Provider, c.DDNS.Key, c.DDNS.Domain, "A", ip)
	}
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	if s.cfg.DDNS != c.DDNS { // the settings were just changed; do it next time
		s.mu.Unlock()
		return
	}
	was := s.st.DDNS.Error
	s.st.DDNS.At, s.st.DDNS.Error = time.Now().UnixMilli(), ""
	if err != nil {
		s.st.DDNS.Error = err.Error()
	} else {
		s.st.DDNS.IP = ip
	}
	due := s.cert != nil && s.saved.Domain == c.DDNS.Domain && time.Until(s.cert.Leaf.NotAfter) < renew && time.Since(s.tried) > 12*time.Hour
	s.mu.Unlock()
	if err != nil && was != err.Error() {
		s.rec.Record(events.Warn, source, "Couldn't update DDNS: "+err.Error())
	} else if err == nil && !same {
		s.rec.Record(events.OK, source, c.DDNS.Domain+" now points to "+ip)
	}
	if due {
		s.apply(ctx)
	}
}

// mapsAdmin tells whether UPnP should open the admin page port.
func (s *Service) mapsAdmin() bool {
	return s.AdminOpen == nil || s.AdminOpen()
}

// tryPort opens a port on the router once, so the switch turns on only when that works:
// the admin page port, or the first port open to the internet when the admin page is closed to it.
func (s *Service) tryPort(ctx context.Context) error {
	port := s.port()
	if !s.mapsAdmin() { // the admin page stays closed: try the first port that is open to the internet instead
		port = 0
		if s.Ports != nil {
			if ps := s.Ports(); len(ps) > 0 {
				port = ps[0]
			}
		}
	} else if port == 0 {
		return errors.New("HTTPS isn't running")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	g, err := findGateway(ctx)
	if err != nil {
		return err
	}
	if port == 0 { // nothing to open yet; the router answers
		return nil
	}
	if err := openPort(ctx, g, g.GetServiceClient().LocalAddr().String(), port); err != nil {
		if errors.Is(err, errInUse) {
			return fmt.Errorf("Port %d is in use. Use a different port.", port)
		}
		return err
	}
	return nil
}

func (s *Service) mapPort(ctx context.Context) {
	c, port, admin := s.config(), s.port(), s.mapsAdmin()
	if !c.UPnP || !admin {
		port = 0
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var want []int // other ports to open
	if c.UPnP && s.Ports != nil {
		for _, p := range s.Ports() {
			if p > 0 && p != port && !slices.Contains(want, p) {
				want = append(want, p)
			}
		}
	}
	g, err := findGateway(ctx)
	open := 0
	extra, mapped, failed := []int{}, slices.Clone(c.Extra), []string{}
	udps := slices.Clone(c.UDP)
	if err == nil {
		self := g.GetServiceClient().LocalAddr().String()
		mapped = nil
		for _, p := range c.Extra {
			if slices.Contains(want, p) {
				continue
			}
			if !closePort(ctx, g, p, true, slices.Contains(c.UDP, p)) {
				mapped = append(mapped, p) // not taken back; try again next time
			}
		}
		udps = nil
		for _, p := range want {
			tcp, udp := true, false
			if s.Protos != nil {
				tcp, udp = s.Protos(p)
			}
			// a protocol no longer wanted: TCP is this program's to take back; UDP only when this program opened it
			closePort(ctx, g, p, !tcp && slices.Contains(c.Extra, p), !udp && slices.Contains(c.UDP, p))
			if udp {
				udps = append(udps, p)
			}
			if e := openPorts(ctx, g, self, p, tcp, udp); e != nil {
				failed = append(failed, fmt.Sprintf("%d %s", p, e))
				continue
			}
			extra = append(extra, p)
			mapped = append(mapped, p)
		}
		s.sawWAN(ctx, g)
		if c.Mapped != 0 && c.Mapped != port {
			err = g.DeletePortMappingCtx(ctx, "", uint16(c.Mapped), "TCP")
			if err != nil && strings.Contains(err.Error(), "714") { // already gone
				err = nil
			}
			if err != nil {
				err = errors.New("The router didn't release the previous port")
				open = c.Mapped
			}
		}
		if port != 0 && err == nil {
			if err = openPort(ctx, g, g.GetServiceClient().LocalAddr().String(), port); err == nil {
				open = port
			} else if errors.Is(err, errInUse) {
				err = fmt.Errorf("Port %d is in use. Use a different port.", port)
			}
		} else if c.UPnP && admin && port == 0 {
			err = errors.New("HTTPS isn't running")
		}
	} else {
		open = c.Mapped // unknown whether it is still there; keep it to take back next time
		slog.Warn("upnp gateway", "err", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.UPnP != c.UPnP {
		s.poke()
	}
	s.st.UPnP.Port, s.st.UPnP.Error = open, ""
	if err != nil {
		s.st.UPnP.Port, s.st.UPnP.Error = 0, err.Error()
	}
	s.st.UPnP.Extra, s.st.UPnP.Failed = extra, strings.Join(failed, "; ") // translated when displayed
	slices.Sort(mapped)
	mapped = slices.Compact(mapped)
	slices.Sort(udps)
	if s.cfg.Mapped != open || !slices.Equal(s.cfg.Extra, mapped) || !slices.Equal(s.cfg.UDP, udps) {
		s.cfg.Mapped, s.cfg.Extra, s.cfg.UDP = open, mapped, udps
		if err := s.store.Save(context.WithoutCancel(ctx), key, s.cfg); err != nil {
			slog.Error("save remote", "err", err)
		}
	}
}

func (s *Service) sawWAN(ctx context.Context, g gateway) {
	ip, _ := g.GetExternalIPAddressCtx(ctx)
	s.mu.Lock()
	s.st.WAN.IP, s.st.WAN.Public = ip, public(ip)
	s.mu.Unlock()
}

var ipSources = []string{"https://api.ipify.org", "https://ipv4.icanhazip.com", "https://4.ipw.cn"}

// myIP asks an outside website for its own public IPv4.
func myIP(ctx context.Context) (string, error) {
	for _, u := range ipSources {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return "", err
		}
		var b string
		if code, err := call(req, &b); err == nil && code == http.StatusOK {
			if b = strings.TrimSpace(b); public(b) && net.ParseIP(b).To4() != nil {
				return b, nil
			}
		}
	}
	return "", errors.New("Couldn't find the public IP. Check the network.")
}

// apply requests or renews the certificate, which takes a few minutes.
func (s *Service) apply(ctx context.Context) {
	s.mu.Lock()
	if s.st.Cert.Busy {
		s.mu.Unlock()
		return
	}
	s.st.Cert.Busy, s.st.Cert.Error, s.tried = true, "", time.Now()
	d, old := s.cfg.DDNS, s.saved
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		c, err := issue(ctx, &acme.Client{DirectoryURL: acme.LetsEncryptURL, UserAgent: "YesNAS/1.0"}, old, d)
		if err == nil {
			err = s.store.Save(ctx, certKey, c)
		}
		s.mu.Lock()
		s.st.Cert.Busy = false
		if err != nil {
			slog.Error("certificate", "err", err)
			s.st.Cert.Error = explain(err)
		} else {
			s.useCert(c)
		}
		s.mu.Unlock()
		if err != nil {
			s.rec.Record(events.Warn, source, "Couldn't get a certificate for "+d.Domain+": "+explain(err))
		} else {
			s.rec.Record(events.OK, source, "Certificate for "+d.Domain+" renewed")
		}
	}()
}

func explain(err error) string {
	var a *acme.Error
	var z *acme.AuthorizationError
	var u *url.Error
	switch {
	case errors.As(err, &a) && a.StatusCode == http.StatusTooManyRequests:
		return "Too many requests. Try again in a few days."
	case errors.As(err, &z):
		return "Domain verification failed. Check your DNS settings."
	case errors.As(err, &a):
		return "Let's Encrypt: " + a.Detail
	case errors.Is(err, context.DeadlineExceeded):
		return "Timed out. Try again."
	case errors.As(err, &u):
		return "Couldn't connect to Let's Encrypt"
	}
	return err.Error()
}

func (s *Service) status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.st
	out.My = s.My.view()
	out.Tunnel = s.tunnel.view()
	out.DDNS.DDNS = s.cfg.DDNS
	out.DDNS.Saved, out.DDNS.Key = s.cfg.DDNS.Key != "", ""
	out.UPnP.On = s.cfg.UPnP
	if s.cert != nil && s.saved.Domain == s.cfg.DDNS.Domain {
		out.Cert.Ends = s.cert.Leaf.NotAfter.UnixMilli()
	}
	return out
}

// in translates the errors in the run results into lang
func (st Status) in(lang string) Status {
	if lang != i18n.Zh {
		return st
	}
	st.My.Error = i18n.T(lang, st.My.Error)
	st.Tunnel.Error, st.DDNS.Error, st.UPnP.Error, st.Cert.Error = i18n.T(lang, st.Tunnel.Error), i18n.T(lang, st.DDNS.Error), i18n.T(lang, st.UPnP.Error), i18n.T(lang, st.Cert.Error)
	if st.UPnP.Failed != "" { // "port reason" entries are separated by the Chinese semicolon
		list := strings.Split(st.UPnP.Failed, "; ")
		for i, x := range list {
			if port, why, ok := strings.Cut(x, " "); ok {
				list[i] = port + " " + i18n.T(lang, why)
			}
		}
		st.UPnP.Failed = strings.Join(list, "\uff1b")
	}
	return st
}

// Routes registers the endpoints, usable only by administrators.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/remote", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		stale := time.Since(s.looked) > 10*time.Minute
		if stale {
			s.looked = time.Now()
		}
		s.mu.Unlock()
		if stale {
			go func() {
				if g, err := findGateway(s.ctx); err == nil {
					s.sawWAN(s.ctx, g)
				}
			}()
		}
		httpx.JSON(w, s.status().in(i18n.Lang(r)))
	})
	mux.HandleFunc("POST /api/v1/remote/{action}", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
		if err == nil {
			err = s.save(r.Context(), r.PathValue("action"), b)
		}
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		httpx.JSON(w, s.status().in(i18n.Lang(r)))
	})
}

var domain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)

func (s *Service) save(ctx context.Context, action string, b []byte) error {
	s.change.Lock()
	defer s.change.Unlock()
	var on struct {
		On bool `json:"on"`
	}
	next, note := s.config(), ""
	bad := errors.New("Invalid request")
	switch action {
	case "tunnel", "upnp":
		if json.Unmarshal(b, &on) != nil {
			return bad
		}
		word := "off"
		if on.On {
			word = "on"
		}
		if action == "tunnel" {
			next.Tunnel, note = on.On, "Turned "+word+" the Tailscale tunnel"
		} else {
			if on.On && !next.UPnP {
				if err := s.tryPort(ctx); err != nil { // the switch stays off when the router won't open the port
					return err
				}
			}
			next.UPnP, note = on.On, "Turned "+word+" UPnP port mapping"
		}
	case "my":
		if json.Unmarshal(b, &on) != nil {
			return bad
		}
		if err := s.My.set(ctx, on.On); err != nil {
			return err
		}
		note = "go.yesnas.com turned off"
		if on.On {
			note = "go.yesnas.com turned on"
		}
		s.rec.Record(events.Info, source, note)
		return nil
	case "logout":
		if err := s.tunnel.logout(s.ctx); err != nil {
			return err
		}
		s.rec.Record(events.Warn, source, "Signed out of Tailscale")
		return nil
	case "ddns":
		var d DDNS
		if json.Unmarshal(b, &d) != nil {
			return bad
		}
		old := next.DDNS
		d.Domain, d.Key = strings.ToLower(strings.TrimSpace(d.Domain)), strings.TrimSpace(d.Key)
		if !d.Enabled { // when disabled, do not change the rest
			d = old
			d.Enabled = false
		} else {
			if d.Provider == old.Provider {
				d.Key = cmp.Or(d.Key, old.Key)
			}
			if !domain.MatchString(d.Domain) || d.Provider == "duckdns" && !strings.HasSuffix(d.Domain, ".duckdns.org") {
				return errors.New("Invalid domain")
			}
			if d.Key == "" {
				return errors.New("Enter the API key")
			}
			if d.Provider != "duckdns" { // first confirm the key works
				if _, _, err := locate(ctx, d.Provider, d.Key, d.Domain); err != nil {
					return err
				}
			}
		}
		next.DDNS, note = d, "Changed DDNS settings"
	case "cert":
		if c := s.config(); !c.DDNS.Enabled {
			return errors.New("Turn on DDNS first")
		}
		s.apply(s.ctx)
		return nil
	default:
		return errors.New("Unknown action")
	}
	s.mu.Lock()
	next.Mapped = s.cfg.Mapped
	err := s.store.Save(ctx, key, next)
	if err == nil {
		if next.DDNS != s.cfg.DDNS {
			s.st.DDNS.IP, s.st.DDNS.At, s.st.DDNS.Error, s.st.Cert.Error = "", 0, "", ""
		}
		s.cfg = next
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if next.Tunnel {
		s.tunnel.start(s.ctx)
	} else {
		s.tunnel.close()
	}
	s.rec.Record(events.Info, source, note)
	s.poke()
	return nil
}
