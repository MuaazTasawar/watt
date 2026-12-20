package httpx

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MuaazTasawar/watt/backend/internal/metrics"
)

// remoteSeen returns the client address a handler sees.
func remoteSeen(trustProxy bool, peer string, forwarded ...string) string {
	r := NewRouter(slog.New(slog.DiscardHandler), trustProxy)
	var seen string
	r.Get("/", func(_ http.ResponseWriter, r *http.Request) { seen = r.RemoteAddr })
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = peer
	for _, f := range forwarded {
		req.Header.Add("X-Forwarded-For", f)
	}
	req.Header.Set("X-Real-IP", "6.6.6.6")
	req.Header.Set("True-Client-IP", "6.6.6.6")
	r.ServeHTTP(httptest.NewRecorder(), req)
	return seen
}

func TestClientAddressCannotBeForged(t *testing.T) {
	const peer = "172.18.0.5:4000"
	cases := []struct {
		name  string
		trust bool
		xff   []string
		want  string
	}{
		{"no proxy: header ignored", false, []string{"1.2.3.4"}, peer},
		{"proxy: its entry is used", true, []string{"203.0.113.9"}, "203.0.113.9:0"},
		{"proxy: forged entries before it are ignored", true, []string{"1.2.3.4, 5.6.7.8, 203.0.113.9"}, "203.0.113.9:0"},
		{"proxy: forged extra header line is ignored", true, []string{"1.2.3.4", "203.0.113.9"}, "203.0.113.9:0"},
		{"proxy: IPv6", true, []string{"2001:db8::1"}, "[2001:db8::1]:0"},
		{"proxy: garbage falls back to the peer", true, []string{"not-an-ip"}, peer},
		{"proxy: no header", true, nil, peer},
	}
	for _, c := range cases {
		if got := remoteSeen(c.trust, peer, c.xff...); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestMetricLabelsAreBounded(t *testing.T) {
	r := NewRouter(slog.New(slog.DiscardHandler), false)
	r.Get("/things/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/things/secret-id-1", nil),
		httptest.NewRequest(http.MethodGet, "/made/up/path", nil),
		httptest.NewRequest("INVENTED", "/things/1", nil),
	} {
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	page := rec.Body.String()
	if want := `watt_http_requests_total{method="GET",route="/things/{id}",status="418"} 1`; !strings.Contains(page, want) {
		t.Errorf("missing %s", want)
	}
	for _, leaked := range []string{"secret-id-1", "made/up", "INVENTED"} {
		if strings.Contains(page, leaked) {
			t.Errorf("client-controlled value %q became a label", leaked)
		}
	}
}
