// Package notify pushes important system events to a phone, email or webhook.
package notify

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
	"yesnas/internal/i18n"
	"yesnas/internal/settings"
)

const (
	key     = "notify"
	seenKey = "notify-seen"
	heldKey = "notify-held"
	maxSeen = 500
	maxHeld = 50

	quietFrom, quietTo = 23, 7 // do-not-disturb hours, server local time
)

type Config struct {
	Push    Push    `json:"push"`
	Mail    Mail    `json:"mail"`
	Webhook Webhook `json:"webhook"`
	Quiet   bool    `json:"quiet"`
	// Lang is the language of notifications and email: the language the administrator who last saved the settings used on the web page, Chinese if there is none
	Lang   string `json:"lang,omitempty"`
	Events struct {
		Disk     bool `json:"disk"`
		Backup   bool `json:"backup"` // backups starting, finishing or failing, and failed snapshots
		Login    bool `json:"login"`
		Update   bool `json:"update"`
		Security bool `json:"security"` // intrusion, virus, ransomware, bans; severe ones are always pushed
		Apps     bool `json:"apps"`     // container and VM errors
		Remote   bool `json:"remote"`   // DDNS, certificate and port mapping errors
	} `json:"events"`
	// Off lists, per kind of event, the channels it is not sent to (push, mail, webhook); a channel not listed gets it.
	// Urgent alerts go to every channel.
	Off map[string][]string `json:"off"`
}

type Push struct {
	Enabled bool   `json:"enabled"`
	Kind    string `json:"kind"` // bark serverchan wecom telegram
	Key     string `json:"key"`
	Saved   bool   `json:"saved"` // only for returning: a key already exists
}

