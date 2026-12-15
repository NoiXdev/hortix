package api

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// Real age recipients: the catalog parses every key it stores.
const (
	recipientA = "age1gteuvz0fhznm2sp6qlaysdje4twtg3064xa2vprj40fl5u3nj3nswmdg92"
	recipientB = "age1wcetnf7y40kgc9u5l245trwfgcvhmh3vcrgkenmrs4hp5hsdvsmqcj895v"
)

type agentKeyEntry struct {
	Recipient string `json:"recipient"`
	Managed   bool   `json:"managed"`
}

type agentEncryption struct {
	HubWide []string        `json:"hub_wide"`
	Keys    []agentKeyEntry `json:"keys"`
	Problem string          `json:"problem"`
}

// agentEncryptionOf reads the encryption section of the agent's detail.
func (f *fixture) agentEncryptionOf(c *http.Cookie, id uuid.UUID) agentEncryption {
	f.t.Helper()
	w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/" + id.String(), cookie: c})
	if w.Code != http.StatusOK {
		f.t.Fatalf("get agent: %d %s", w.Code, w.Body)
	}
	return decode[struct {
		Encryption agentEncryption `json:"encryption"`
	}](f.t, w).Encryption
}

// agentKeysFile is managedFile with config keys for the hosts named web.
func agentKeysFile(recipients ...string) config.File {
	file := managedFile()
	file.Encryption.Agents = []config.AgentKeys{{Name: "web", Recipients: recipients}}
	return file
}

func putRecipientsPath(id uuid.UUID) string {
	return "/api/v1/agents/" + id.String() + "/recipients"
}

