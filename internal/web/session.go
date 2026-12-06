package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookieName = "aac_session"
	resetCookieName   = "aac_reset"
)

type sessionManager struct {
	secret           []byte
	trustProxyHeader bool
}

func newSessionManager(secret string, trustProxyHeader bool) *sessionManager {
	key := []byte(strings.TrimSpace(secret))
	if len(key) == 0 {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	return &sessionManager{
		secret:           key,
		trustProxyHeader: trustProxyHeader,
	}
}

// resolveSession returns an opaque, server-authenticated session ID. When behind
// the catalog SSO ingress, X-Temporal-Auth-Subject is hashed into the session
// key; otherwise an HMAC-signed HttpOnly cookie isolates each browser.
func (m *sessionManager) resolveSession(w http.ResponseWriter, r *http.Request) string {
	if m.trustProxyHeader {
		if subject := strings.TrimSpace(r.Header.Get("X-Temporal-Auth-Subject")); subject != "" {
			sum := sha256.Sum256([]byte("sso:" + subject))
			return hex.EncodeToString(sum[:8])
		}
	}

	if c, err := r.Cookie(sessionCookieName); err == nil {
		if id, ok := m.verify(c.Value); ok {
			return id
		}
	}

	id := randomHex(8)
	m.setCookie(w, r, sessionCookieName, m.sign(id))
	return id
}

func (m *sessionManager) resetWatermark(r *http.Request) time.Time {
	c, err := r.Cookie(resetCookieName)
	if err != nil {
		return time.Time{}
	}
	raw, ok := m.verify(c.Value)
	if !ok {
		return time.Time{}
	}
	unixNano, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || unixNano <= 0 {
		return time.Time{}
	}
	return time.Unix(0, unixNano).UTC()
}

func (m *sessionManager) setResetWatermark(w http.ResponseWriter, r *http.Request, ts time.Time) {
	val := strconv.FormatInt(ts.UTC().UnixNano(), 10)
	m.setCookie(w, r, resetCookieName, m.sign(val))
}

func (m *sessionManager) setCookie(w http.ResponseWriter, r *http.Request, name, value string) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   int((7 * 24 * time.Hour).Seconds()),
	})
}

func (m *sessionManager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

func (m *sessionManager) verify(token string) (string, bool) {
	payload, sigB64, ok := strings.Cut(token, ".")
	if !ok || payload == "" || sigB64 == "" {
		return "", false
	}
	got, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	if !hmac.Equal(got, mac.Sum(nil)) {
		return "", false
	}
	return payload, true
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
