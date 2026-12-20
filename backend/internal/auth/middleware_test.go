package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestTokenInURLOnlyForWebSockets(t *testing.T) {
	tokens := NewTokens([]byte("0123456789abcdef0123456789abcdef"), time.Minute)
	token, _, err := tokens.Issue("user-1")
	if err != nil {
		t.Fatal(err)
	}
	h := Require(tokens)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if UserID(r.Context()) != "user-1" {
			t.Error("wrong user in context")
		}
	}))
	cases := []struct {
		name, url, header, upgrade string
		want                       int
	}{
		{"header", "/", "Bearer " + token, "", 200},
		{"url on a normal request", "/?access_token=" + token, "", "", 401},
		{"url on a websocket upgrade", "/?access_token=" + token, "", "websocket", 200},
		{"nothing", "/", "", "", 401},
		{"wrong scheme", "/", "Basic " + token, "", 401},
		{"garbage", "/", "Bearer nope", "", 401},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, c.url, nil)
		if c.header != "" {
			req.Header.Set("Authorization", c.header)
		}
		if c.upgrade != "" {
			req.Header.Set("Upgrade", c.upgrade)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: status %d, want %d", c.name, rec.Code, c.want)
		}
	}
}

func TestExpiredAndForeignTokensAreRefused(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	expired, _, _ := NewTokens(secret, -time.Hour).Issue("user-1")
	foreign, _, _ := NewTokens([]byte("another-secret-another-secret-xx"), time.Hour).Issue("user-1")
	for name, token := range map[string]string{"expired": expired, "other key": foreign} {
		if _, err := NewTokens(secret, time.Hour).Verify(token); err == nil {
			t.Errorf("%s token was accepted", name)
		}
	}
}

func TestRateLimitPerClient(t *testing.T) {
	l := newIPLimiter(rate.Every(time.Hour), 3)
	h := l.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	call := func(addr string) int {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < 3; i++ {
		if c := call("203.0.113.9:1"); c != 200 {
			t.Fatalf("call %d: %d", i, c)
		}
	}
	if c := call("203.0.113.9:2"); c != 429 {
		t.Errorf("4th call: %d, want 429", c)
	}
	if c := call("203.0.113.10:1"); c != 200 {
		t.Errorf("another client: %d, want 200", c)
	}
	// One IPv6 subscriber owns a whole /64 and can use any address in it.
	for _, a := range []string{"[2001:db8::1]:1", "[2001:db8::2]:1", "[2001:db8::3]:1"} {
		call(a)
	}
	if c := call("[2001:db8::4]:1"); c != 429 {
		t.Errorf("4th address in one /64: %d, want 429", c)
	}
}

func TestPasswordHashing(t *testing.T) {
	h, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword("correct-horse-battery", h); err != nil || !ok {
		t.Errorf("right password: %v, %v", ok, err)
	}
	if ok, err := VerifyPassword("wrong-horse-battery", h); err != nil || ok {
		t.Errorf("wrong password: %v, %v", ok, err)
	}
	if _, err := VerifyPassword("x", "not-a-hash"); err == nil {
		t.Error("a malformed hash gave no error")
	}
}
