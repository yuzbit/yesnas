package sharing

// Account emails: sent to the user's mailbox on activation, permission changes, password resets and the user changing their own password.

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	htmlpkg "html"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"yesnas/internal/auth"
	"yesnas/internal/events"
	"yesnas/internal/i18n"
	"yesnas/internal/shares"
)

// the logo is an embedded image, so recipients outside the home network can see it too
//
//go:embed logo.png
var logo []byte

type mailKind int

const (
	mailNew     mailKind = iota // new account, with the initial password
	mailChanged                 // permissions changed
	mailReset                   // the administrator reset the password, with the new password
	mailSelf                    // the user changed their own password, notice only
	mailRecover                 // password recovery, with a one-time reset link
)

// SendRecover sends the password reset link to the user's mailbox; lang is the language used when the user follows the system (the browser language at the time of the request).
func (s *Service) SendRecover(ctx context.Context, u auth.User, token, lang string) error {
	if s.Mail == nil {
		return errors.New("Email isn't set up yet")
	}
	site, _ := s.site.Load().(string)
	if site == "" && s.Outside != nil {
		site = s.Outside()
	}
	if site == "" {
		return errors.New("The web address isn't known yet. An admin needs to sign in to the web app once first.")
	}
	users, err := s.login.Users(ctx)
	if err != nil {
		return err
	}
	subject, html, text := s.accountMail(s.langFor(ctx, u, lang), users, u, mailRecover, token, site)
	return s.Mail(ctx, u.Email, subject, html, text, map[string][]byte{"logo": logo})
}

var featureName = map[string]string{"home": "Overview", "files": "Files", "photos": "Photos", "downloads": "Downloads", "storage": "Storage", "apps": "Apps", "vm": "Virtual machines", "terminal": "Terminal", "system": "System"}

// item is one row of permissions: a value can have several, one per line
type item struct {
	name   string
	values []string
}

// rows is all the permissions this user actually has now, written in lang. Chinese is used when comparing whether permissions changed.
func (s *Service) rows(lang string, users []auth.User, d doc, u auth.User) []item {
	T := func(m string) string { return i18n.T(lang, m) }
	p := s.login.Effective(u.ID, u.Role, u.Perm)
	spec := d.spec(users)
	none := []string{T("None")}
	or := func(v []string) []string {
		if len(v) == 0 {
			return none
		}
		return v
	}
	role := T("Member")
	if u.Role == auth.Admin {
		role = T("Admin")
	}
	var groups, apps, folders, shared []string
	for _, g := range d.Groups {
		if slices.Contains(g.Members, u.ID) {
			groups = append(groups, g.Name)
		}
	}
	for _, f := range auth.Features {
		if l := p.Apps[f]; l > 0 {
			name := []string{"", "View", "Edit", "Edit and delete"}[min(l, 3)]
			if f == "terminal" {
				name = "Allowed"
			}
			apps = append(apps, T(featureName[f])+" · "+T(name))
		}
	}
	if u.Role == auth.Admin {
		apps, folders = []string{T("All features")}, []string{T("All files")}
	} else {
		for _, f := range p.Data {
			mode := "Read-only"
			if f.Write {
				mode = "Can edit"
			}
			folders = append(folders, s.label(lang, f.Path)+" · "+T(mode))
		}
	}
	for i, y := range spec.Shares {
		switch {
		case slices.Contains(y.Write, u.ID):
			shared = append(shared, d.Shares[i].Name+" · "+T("Read and write"))
		case slices.Contains(y.Read, u.ID):
			shared = append(shared, d.Shares[i].Name+" · "+T("Read-only"))
		}
	}
	ssh := slices.ContainsFunc(spec.Users, func(x shares.User) bool { return x.ID == u.ID && x.SSH })
	yes := func(b bool, on, off string) []string {
		if b {
			return []string{on}
		}
		return []string{off}
	}
	return []item{
		{T("Role"), []string{role}},
		{T("Groups"), or(groups)},
		{T("Features"), or(apps)},
		{T("Folders"), or(folders)},
		{T("Shared folders"), or(shared)},
		{T("SSH sign-in"), yes(ssh, T("Enabled"), T("Not enabled"))},
	}
}

