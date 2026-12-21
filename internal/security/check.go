package security

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"yesnas/internal/events"
	"yesnas/internal/storage"
)

// Check is one item of the health check.
type Check struct {
	ID    string `json:"id"`
	Level string `json:"level"` // ok warn bad
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	Fix   string `json:"fix,omitempty"` // can be fixed in one click
	Go    string `json:"go,omitempty"`  // where to go to fix it
}

type Report struct {
	At    int64   `json:"at"`
	Score int     `json:"score"`
	Items []Check `json:"items"`
}

func (s *Service) check(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var (
		mu  sync.Mutex
		out []Check
		wg  sync.WaitGroup
	)
	add := func(c ...Check) {
		mu.Lock()
		out = append(out, c...)
		mu.Unlock()
	}
	s.mu.Lock()
	ransom := s.st.Ransom
	s.mu.Unlock()
	if ransom {
		add(Check{ID: "ransom", Level: "ok", Title: "Ransomware protection is on"})
	} else {
		add(Check{ID: "ransom", Level: "warn", Title: "Ransomware protection is off", Text: "When it's on, if files in a shared folder are encrypted in bulk, that device is blocked right away and a snapshot is taken", Fix: "ransom"})
	}
	if s.Guarded != nil && s.Guarded() {
		add(Check{ID: "guard", Level: "ok", Title: "Login protection is on"})
	} else {
		add(Check{ID: "guard", Level: "warn", Title: "Login protection is off", Text: "Someone could keep guessing passwords without being stopped", Fix: "guard"})
	}
	wg.Go(func() { add(s.checkSnaps(ctx)) })
	wg.Go(func() { add(s.checkBackups(ctx)) })
	wg.Go(func() { add(s.checkUsers(ctx)) })
	wg.Go(func() { add(s.checkSSH(ctx)...) })
	wg.Go(func() { add(checkPorts()...) })
	wg.Go(func() { add(s.checkUpdates(ctx)) })
	wg.Go(func() { add(checkFirewall(ctx)) })
	wg.Go(func() { add(checkContainers(ctx)...) })
	wg.Go(func() { add(checkAutoUpdate(ctx)) })
	s.mu.Lock()
	monitor, closed := s.st.Monitor, s.closed
	s.mu.Unlock()
	if monitor {
		add(Check{ID: "monitor", Level: "ok", Title: "Intrusion detection is on"})
	} else {
		add(Check{ID: "monitor", Level: "warn", Title: "Intrusion detection is off", Text: "If someone changes SSH, sudo, or scheduled tasks, adds an account, or runs malware, no one will know", Fix: "monitor"})
	}
	add(s.checkVirus())
	if closed {
		add(Check{ID: "outside", Level: "ok", Title: "Only selected ports are reachable from the internet"})
	} else if open := listeningPorts(); open["22"] || open["445"] || open["8088"] {
		add(Check{ID: "outside", Level: "warn", Title: "Remote access isn't restricted", Text: "If your router forwards ports, SSH, file sharing, and the admin page may be reachable from the internet. The firewall rules couldn't be set.", Fix: "outside"})
	}
	wg.Wait()
	out = slices.DeleteFunc(out, func(c Check) bool { return c.ID == "" }) // items that cannot be checked
	score := 100
	for _, c := range out {
		switch c.Level {
		case "bad":
			score -= 15
		case "warn":
			score -= 6
		}
	}
	rank := map[string]int{"bad": 0, "warn": 1, "ok": 2}
	slices.SortStableFunc(out, func(a, b Check) int { return rank[a.Level] - rank[b.Level] })
	r := &Report{At: time.Now().UnixMilli(), Score: max(score, 0), Items: out}
	s.mu.Lock()
	s.st.Check = r
	s.mu.Unlock()
	s.save(ctx)
}

func (s *Service) checkSnaps(ctx context.Context) Check {
	if s.Plans == nil || s.Shared == nil {
		return Check{}
	}
	plans := s.Plans(ctx)
	var off []string
	for _, p := range s.Shared() {
		if r := s.Root(p.Path); r != "" && !plans[r] && !slices.Contains(off, p.Name) {
			off = append(off, p.Name)
		}
	}
	if len(off) == 0 {
		return Check{ID: "snaps", Level: "ok", Title: "All shared folders have automatic snapshots"}
	}
	return Check{ID: "snaps", Level: "warn", Title: "Some shared folders don't have automatic snapshots", Text: fmt.Sprintf("Automatic snapshots are off for the pool containing %s, so files can't be recovered if they're encrypted or deleted by mistake", strings.Join(off, ", ")), Go: "#/nas?tab=snaps"}
}

