package system

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/settings"
)

const (
	webKey        = "web"
	certKey       = "cert"
	plain, secure = 0, 1
)

type webConfig struct {
	HTTP  int  `json:"http"` // 0 means the port from the startup arguments
	HTTPS int  `json:"https"`
	Force bool `json:"force"` // redirect HTTP to HTTPS automatically
}

type WebInfo struct {
	HTTP     int   `json:"http"`
	HTTPS    int   `json:"https"` // 0 means it did not start successfully
	Force    bool  `json:"force"`
	CertEnds int64 `json:"certEnds"` // milliseconds
}

// Web is the listening port of the management web page: when changing the port, open the new one first, then close the old one, with no restart needed.
type Web struct {
	store   *settings.Store
	addr    string
	ctx     context.Context
	handler http.Handler
	Cert    func(host string) *tls.Certificate // the official certificate; a self-signed one when there is none
	Changed func(ctx context.Context)          // called after the port is changed

	mu      sync.RWMutex
	cfg     webConfig
	cert    tls.Certificate
	servers [2]*http.Server // plain, secure
	ports   [2]int
}

// https is the HTTPS port when it has not been set on the web page.
func NewWeb(s *settings.Store, addr string, https int) *Web {
	return &Web{store: s, addr: addr, cfg: webConfig{HTTPS: https}}
}

// Serve starts serving the web page until ctx ends.
func (w *Web) Serve(ctx context.Context, h http.Handler) error {
	w.ctx, w.handler = ctx, h
	if err := w.store.Load(ctx, webKey, &w.cfg); err != nil {
		return err
	}
	if err := w.loadCert(ctx); err != nil {
		slog.Error("certificate", "err", err)
	}
	l, err := w.open(w.cfg.HTTP)
	if err != nil && w.cfg.HTTP != 0 { // when the configured port is occupied, fall back to the startup argument so the web page is always reachable
		slog.Error("listen", "port", w.cfg.HTTP, "err", err)
		l, err = w.open(0)
	}
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.use(plain, l)
	if l, err := w.open(w.cfg.HTTPS); err == nil && w.cert.Leaf != nil {
		w.use(secure, l)
	} else {
		slog.Error("listen https", "port", w.cfg.HTTPS, "err", err)
	}
	w.mu.Unlock()
	// the ports are known only now; whoever follows them (the firewall) catches up right away
	if w.Changed != nil {
		go w.Changed(ctx)
	}
	<-ctx.Done()
	w.mu.Lock()
	defer w.mu.Unlock()
	stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range w.servers {
		if s != nil {
			_ = s.Shutdown(stop)
		}
	}
	return nil
}

// open listens on a port; 0 means the port from the startup arguments.
func (w *Web) open(port int) (net.Listener, error) {
	addr := w.addr
	if port != 0 {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		addr = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return net.Listen("tcp", addr)
}

// use serves the web page on the new port and closes the old one; the lock must be held first.
func (w *Web) use(at int, l net.Listener) {
	w.ports[at] = l.Addr().(*net.TCPAddr).Port
	if at == secure {
		l = tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{w.cert}, NextProtos: []string{"http/1.1"}, GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if w.Cert == nil {
				return nil, nil
			}
			return w.Cert(h.ServerName), nil
		}})
	}
	srv := httpx.NewServer(w.ctx, "", w.handler)
	if old := w.servers[at]; old != nil {
		time.AfterFunc(2*time.Second, func() { _ = old.Close() }) // let the web page receive the result first
	}
	w.servers[at] = srv
	slog.Info("listening", "port", w.ports[at], "https", at == secure)
	go func() {
		if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("serve", "err", err)
		}
	}()
}

// Force redirects HTTP access to HTTPS when forced HTTPS is on; local access (health checks, SSH tunnels) is excepted.
func (w *Web) Force(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		info := w.Info()
		from, _ := netip.ParseAddrPort(r.RemoteAddr)
		if r.TLS != nil || !info.Force || info.HTTPS == 0 || from.Addr().Unmap().IsLoopback() {
			next.ServeHTTP(rw, r)
			return
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		http.Redirect(rw, r, "https://"+net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(info.HTTPS))+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	})
}

func (w *Web) Info() WebInfo {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := WebInfo{HTTP: w.ports[0], HTTPS: w.ports[1], Force: w.cfg.Force}
	if w.cert.Leaf != nil {
		out.CertEnds = w.cert.Leaf.NotAfter.UnixMilli()
	}
	return out
}

func (w *Web) save(ctx context.Context, next webConfig) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, p := range []int{next.HTTP, next.HTTPS} {
		if p < 1 || p > 65535 || next.HTTP == next.HTTPS {
			return errors.New("Ports must be 1–65535 and can't be the same")
		}
	}
	var opened [2]net.Listener
	drop := func() {
		for _, l := range opened {
			if l != nil {
				_ = l.Close()
			}
		}
	}
	for i, p := range []int{next.HTTP, next.HTTPS} {
		if p == w.ports[i] {
			continue
		}
		l, err := w.open(p)
		if err != nil {
			drop()
			return fmt.Errorf("Port %d can't be used. It may be in use or need admin privileges.", p)
		}
		opened[i] = l
	}
	if err := w.store.Save(ctx, webKey, next); err != nil {
		drop()
		return err
	}
	w.cfg = next
	for i, l := range opened {
		if l != nil {
			w.use(i, l)
		}
	}
	return nil
}

func (s *Service) saveWeb(w http.ResponseWriter, r *http.Request) {
	var next webConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&next); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if err := s.web.save(r.Context(), next); err != nil {
		httpx.Fail(w, http.StatusConflict, err.Error())
		return
	}
	s.rec.Record(events.Info, source, "Changed web access settings")
	if s.web.Changed != nil {
		s.web.Changed(context.WithoutCancel(r.Context()))
	}
	httpx.JSON(w, s.status(r.Context(), i18n.Of(w)))
}

type certPEM struct{ Cert, Key string }

// loadCert reads the self-signed certificate; regenerates it when missing or about to expire.
func (w *Web) loadCert(ctx context.Context) error {
	var saved certPEM
	if err := w.store.Load(ctx, certKey, &saved); err != nil {
		return err
	}
	cert, err := tls.X509KeyPair([]byte(saved.Cert), []byte(saved.Key))
	if err != nil || time.Until(cert.Leaf.NotAfter) < 30*24*time.Hour {
		if saved, err = newCert(); err != nil {
			return err
		}
		if cert, err = tls.X509KeyPair([]byte(saved.Cert), []byte(saved.Key)); err != nil {
			return err
		}
		if err := w.store.Save(ctx, certKey, saved); err != nil {
			return err
		}
	}
	w.cert = cert
	return nil
}

func newCert() (out certPEM, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return out, err
	}
	name, _ := os.Hostname()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return out, err
	}
	t := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().AddDate(2, 0, 0), // Apple devices do not accept longer
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{name, name + ".local", "localhost"},
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
			t.IPAddresses = append(t.IPAddresses, n.IP)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return out, err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return out, err
	}
	block := func(kind string, b []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}))
	}
	return certPEM{block("CERTIFICATE", der), block("PRIVATE KEY", raw)}, nil
}