// label is the path for people to read: /mnt/Pool-1/Photos is written as Pool 1/Photos
func (s *Service) label(lang, path string) string {
	vols := s.volumes()
	if s.Net != nil {
		vols = append(vols, s.Net()...)
	}
	best := Volume{}
	for _, v := range vols {
		if (path == v.Path || strings.HasPrefix(path, v.Path+"/")) && len(v.Path) > len(best.Path) {
			best = v
		}
	}
	if best.Path == "" {
		return path
	}
	if best.Pool == shares.System {
		best.Name = i18n.T(lang, best.Name)
	}
	return best.Name + strings.TrimPrefix(path, best.Path)
}

// summaries records the current permissions of every user with a mailbox, compared before and after a change; email is sent only when they changed
func (s *Service) summaries(ctx context.Context) map[int64]string {
	users, err := s.login.Users(ctx)
	if err != nil {
		return nil
	}
	d := s.snapshot()
	out := map[int64]string{}
	for _, u := range users {
		if u.Email == "" {
			continue
		}
		var b strings.Builder
		b.WriteString(u.Name)
		for _, r := range s.rows(i18n.Zh, users, d, u) {
			b.WriteString("\n" + r.name + ":" + strings.Join(r.values, ","))
		}
		out[u.ID] = b.String()
	}
	return out
}

// notifyChanged emails users whose permissions changed; newly created users are handled by the activation email
func (s *Service) notifyChanged(before, after map[int64]string, lang string) {
	for id, now := range after {
		if was, ok := before[id]; ok && was != now {
			go s.sendAccount(id, mailChanged, "", lang)
		}
	}
}