func (s *Service) checkBackups(ctx context.Context) Check {
	if s.Backups == nil {
		return Check{}
	}
	b, _ := json.Marshal(s.Backups(ctx))
	var jobs []struct {
		Paused bool `json:"paused"`
		Dests  []struct {
			Last string `json:"last_success"`
		} `json:"destinations"`
	}
	_ = json.Unmarshal(b, &jobs)
	good := false
	for _, j := range jobs {
		for _, d := range j.Dests {
			if t, err := time.ParseInLocation("2006-01-02 15:04", d.Last, time.Local); err == nil && time.Since(t) < 8*24*time.Hour && !j.Paused {
				good = true
			}
		}
	}
	switch {
	case good:
		return Check{ID: "backup", Level: "ok", Title: "A backup succeeded in the past week"}
	case len(jobs) == 0:
		return Check{} // having no backups is the owner's choice, not a warning
	}
	return Check{ID: "backup", Level: "warn", Title: "No successful backup in the past week", Go: "#/nas?tab=backup"}
}

func (s *Service) checkUsers(ctx context.Context) Check {
	if s.Users == nil {
		return Check{}
	}
	users, err := s.Users(ctx)
	if err != nil {
		return Check{}
	}
	var no []string
	for _, u := range users {
		if u.On && u.Role == "admin" && !u.Two {
			no = append(no, u.Name)
		}
	}
	if len(no) == 0 {
		return Check{ID: "two", Level: "ok", Title: "All admins use two-factor authentication"}
	}
	return Check{ID: "two", Level: "warn", Title: "Some admins don't use two-factor authentication", Text: strings.Join(no, ", ") + " can sign in with just a password. If it leaks, someone else could take over the whole NAS", Go: "#/me"}
}

func (s *Service) checkSSH(ctx context.Context) []Check {
	if !storage.HelperReady(ctx) {
		return nil
	}
	var r struct{ Text string }
	if err := storage.AskHelper(ctx, "system/sshd", []byte("{}"), &r); err != nil || r.Text == "" {
		return nil
	}
	get := func(k string) string {
		for l := range strings.Lines(r.Text) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), k+" "); ok {
				return v
			}
		}
		return ""
	}
	var out []Check
	switch get("permitrootlogin") {
	case "yes":
		out = append(out, Check{ID: "ssh-root", Level: "bad", Title: "root can sign in to SSH with a password", Text: "root has full privileges and is the most commonly guessed user name", Fix: "ssh-root"})
	default:
		out = append(out, Check{ID: "ssh-root", Level: "ok", Title: "root can't sign in to SSH with a password"})
	}
	if get("passwordauthentication") == "yes" {
		has, no := s.sshKeys(ctx)
		c := Check{ID: "ssh-pass", Level: "warn", Title: "SSH allows password sign-in"}
		switch {
		case len(no) > 0:
			c.Text = fmt.Sprintf("Allowing only key sign-in lowers the risk of a guessed password. No key is set up yet for %s. Add one first, or they won't be able to sign in after the change.", strings.Join(no, ", "))
			c.Go = "#/nas?tab=system&go=security"
		case len(has) > 0:
			c.Text = fmt.Sprintf("Allowing only key sign-in lowers the risk of a guessed password. Keys are set up for %s, so they can still sign in.", strings.Join(has, ", "))
			c.Fix = "ssh-keys"
		default:
			c.Text = "Allowing only key sign-in lowers the risk of a guessed password."
			c.Fix = "ssh-keys"
		}
		out = append(out, c)
	} else {
		out = append(out, Check{ID: "ssh-pass", Level: "ok", Title: "SSH allows only key sign-in"})
	}
	return out
}