type Mail struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"` // ssl starttls none
	User     string `json:"user"`
	Pass     string `json:"pass"`
	Saved    bool   `json:"saved"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type Webhook struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type Message struct {
	Kind   string // which setting it falls under, such as "disk"; empty for ones every channel gets
	Title  string // category, such as "Storage"
	Body   string
	Hint   string // how to handle it
	Tone   string // bad / warn
	Urgent bool
	T      int64
	lang   string // the language already translated into, set by in before sending
}

// in translates the notification into lang; content is stored in Chinese, and what piled up during do-not-disturb is also translated only when sent.
func (m Message) in(lang string) Message {
	m.lang = lang
	if lang != i18n.Zh {
		return m
	}
	m.Title, m.Body, m.Hint = i18n.T(lang, m.Title), events.Text(lang, m.Body), events.Text(lang, m.Hint)
	return m
}

type Service struct {
	// Rec is the event log; changing these settings is written to it
	Rec interface {
		Record(level events.Level, source, msg string)
	}
	store *settings.Store
	queue chan events.Event

	mu     sync.Mutex
	cfg    Config
	errors map[string]string // channel → reason for the latest failure
}

func New(ctx context.Context, s *settings.Store) (*Service, error) {
	n := &Service{store: s, queue: make(chan events.Event, 64), errors: map[string]string{}}
	n.cfg.Quiet = true
	n.cfg.Push.Kind = "bark"
	n.cfg.Mail = Mail{Port: 465, Security: "ssl"}
	n.cfg.Events.Disk, n.cfg.Events.Backup, n.cfg.Events.Update = true, true, true
	n.cfg.Events.Security, n.cfg.Events.Apps, n.cfg.Events.Remote = true, true, true
	err := s.Load(ctx, key, &n.cfg)
	// smtp.qq.com used to be filled in by default; remove it if untouched, and let the user fill it in
	if m := n.cfg.Mail; m.Host == "smtp.qq.com" && m.User == "" && m.Pass == "" {
		n.cfg.Mail.Host = ""
	}
	return n, err
}

// Offer receives an event and does not wait for sending.
func (s *Service) Offer(e events.Event) {
	select {
	case s.queue <- e:
	default:
	}
}

func (s *Service) Run(ctx context.Context) error {
	var seen []string
	if err := s.store.Load(ctx, seenKey, &seen); err != nil {
		slog.Warn("load known logins", "err", err)
	}
	// notifications piled up during do-not-disturb are stored, so they are not lost if restarted midway
	var held []Message
	if err := s.store.Load(ctx, heldKey, &held); err != nil {
		slog.Warn("load held notices", "err", err)
	}
	keep := func() {
		if err := s.store.Save(ctx, heldKey, held); err != nil {
			slog.Warn("save held notices", "err", err)
		}
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if cfg := s.config(); len(held) > 0 && !(cfg.Quiet && sleeping(now())) {
				go s.deliver(ctx, cfg, held)
				held = nil
				keep()
			}
		case e := <-s.queue:
			if who := login(e); who != "" {
				if slices.Contains(seen, who) {
					continue
				}
				seen = append(seen[max(0, len(seen)-maxSeen+1):], who)
				if err := s.store.Save(ctx, seenKey, seen); err != nil {
					slog.Warn("save known logins", "err", err)
				}
			}
			cfg := s.config()
			m, ok := pick(cfg, e)
			switch {
			case !ok:
			case cfg.Quiet && !m.Urgent && sleeping(now()):
				held = append(held[max(0, len(held)-maxHeld+1):], m)
				keep()
			default:
				go s.deliver(ctx, cfg, []Message{m})
			}
		}
	}
}

var signedIn = regexp.MustCompile(`^(\S+) signed in (?:to SSH )?from (\S+)`)

// login returns who logged in from where; empty if it is not a login event.
func login(e events.Event) string {
	if m := signedIn.FindStringSubmatch(e.Message); m != nil && e.Source == "Accounts" {
		return m[1] + " " + m[2]
	}
	return ""
}

// pick decides whether an event should be pushed.
func pick(cfg Config, e events.Event) (m Message, ok bool) {
	bad := e.Level == events.Warn || e.Level == events.Error
	m = Message{Title: e.Source, Body: e.Message, Hint: e.Hint, T: e.T}
	switch e.Level {
	case events.Error:
		m.Tone = "bad"
	case events.Warn:
		m.Tone = "warn"
	}
	defer func() {
		if m.Urgent {
			m.Kind = "" // urgent alerts go to every channel
		}
	}()
	switch e.Source {
	case "Storage":
		m.Kind, m.Urgent = "disk", e.Level == events.Error
		return m, m.Urgent || bad && cfg.Events.Disk
	case "Security":
		// Intrusion detection found someone may have left a backdoor (starts with "Detected"); push right away even during do-not-disturb
		m.Kind, m.Urgent = "security", e.Level == events.Error || bad && strings.HasPrefix(e.Message, "New login account detected")
		return m, m.Urgent || bad && cfg.Events.Security
	case "Backup":
		m.Kind = "backup"
		run := bad || strings.HasPrefix(e.Message, "Started backing up ") || strings.Contains(e.Message, " complete · ")
		return m, run && cfg.Events.Backup
	case "Snapshots":
		m.Kind = "backup"
		return m, bad && cfg.Events.Backup
	case "Containers", "Virtual machines":
		// only what went wrong by itself: forcing a VM off or deleting one from the web page is a warning in the log, not news to push
		m.Kind = "apps"
		return m, bad && e.Actor == "" && cfg.Events.Apps
	case "Remote access":
		m.Kind = "remote"
		return m, bad && cfg.Events.Remote
	case "Accounts":
		m.Kind = "login"
		return m, cfg.Events.Login && (bad || login(e) != "")
	case "System":
		m.Kind = "update"
		news := strings.Contains(e.Message, "system update") && strings.HasSuffix(e.Message, " available") || strings.HasPrefix(e.Message, "Install system updates") || e.Message == "NAS started"
		return m, cfg.Events.Update && (bad || news)
	}
	return m, false
}

// wanted keeps the notices a channel gets: those it isn't turned off for.
func wanted(cfg Config, channel string, list []Message) []Message {
	return slices.DeleteFunc(slices.Clone(list), func(m Message) bool { return m.Kind != "" && slices.Contains(cfg.Off[m.Kind], channel) })
}

func digest(held []Message) Message {
	if len(held) == 1 {
		return held[0]
	}
	lines := make([]string, len(held))
	for i, m := range held {
		lines[i] = m.Body
	}
	return Message{Title: "Notifications during quiet hours", Body: strings.Join(lines, "\n"), T: held[len(held)-1].T}
}

func sleeping(t time.Time) bool { return t.Hour() >= quietFrom || t.Hour() < quietTo }

// now uses the system's current time zone; time.Local is read only once at program start.
func now() time.Time {
	if p, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(p, "zoneinfo/"); ok {
			if loc, err := time.LoadLocation(name); err == nil {
				return time.Now().In(loc)
			}
		}
	}
	return time.Now()
}

func (s *Service) config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// deliver sends to each enabled channel the notices it gets, several at once as one digest, and retries after a while on failure.
func (s *Service) deliver(ctx context.Context, cfg Config, list []Message) {
	for name, send := range channels(cfg) {
		mine := wanted(cfg, channelKey[name], list)
		if len(mine) == 0 {
			continue
		}
		m := digest(mine).in(cfg.Lang)
		go func() {
			var err error
			for _, wait := range []time.Duration{0, 15 * time.Second, 2 * time.Minute} {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				if err = send(ctx, m); err == nil {
					break
				}
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.errors, name)
			if err != nil {
				s.errors[name] = err.Error()
				slog.Warn("notify", "channel", name, "err", err)
			}
		}()
	}
}

/* —— API —— */

type view struct {
	Config
	Errors map[string]string `json:"errors"`
}

func (s *Service) view(lang string) view {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := view{Config: s.cfg, Errors: map[string]string{}}
	for k, e := range s.errors {
		v.Errors[k] = i18n.T(lang, e) // channel names are what the web page matches against, and are not translated
	}
	// keys and passwords go in only, never out
	v.Push.Saved, v.Push.Key = v.Push.Key != "", ""
	v.Mail.Saved, v.Mail.Pass = v.Mail.Pass != "", ""
	return v
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/notify", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, s.view(i18n.Lang(r))) })
	mux.HandleFunc("PUT /api/v1/notify", s.save)
	mux.HandleFunc("POST /api/v1/notify/test", s.test)
}

// read reads the settings submitted by the web page; keys left blank keep the original, but if the service or server changed, they cannot be kept, to avoid sending them elsewhere.
func (s *Service) read(w http.ResponseWriter, r *http.Request) (c Config, ok bool) {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&c); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return c, false
	}
	old := s.config()
	if c.Push.Key == "" && c.Push.Kind == old.Push.Kind {
		c.Push.Key = old.Push.Key
	}
	if c.Mail.Pass == "" && c.Mail.Host == old.Mail.Host && c.Mail.User == old.Mail.User && (c.Mail.Security != "none" || old.Mail.Security == "none") {
		c.Mail.Pass = old.Mail.Pass
	}
	if err := c.check(); err != nil {
		httpx.Fail(w, http.StatusBadRequest, err.Error())
		return c, false
	}
	return c, true
}

func (s *Service) save(w http.ResponseWriter, r *http.Request) {
	c, ok := s.read(w, r)
	if !ok {
		return
	}
	c.Lang = i18n.Lang(r) // later notifications and email use the saved person's language
	if err := s.store.Save(r.Context(), key, c); err != nil {
		slog.Error("save notify", "err", err)
		httpx.Fail(w, http.StatusServiceUnavailable, "The database isn't available right now. Try again later.")
		return
	}
	s.mu.Lock()
	s.cfg = c
	clear(s.errors)
	s.mu.Unlock()
	if s.Rec != nil {
		s.Rec.Record(events.Info, "Notifications", "Changed notification settings")
	}
	httpx.JSON(w, s.view(c.Lang))
}

// test sends a test notification with the submitted settings without saving; if any channel fails, it returns the reason.
func (s *Service) test(w http.ResponseWriter, r *http.Request) {
	c, ok := s.read(w, r)
	if !ok {
		return
	}
	m := Message{Title: "Test notification", Body: "If you see this message, notifications are set up correctly.", T: time.Now().UnixMilli()}.in(i18n.Lang(r))
	list := channels(c)
	if len(list) == 0 {
		httpx.Fail(w, http.StatusBadRequest, "No channels are turned on yet")
		return
	}
	for name, send := range list {
		if err := send(r.Context(), m); err != nil {
			httpx.Fail(w, http.StatusBadGateway, name+": "+err.Error())
			return
		}
	}
	httpx.JSON(w, map[string]int{"sent": len(list)})
}