// remember records the web page's address, so emails sent in the background carry the login link.
// Only an admin's own page counts, and only the address the request really came to: a member could otherwise
// point password reset links at another site.
func (s *Service) remember(r *http.Request) {
	if auth.Name(r.Context()) == "" || !auth.IsAdmin(r.Context()) {
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	s.site.Store(scheme + "://" + r.Host)
}

// langFor is the language for emails written to u: the one they chose; when following the system, fallback (the language of the request that triggered this email); Chinese if there is none
func (s *Service) langFor(ctx context.Context, u auth.User, fallback string) string {
	if l := s.login.LangOf(ctx, u.Name); l == i18n.Zh || l == i18n.En {
		return l
	}
	return cmp.Or(fallback, i18n.Zh)
}

// sendAccount sends an account email in the background; nothing is sent if there is no mailbox or the sender mailbox is not set yet
// fallback is the language used when the recipient follows the system language, see langFor
func (s *Service) sendAccount(id int64, kind mailKind, password, fallback string) {
	if s.Mail == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	users, err := s.login.Users(ctx)
	if err != nil {
		return
	}
	i := slices.IndexFunc(users, func(u auth.User) bool { return u.ID == id })
	if i < 0 || users[i].Email == "" {
		return
	}
	site, _ := s.site.Load().(string)
	subject, html, text := s.accountMail(s.langFor(ctx, users[i], fallback), users, users[i], kind, password, site)
	if err := s.Mail(ctx, users[i].Email, subject, html, text, map[string][]byte{"logo": logo}); err != nil {
		if !strings.Contains(err.Error(), "Set up a sender email first") { // compared with the notification module's error
			slog.Warn("account mail", "user", users[i].Name, "err", err)
			s.rec.Record(events.Warn, source, fmt.Sprintf("Couldn't send the email to %s: %v", users[i].Name, err))
		}
		return
	}
	s.rec.Record(events.Info, source, fmt.Sprintf("Emailed %s: %s", users[i].Name, subject))
}

// accountMail writes one account email: subject, HTML version and plain-text version.
// password is the password to tell the user; for password recovery it is the token in the reset link
func (s *Service) accountMail(lang string, users []auth.User, u auth.User, kind mailKind, password, site string) (string, string, string) {
	T := func(m string) string { return i18n.T(lang, m) }
	// translate the format first, then fill in: the name is filled in by the user, so it is not translated
	tf := func(format string, a ...any) string { return fmt.Sprintf(T(format), a...) }
	colon, comma, space := ": ", ", ", " "
	if lang == i18n.Zh {
		colon, comma, space = "\uff1a", "\u3001", "" // full-width colon and enumeration comma
	}
	if p, err := url.Parse(site); err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != "" {
		site = p.Scheme + "://" + p.Host
	} else {
		site = ""
	}
	// the LAN address is written with this machine's LAN IP and port, regardless of which address the administrator opened the web page from
	if s.Inside != nil {
		if in := s.Inside(); in != "" {
			site = in
		}
	}
	// for those who can log in from the internet, give the internet address too
	outside := ""
	if s.Outside != nil && kind != mailSelf && s.login.Effective(u.ID, u.Role, u.Perm).Remote {
		outside = s.Outside()
	}
	// for password recovery the link opens the reset page directly
	target := func(base string) string {
		if kind == mailRecover {
			return base + "/#/reset?token=" + url.QueryEscape(password)
		}
		return base
	}
	type field struct {
		k, v, href string
		secret     bool // password, in large monospace
	}
	var subject, title, intro, note, button string
	link := target(cmp.Or(site, outside)) // address opened by the button
	var creds []field
	short := func(u string) string { return strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://") }
	if site != "" {
		creds = append(creds, field{k: T("Local network address"), v: short(site), href: target(site)})
	}
	if outside != "" && outside != site {
		creds = append(creds, field{k: T("Internet address"), v: short(outside), href: target(outside)})
	}
	creds = append(creds, field{k: T("Username"), v: u.Name})
	perms := true
	switch kind {
	case mailNew:
		subject, title, button = "Your YesNAS account is ready", "Your account is ready", "Sign in to YesNAS"
		intro = "An admin created a YesNAS account for you. Here are your sign-in details and permissions."
		creds = append(creds, field{k: T("Initial password"), v: password, secret: true})
		note = "After you sign in for the first time, click your username in the top-right corner to change your password and turn on two-factor authentication."
	case mailChanged:
		subject, title, button = "Your YesNAS permissions have changed", "Permissions updated", "Open YesNAS"
		intro = "An admin updated your account. Here are your current permissions."
	case mailReset:
		subject, title, button = "Your YesNAS password was reset", "Password reset", "Sign in to YesNAS"
		intro = "An admin reset your password. The new password works for signing in on the web, accessing shared folders, and SSH password authentication."
		creds = append(creds, field{k: T("New password"), v: password, secret: true})
		note = "After you sign in, click your username in the top-right corner and change it to a password only you know."
		perms = false
	case mailSelf:
		subject, title, button = "Your YesNAS password was changed", "Password changed", "Open YesNAS"
		intro = "Your password was just changed. The new password works for signing in on the web, accessing shared folders, and SSH password authentication."
		creds = append(creds, field{k: T("Modified"), v: time.Now().Format("2006-01-02 15:04")})
		note = "If you didn't do this, contact your admin right away."
		perms = false
	case mailRecover:
		subject, title, button = "Reset your YesNAS password", "Reset password", "Set new password"
		intro = "We received a request to reset your password. Click the button below to set a new one. The link is valid for 30 minutes and can be used only once."
		note = "If you didn't request this, you can ignore this email. Your password won't change."
		perms = false
	}
	subject, title, button, intro, note = T(subject), T(title), T(button), T(intro), T(note)
	var list []item
	if perms {
		list = s.rows(lang, users, s.snapshot(), u)
	}

	// plain-text version
	var t strings.Builder
	call := cmp.Or(u.FullName, u.Name)
	fmt.Fprintf(&t, "%s\n\n%s\n%s\n\n", title, tf("Hi %s,", call), intro)
	for _, c := range creds {
		t.WriteString(c.k + colon + cmp.Or(c.href, c.v) + "\n")
	}
	if note != "" {
		t.WriteString("\n" + note + "\n")
	}
	if len(list) > 0 {
		t.WriteString("\n" + T("Your permissions") + "\n")
		for _, r := range list {
			t.WriteString("· " + r.name + colon + strings.Join(r.values, comma) + "\n")
		}
	}
	t.WriteString("\n—— YesNAS · https://yesnas.com\n")

	// HTML version: white card, black white and gray, no colored blocks
	e := htmlpkg.EscapeString
	const font = `-apple-system,BlinkMacSystemFont,'SF Pro Text','Segoe UI','PingFang SC','Microsoft YaHei',sans-serif`
	const mono = `ui-monospace,'SF Mono',SFMono-Regular,Menlo,Consolas,monospace`
	var c strings.Builder
	for i, f := range creds {
		pad := "16px 0"
		if i > 0 {
			pad = "16px 0;border-top:1px solid #ebebed"
		}
		v := `<div style="font-size:16px;font-weight:500;color:#1d1d1f">` + e(f.v) + `</div>`
		switch {
		case f.href != "":
			v = `<a href="` + e(f.href) + `" style="font-size:16px;font-weight:500;color:#0066cc;text-decoration:none">` + e(f.v) + `</a>`
		case f.secret:
			v = `<div style="font-family:` + mono + `;font-size:20px;font-weight:600;letter-spacing:1px;color:#1d1d1f">` + e(f.v) + `</div>`
		}
		c.WriteString(`<tr><td style="padding:` + pad + `"><div style="font-size:12px;color:#86868b;margin-bottom:4px">` + e(f.k) + `</div>` + v + `</td></tr>`)
	}
	var p strings.Builder
	for i, r := range list {
		line := "border-top:1px solid #ebebed;"
		if i == 0 {
			line = ""
		}
		var vs []string
		for _, v := range r.values {
			name, level, ok := strings.Cut(v, " · ")
			if ok {
				v = e(name) + `<span style="color:#86868b"> · ` + e(level) + `</span>`
			} else {
				v = e(v)
			}
			vs = append(vs, `<div style="padding:1px 0">`+v+`</div>`)
		}
		p.WriteString(`<tr><td style="padding:12px 0;` + line + `font-size:14px;color:#86868b;width:96px;vertical-align:top">` + e(r.name) + `</td>` +
			`<td style="padding:12px 0;` + line + `font-size:14px;color:#1d1d1f;text-align:right;vertical-align:top">` + strings.Join(vs, "") + `</td></tr>`)
	}
	h := `<!DOCTYPE html><html><head><meta name="color-scheme" content="light"></head><body style="margin:0;padding:0;background:#f5f5f7">` +
		`<table width="100%" cellpadding="0" cellspacing="0" style="background:#f5f5f7;font-family:` + font + `;-webkit-font-smoothing:antialiased"><tr><td align="center" style="padding:48px 16px">` +
		`<table width="100%" cellpadding="0" cellspacing="0" style="max-width:520px">` +
		// brand
		`<tr><td style="padding:0 8px 24px"><table cellpadding="0" cellspacing="0"><tr><td><img src="cid:logo" width="32" height="32" alt="" style="display:block;border-radius:8px"></td>` +
		`<td style="padding-left:10px;font-size:16px;font-weight:600;color:#1d1d1f;letter-spacing:-.2px">YesNAS</td></tr></table></td></tr>` +
		`<tr><td style="background:#ffffff;border-radius:18px;padding:40px 36px">` +
		`<h1 style="margin:0;font-size:28px;line-height:1.2;font-weight:700;color:#1d1d1f;letter-spacing:-.5px">` + e(title) + `</h1>` +
		`<p style="margin:12px 0 0;font-size:15px;line-height:1.6;color:#6e6e73">` + e(tf("Hi %s.", call)) + space + e(intro) + `</p>` +
		`<table width="100%" cellpadding="0" cellspacing="0" style="margin-top:28px;background:#f5f5f7;border-radius:12px"><tr><td style="padding:4px 20px">` +
		`<table width="100%" cellpadding="0" cellspacing="0">` + c.String() + `</table></td></tr></table>`
	if note != "" {
		h += `<p style="margin:20px 0 0;padding-left:12px;border-left:2px solid #1d1d1f;font-size:13px;line-height:1.6;color:#424245">` + e(note) + `</p>`
	}
	if site != "" {
		h += `<table cellpadding="0" cellspacing="0" style="margin-top:28px"><tr><td style="background:#1d1d1f;border-radius:980px">` +
			`<a href="` + e(link) + `" style="display:inline-block;padding:12px 26px;font-size:15px;font-weight:500;color:#ffffff;text-decoration:none">` + e(button) + ` &rsaquo;</a></td></tr></table>`
	}
	if len(list) > 0 {
		h += `<div style="margin-top:36px;font-size:13px;font-weight:600;color:#1d1d1f">` + e(T("Your permissions")) + `</div>` +
			`<table width="100%" cellpadding="0" cellspacing="0" style="margin-top:8px">` + p.String() + `</table>`
	}
	h += `</td></tr>` +
		// footer
		`<tr><td align="center" style="padding:24px 8px 0;font-size:12px;line-height:1.8;color:#86868b">` + e(T("This email was sent automatically by your YesNAS. Please don't reply.")) + `<br>` +
		`<a href="https://yesnas.com" style="color:#86868b;text-decoration:underline">yesnas.com</a></td></tr>` +
		`</table></td></tr></table></body></html>`
	return subject, h, t.String()
}