// Open ports from outside that deserve attention
var risky = map[string]Check{
	"21":    {ID: "ftp", Level: "warn", Title: "FTP is on", Text: "FTP sends passwords and files unencrypted. Turn it off when you don't need it, or use SMB or SFTP instead.", Go: "#/nas?tab=system&go=files"},
	"23":    {ID: "telnet", Level: "bad", Title: "Telnet is on", Text: "Telnet isn't encrypted and should be turned off"},
	"3306":  {ID: "db", Level: "warn", Title: "A database port is open to everyone", Text: "Anyone can connect to MySQL (3306). Make sure its password is strong, or limit it to this device"},
	"5432":  {ID: "db", Level: "warn", Title: "A database port is open to everyone", Text: "Anyone can connect to PostgreSQL (5432). Make sure its password is strong, or limit it to this device"},
	"6379":  {ID: "db", Level: "bad", Title: "Redis is open to everyone", Text: "Redis has no password by default and is often used to break into servers"},
	"27017": {ID: "db", Level: "warn", Title: "A database port is open to everyone", Text: "Anyone can connect to MongoDB (27017)"},
	"2375":  {ID: "docker", Level: "bad", Title: "The Docker API is open to everyone", Text: "Port 2375 gives full control of every container, which amounts to handing over the server"},
}

// listeningPorts are the TCP ports listening on all network interfaces.
func listeningPorts() map[string]bool {
	open := map[string]bool{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		file, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(file)
		for sc.Scan() {
			x := strings.Fields(sc.Text())
			// column 4 is the state, 0A means listening; only those on all interfaces
			if len(x) < 4 || x[3] != "0A" {
				continue
			}
			addr, port, ok := strings.Cut(x[1], ":")
			if ok && strings.Trim(addr, "0") == "" {
				var n int
				_, _ = fmt.Sscanf(port, "%X", &n)
				open[fmt.Sprint(n)] = true
			}
		}
		file.Close()
	}
	return open
}

func checkPorts() []Check {
	open := listeningPorts()
	var out []Check
	seen := map[string]bool{}
	for _, p := range []string{"23", "2375", "6379", "21", "3306", "5432", "27017"} {
		if c := risky[p]; open[p] && !seen[c.Title] {
			seen[c.Title] = true
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = append(out, Check{ID: "ports", Level: "ok", Title: "No risky ports are open"})
	}
	return out
}

func (s *Service) checkUpdates(ctx context.Context) Check {
	if s.Pending == nil {
		return Check{}
	}
	if n := s.Pending(ctx); n > 0 {
		return Check{ID: "update", Level: "warn", Title: fmt.Sprintf("Security updates to install: %d", n), Text: "Installing updates fixes known vulnerabilities.", Go: "#/nas?tab=system&go=update"}
	}
	return Check{ID: "update", Level: "ok", Title: "All security updates are installed"}
}

func checkFirewall(ctx context.Context) Check {
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "ufw").Run() == nil {
		return Check{ID: "firewall", Level: "ok", Title: "Firewall is on"}
	}
	return Check{ID: "firewall", Level: "warn", Title: "Firewall is off", Text: "Every port can be reached from outside"}
}

func checkContainers(ctx context.Context) []Check {
	ids, err := exec.CommandContext(ctx, "docker", "ps", "-q").Output()
	if err != nil || len(strings.TrimSpace(string(ids))) == 0 {
		return nil
	}
	args := append([]string{"inspect", "--format", "{{.Name}}|{{.HostConfig.Privileged}}|{{range .Mounts}}{{.Source}},{{end}}"}, strings.Fields(string(ids))...)
	b, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil
	}
	var priv, sock []string
	for l := range strings.Lines(string(b)) {
		f := strings.SplitN(strings.TrimSpace(l), "|", 3)
		if len(f) < 3 {
			continue
		}
		name := strings.TrimPrefix(f[0], "/")
		if f[1] == "true" {
			priv = append(priv, name)
		} else if strings.Contains(f[2], "docker.sock") {
			sock = append(sock, name)
		}
	}
	var out []Check
	if len(priv) > 0 {
		out = append(out, Check{ID: "privileged", Level: "warn", Title: "Some containers run in privileged mode", Text: strings.Join(priv, ", ") + " can control the whole server. Make sure you trust them", Go: "#/apps"})
	}
	if len(sock) > 0 {
		out = append(out, Check{ID: "sock", Level: "warn", Title: "Some containers can control Docker", Text: strings.Join(sock, ", ") + " mount docker.sock, which amounts to root access. Make sure you trust them", Go: "#/apps"})
	}
	if len(out) == 0 {
		out = append(out, Check{ID: "containers", Level: "ok", Title: "No containers run in privileged mode"})
	}
	return out
}

