package hubserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/noixdev/hortix/internal/config"
)

// TestHubWiresNotifications sends a test notification through the running
// hub: the API reaches the notify service, which signs the webhook with the
// file's secret and names the hub version.
func TestHubWiresNotifications(t *testing.T) {
	got := make(chan http.Header, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["event"] != "test" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		got <- r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(hook.Close)
	f := testConfig(t)
	f.Users = []config.User{{Username: "admin", Role: "admin", Password: adminPassword}}
	f.Notifications = []config.Channel{{ID: "hook", Type: "webhook",
		Webhook: &config.Webhook{URL: hook.URL + "/x", SigningSecret: "wired-ss"}}}
	h := startHub(t, f, Deps{Version: "9.9.9"})
	c := login(t, h, "admin", adminPassword)
	if resp := c.do(t, http.MethodPost, "/api/v1/notifications/hook/test", ""); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("test send = %d, want 204:\n%s", resp.StatusCode, h.logs)
	}
	hdr := <-got
	if ua := hdr.Get("User-Agent"); ua != "hortix/9.9.9" {
		t.Errorf("user agent = %q", ua)
	}
	if hdr.Get("X-Hortix-Signature") == "" {
		t.Error("the webhook is not signed")
	}
}