// The host page shows the hub-wide keys, then the host's config keys
// (managed), then its own; a name two hosts share shows the problem and
// applies no config keys.
func TestGetAgentEncryption(t *testing.T) {
	f := newFixture(t)
	web := f.enrollAgent("web")
	viewerC := f.viewerCookie()
	hubWide := []string{"age1hubrecipient", "age1extrarecipient"}

	got := f.agentEncryptionOf(viewerC, web)
	if !reflect.DeepEqual(got, agentEncryption{HubWide: hubWide, Keys: []agentKeyEntry{}}) {
		t.Fatalf("encryption without keys = %+v", got)
	}
	w := f.do(request{method: http.MethodGet, path: "/api/v1/agents/" + web.String(), cookie: viewerC})
	if !strings.Contains(w.Body.String(), `"keys":[]`) || !strings.Contains(w.Body.String(), `"problem":""`) {
		t.Errorf("body = %s, want an empty keys array and an empty problem", w.Body)
	}

	if _, err := f.cat.Reconcile(t.Context(), agentKeysFile(recipientA)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cat.SetAgentRecipients(t.Context(), web, []string{recipientB}); err != nil {
		t.Fatal(err)
	}
	want := agentEncryption{HubWide: hubWide, Keys: []agentKeyEntry{{recipientA, true}, {recipientB, false}}}
	if got := f.agentEncryptionOf(viewerC, web); !reflect.DeepEqual(got, want) {
		t.Fatalf("encryption = %+v, want %+v", got, want)
	}

	twin := f.enrollAgent("web")
	ambiguous := "encryption keys from the config file match more than one host named web; rename the hosts"
	for _, id := range []uuid.UUID{web, twin} {
		got := f.agentEncryptionOf(viewerC, id)
		var wantKeys []agentKeyEntry
		if id == web {
			wantKeys = []agentKeyEntry{{recipientB, false}}
		} else {
			wantKeys = []agentKeyEntry{}
		}
		if got.Problem != ambiguous || !reflect.DeepEqual(got.Keys, wantKeys) {
			t.Fatalf("agent %s: encryption = %+v, want keys %v and the problem", id, got, wantKeys)
		}
	}
}

// An admin replaces the host's own keys: entries are trimmed, blanks
// skipped, the stored list is audited and only that agent's policy is
// pushed; an invalid list is refused naming the field and changes nothing.
func TestPutAgentRecipientsInput(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tooMany := make([]string, 33)
	for i := range tooMany {
		tooMany[i] = recipientA
	}
	tests := []struct {
		name       string
		recipients []string
		wantStatus int
		wantStored []string // on success
		wantDetail string   // substring of the 422 detail
	}{
		{"trimmed, blank skipped", []string{" " + recipientA + " \r", ""}, http.StatusNoContent, []string{recipientA}, ""},
		{"post-quantum key", []string{recipientB, hybrid.Recipient().String()}, http.StatusUnprocessableEntity, nil,
			"recipients[1]: post-quantum keys cannot be combined with the hub's key; use an X25519 key (age1...)"},
		{"empty clears", []string{}, http.StatusNoContent, nil, ""},
		{"not a recipient", []string{"nope"}, http.StatusUnprocessableEntity, nil, "recipients[0]: invalid age recipient"},
		{"comment line", []string{"# note\n" + recipientA}, http.StatusUnprocessableEntity, nil, "recipients[0]: invalid age recipient: must be a single line"},
		{"too many", tooMany, http.StatusUnprocessableEntity, nil, "recipients: at most 32 keys"},
		{"too long", []string{recipientA + strings.Repeat(" ", 2049-len(recipientA))}, http.StatusUnprocessableEntity, nil, "recipients[0]: at most 2048 characters"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			web := f.enrollAgent("web")
			adminC := f.adminCookie()
			before := []string{recipientB, recipientA}
			if _, err := f.cat.SetAgentRecipients(context.Background(), web, before); err != nil {
				t.Fatal(err)
			}

			w := f.do(request{method: http.MethodPut, path: putRecipientsPath(web),
				body: map[string]any{"recipients": tt.recipients}, cookie: adminC})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
			ar, err := f.cat.AgentRecipients(context.Background(), web)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantStatus != http.StatusNoContent {
				if p := decode[problem](t, w); !strings.Contains(p.Detail, tt.wantDetail) {
					t.Errorf("detail = %q, want it to contain %q", p.Detail, tt.wantDetail)
				}
				if !reflect.DeepEqual(ar.Own, before) {
					t.Errorf("own after a refused put = %v, want %v", ar.Own, before)
				}
				f.noPush("a refused put")
				if rows := f.auditRows("agent.recipients"); len(rows) != 0 {
					t.Errorf("audit rows = %q, want none", rows)
				}
				return
			}
			if !reflect.DeepEqual(ar.Own, tt.wantStored) {
				t.Fatalf("own = %v, want %v", ar.Own, tt.wantStored)
			}
			if got := f.waitPush(); got != web.String() {
				t.Errorf("push = %q, want the agent %s", got, web)
			}
			rows := f.auditRows("agent.recipients")
			wantDetail := `{"recipients":[]}`
			if len(tt.wantStored) > 0 {
				wantDetail = `{"recipients":["` + strings.Join(tt.wantStored, `","`) + `"]}`
			}
			if len(rows) != 1 || rows[0] != "admin agent.recipients "+web.String()+" "+wantDetail {
				t.Errorf("audit rows = %q, want one with %s", rows, wantDetail)
			}
		})
	}
}

func TestPutAgentRecipientsRefused(t *testing.T) {
	f := newFixture(t)
	web := f.enrollAgent("web")
	gone := f.enrollAgent("gone")
	if err := f.enroll.Revoke(context.Background(), gone); err != nil {
		t.Fatal(err)
	}
	adminC := f.adminCookie()
	body := map[string]any{"recipients": []string{recipientA}}
	tests := []struct {
		name       string
		path       string
		body       any
		cookie     *http.Cookie
		wantStatus int
	}{
		{"viewer", putRecipientsPath(web), body, f.viewerCookie(), http.StatusForbidden},
		{"anonymous", putRecipientsPath(web), body, nil, http.StatusUnauthorized},
		{"unknown agent", putRecipientsPath(uuid.New()), body, adminC, http.StatusNotFound},
		{"malformed id", "/api/v1/agents/web/recipients", body, adminC, http.StatusNotFound},
		{"revoked agent", putRecipientsPath(gone), body, adminC, http.StatusNotFound},
		{"missing list", putRecipientsPath(web), map[string]any{}, adminC, http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodPut, path: tt.path, body: tt.body, cookie: tt.cookie})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
		})
	}
	f.noPush("refused puts")
	if ar, err := f.cat.AgentRecipients(context.Background(), web); err != nil || len(ar.Own) != 0 {
		t.Fatalf("own = %v (%v), want none", ar.Own, err)
	}
}