// fix fixes the problems found in the health check in one click.
func (s *Service) fix(ctx context.Context, id string) error {
	switch id {
	case "ransom":
		return s.setRansom(ctx, true)
	case "outside":
		return s.restrict(ctx)
	case "guard":
		if s.Guard == nil {
			return errors.New("Not ready yet")
		}
		err := s.Guard(ctx, true)
		if err == nil {
			s.rec.Record(events.Info, source, "Turned on login protection")
		}
		return err
	case "ssh-root", "ssh-keys":
		out, err := storage.CallHelper(ctx, "system/"+id, []byte("{}"))
		if err == nil {
			s.relearn(ctx, "/etc/ssh/")
			s.save(ctx)
			if out.Message != "" {
				s.rec.Record(events.Info, source, out.Message)
			}
		}
		return err
	case "auto-update":
		out, err := storage.CallHelper(ctx, "system/auto-update", []byte(`{"check":true,"security":true}`))
		if err == nil && out.Message != "" {
			s.rec.Record(events.Info, source, out.Message)
		}
		return err
	case "monitor":
		if !storage.HelperReady(ctx) {
			return errors.New("The system helper needs an update: " + storage.SetupCommand())
		}
		s.setMonitor(ctx, true)
		return nil
	}
	return errors.New("Unknown action")
}

func checkAutoUpdate(ctx context.Context) Check {
	b, err := exec.CommandContext(ctx, "apt-config", "shell", "X", "APT::Periodic::Unattended-Upgrade").Output()
	if err != nil {
		return Check{}
	}
	if strings.Contains(string(b), "'1'") {
		return Check{ID: "auto-update", Level: "ok", Title: "Security updates install automatically"}
	}
	return Check{ID: "auto-update", Level: "warn", Title: "Security updates don't install automatically", Text: "Newly found vulnerabilities stay unpatched until you update manually", Fix: "auto-update"}
}

func (s *Service) checkVirus() Check {
	s.mu.Lock()
	v := s.st.Virus
	s.mu.Unlock()
	held := 0
	for _, f := range v.Found {
		if f.Held != "" && !f.Restored {
			held++
		}
	}
	switch {
	case held > 0:
		return Check{ID: "virus", Level: "bad", Title: fmt.Sprintf("Infected files in quarantine: %d", held), Text: "Put back any false positives. The rest stay in quarantine, where they can't be opened", Go: "#/nas?tab=system&go=protect"}
	case !v.On:
		return Check{ID: "virus", Level: "warn", Title: "Virus scan is off", Text: "Turn it on to detect malicious files in your storage pools.", Go: "#/nas?tab=system&go=protect"}
	case v.Last != nil && v.Last.End > 0 && v.Last.Error == "" && !v.Last.Stopped:
		return Check{ID: "virus", Level: "ok", Title: "Virus scan is on"}
	}
	return Check{ID: "virus", Level: "ok", Title: "Virus scan is on, but no scan has finished yet"}
}

// sshKeys splits the administrators who can log in over SSH into those with keys and those without; it reads the authorized_keys recorded by intrusion monitoring.
func (s *Service) sshKeys(ctx context.Context) (has, no []string) {
	s.mu.Lock()
	x := s.last
	s.mu.Unlock()
	if x == nil {
		var err error
		if x, err = scan(ctx); err != nil {
			return nil, nil
		}
	}
	for _, a := range x.Accounts {
		if !a.Admin || !a.Login || a.Name == "root" {
			continue
		}
		home := "/home/" + a.Name
		if _, ok := x.Files[home+"/.ssh/authorized_keys"]; ok {
			has = append(has, a.Name)
		} else if _, ok := x.Files[home+"/.ssh/authorized_keys2"]; ok {
			has = append(has, a.Name)
		} else {
			no = append(no, a.Name)
		}
	}
	return has, no
}
