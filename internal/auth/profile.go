package auth

// What people may change about themselves: the full name, and the email address with their password. The username and the role stay with the admins.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"slices"
	"strings"

	"yesnas/internal/events"
	"yesnas/internal/httpx"
)

type profile struct {
	Name     string `json:"name"`
	FullName string `json:"fullName"`
	Email    string `json:"email"`
}

// CleanFullName trims leading and trailing whitespace, at most 32 characters
func CleanFullName(v string) string {
	r := []rune(strings.TrimSpace(v))
	return string(r[:min(len(r), 32)])
}

// CheckEmail accepts one plain address, or none
func CheckEmail(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	if a, err := mail.ParseAddress(v); err != nil || a.Address != v {
		return errors.New("Invalid email address")
	}
	return nil
}

func (s *Service) profile(w http.ResponseWriter, r *http.Request) {
	got, err := s.member(r)
	if err != nil {
		unavailable(w, err)
		return
	}
	if got.name == "" {
		httpx.Fail(w, http.StatusUnauthorized, "Sign in first")
		return
	}
	users, err := s.store.list(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	i := slices.IndexFunc(users, func(u User) bool { return u.ID == got.id })
	if i < 0 {
		httpx.Fail(w, http.StatusNotFound, errNoUser.Error())
		return
	}
	u := users[i]
	if r.Method == http.MethodGet {
		httpx.JSON(w, profile{u.Name, u.FullName, u.Email})
		return
	}
	var in struct {
		FullName string `json:"fullName"`
		Email    string `json:"email"`
		Password string `json:"password"` // needed for another email address: a new password can be asked for there
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in) != nil || len(in.Password) > maxLength {
		httpx.Fail(w, http.StatusBadRequest, "Invalid request")
		return
	}
	full, email := CleanFullName(in.FullName), strings.TrimSpace(in.Email)
	if email != u.Email {
		if err := CheckEmail(email); err != nil {
			httpx.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.hashing.Lock()
		_, ok := s.check(w, r, u.Name, in.Password, "Incorrect password")
		s.hashing.Unlock()
		if !ok {
			return
		}
		if email != "" && slices.ContainsFunc(users, func(o User) bool { return o.ID != u.ID && strings.EqualFold(o.Email, email) }) {
			httpx.Fail(w, http.StatusConflict, "Another account already uses this email address")
			return
		}
	}
	if err := s.store.setProfile(r.Context(), u.ID, full, email); err != nil {
		unavailable(w, err)
		return
	}
	if email != u.Email {
		s.rec.Record(events.Info, "Accounts", u.Name+" changed their email address")
	}
	httpx.JSON(w, profile{u.Name, full, email})
}
