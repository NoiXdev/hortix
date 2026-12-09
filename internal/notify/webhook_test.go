package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/noixdev/hortix/internal/catalog"
)

func hookChannel(url string) catalog.Channel {
	return catalog.Channel{ID: "h1", Name: "hook", Type: "webhook", Language: "en", Webhook: catalog.WebhookSettings{URL: url}}
}

// hookRequest is one request a test webhook received.
type hookRequest struct {
	Method string
	Header http.Header
	Body   []byte
}

func TestWebhookSender(t *testing.T) {
	msg := Render(Event{Kind: KindRunFailed, At: t0, AgentID: renderAgent, AgentName: "web-1", Job: "app"}, "en", "")
	var (
		mu  sync.Mutex
		got []hookRequest
	)
	var redirected atomic.Bool
	mux := http.NewServeMux()
	record := func(r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, hookRequest{Method: r.Method, Header: r.Header.Clone(), Body: b})
		mu.Unlock()
	}
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("/fail", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "upstream broke "+strings.Repeat("x", 10000))
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		http.Redirect(w, r, "/target", http.StatusFound)
	})
	mux.HandleFunc("/target", func(w http.ResponseWriter, _ *http.Request) {
		redirected.Store(true)
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	last := func() hookRequest {
		mu.Lock()
		defer mu.Unlock()
		return got[len(got)-1]
	}
	s := &WebhookSender{Client: srv.Client(), Version: "1.2.3"}

	t.Run("signed", func(t *testing.T) {
		if err := s.Send(t.Context(), hookChannel(srv.URL+"/ok"), Secrets{SigningSecret: testSigning}, msg); err != nil {
			t.Fatalf("send: %v", err)
		}
		r := last()
		if r.Method != http.MethodPost || string(r.Body) != string(msg.JSON) {
			t.Fatalf("request = %s %s", r.Method, r.Body)
		}
		for k, want := range map[string]string{
			"Content-Type": "application/json", "User-Agent": "hortix/1.2.3", "X-Hortix-Event": "run_failed",
		} {
			if v := r.Header.Get(k); v != want {
				t.Errorf("%s = %q, want %q", k, v, want)
			}
		}
		mac := hmac.New(sha256.New, []byte(testSigning))
		mac.Write(r.Body)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if sig := r.Header.Get("X-Hortix-Signature"); !hmac.Equal([]byte(sig), []byte(want)) {
			t.Errorf("signature = %q, want %q", sig, want)
		}
	})

	t.Run("delivery id", func(t *testing.T) {
		m := msg
		m.ID = "row-1"
		if err := s.Send(t.Context(), hookChannel(srv.URL+"/ok"), Secrets{}, m); err != nil {
			t.Fatalf("send: %v", err)
		}
		if v := last().Header.Get("X-Hortix-Delivery"); v != "row-1" {
			t.Fatalf("X-Hortix-Delivery = %q, want row-1", v)
		}
	})

	t.Run("unsigned", func(t *testing.T) {
		if err := s.Send(t.Context(), hookChannel(srv.URL+"/ok"), Secrets{}, msg); err != nil {
			t.Fatalf("send: %v", err)
		}
		if sig, ok := last().Header["X-Hortix-Signature"]; ok {
			t.Fatalf("signature header %q without a secret", sig)
		}
	})

	t.Run("a 500 is an error with the body cut", func(t *testing.T) {
		err := s.Send(t.Context(), hookChannel(srv.URL+"/fail"), Secrets{}, msg)
		if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "upstream broke") {
			t.Fatalf("error = %v", err)
		}
		if len(err.Error()) > 4096+200 {
			t.Fatalf("error is %d bytes, want the body cut at 4 KiB", len(err.Error()))
		}
	})

	t.Run("a redirect is not followed", func(t *testing.T) {
		err := s.Send(t.Context(), hookChannel(srv.URL+"/redirect"), Secrets{}, msg)
		if err == nil || !strings.Contains(err.Error(), "302") {
			t.Fatalf("error = %v, want a 302 error", err)
		}
		if redirected.Load() {
			t.Fatal("redirect followed")
		}
	})

	t.Run("a default client follows no redirect either", func(t *testing.T) {
		d := &WebhookSender{Version: "1.2.3"}
		if err := d.Send(t.Context(), hookChannel(srv.URL+"/redirect"), Secrets{}, msg); err == nil {
			t.Fatal("want an error")
		}
		if redirected.Load() {
			t.Fatal("redirect followed")
		}
	})

	t.Run("a transport error does not name the URL's path", func(t *testing.T) {
		err := s.Send(t.Context(), hookChannel("http://127.0.0.1:1/secret-token-path"), Secrets{}, msg)
		if err == nil || strings.Contains(err.Error(), "secret-token-path") {
			t.Fatalf("error = %v, want one without the path", err)
		}
	})
}
