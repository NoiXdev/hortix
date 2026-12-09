package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/notify"
)

type deliveryResp struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`
	Error  string    `json:"error"`
}

func TestChannelTestRoute(t *testing.T) {
	f := newFixture(t)
	adminC, viewerC := f.adminCookie(), f.viewerCookie()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: newEmailChannelBody("mail"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := decode[idBody](t, w).ID
	path := "/api/v1/notifications/" + id + "/test"

	if w := f.do(request{method: http.MethodPost, path: path, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("test send: %d %s", w.Code, w.Body)
	}
	if n := f.sender.count(); n != 1 {
		t.Fatalf("sends = %d, want 1", n)
	}

	f.sender.setErr(errors.New("535 authentication failed with " + smtpPassword))
	w = f.do(request{method: http.MethodPost, path: path, cookie: adminC})
	wantProblem(t, w, http.StatusBadGateway, "535 authentication failed with [redacted]")
	if strings.Contains(w.Body.String(), smtpPassword) {
		t.Fatalf("response holds the password: %s", w.Body)
	}

	wantProblem(t, f.do(request{method: http.MethodPost, path: path, cookie: viewerC}), http.StatusForbidden, "")
	wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/notifications/ghost/test", cookie: adminC}),
		http.StatusNotFound, "")
	if n := f.sender.count(); n != 2 {
		t.Fatalf("sends = %d, want 2", n)
	}

	// A send the hub cannot even start (its sealed secret does not open) is
	// a 500, and audited as well.
	if _, err := f.db.Exec(`UPDATE notification_channels SET password_sealed = x'00' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, f.do(request{method: http.MethodPost, path: path, cookie: adminC}), http.StatusInternalServerError, "")

	rows := f.auditRows("channel.test")
	if len(rows) != 3 || !strings.Contains(rows[0], `"outcome":"sent"`) || !strings.Contains(rows[1], `"outcome":"failed"`) ||
		!strings.Contains(rows[2], `"outcome":"error"`) {
		t.Fatalf("audit rows = %q", rows)
	}
	for _, r := range rows {
		if strings.Contains(r, smtpPassword) || strings.Contains(r, "535 authentication") {
			t.Fatalf("audit row %q holds the send error", r)
		}
	}
}

func TestChannelLastDelivery(t *testing.T) {
	f := newFixture(t)
	adminC, viewerC := f.adminCookie(), f.viewerCookie()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: newWebhookChannelBody("hook"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := decode[idBody](t, w).ID
	lastDelivery := func() *deliveryResp {
		t.Helper()
		w := f.do(request{method: http.MethodGet, path: "/api/v1/notifications/" + id, cookie: viewerC})
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"last_delivery":`) {
			t.Fatalf("get: %d %s", w.Code, w.Body)
		}
		one := decode[struct {
			LastDelivery *deliveryResp `json:"last_delivery"`
		}](t, w).LastDelivery
		w = f.do(request{method: http.MethodGet, path: "/api/v1/notifications", cookie: viewerC})
		list := decode[struct {
			Channels []struct {
				LastDelivery *deliveryResp `json:"last_delivery"`
			} `json:"channels"`
		}](t, w).Channels
		if len(list) != 1 || (list[0].LastDelivery == nil) != (one == nil) {
			t.Fatalf("list = %+v, get = %+v", list, one)
		}
		return one
	}
	if d := lastDelivery(); d != nil {
		t.Fatalf("last delivery = %+v, want null", d)
	}

	f.sender.setErr(errors.New("webhook answered 500"))
	ev := notify.Event{Kind: notify.KindAgentOffline, At: t0, AgentID: uuid.New(), AgentName: "web-1"}
	if err := f.notify.Emit(t.Context(), ev, "k"); err != nil {
		t.Fatal(err)
	}
	if err := (&notify.Dispatcher{Service: f.notify}).DispatchDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := lastDelivery(); d == nil || d.Status != "pending" || d.Error != "webhook answered 500" || !d.At.Equal(t0) {
		t.Fatalf("last delivery = %+v, want the pending error", d)
	}
	f.sender.setErr(nil)
	f.clk.Add(time.Minute)
	if err := (&notify.Dispatcher{Service: f.notify}).DispatchDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := lastDelivery(); d == nil || d.Status != "sent" || d.Error != "" || !d.At.Equal(t0.Add(time.Minute)) {
		t.Fatalf("last delivery = %+v, want sent", d)
	}
}
