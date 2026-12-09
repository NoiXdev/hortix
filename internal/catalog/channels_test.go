package catalog

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

const (
	channelPassword = `SELECT password_sealed FROM notification_channels WHERE id = ?`
	channelSigning  = `SELECT signing_secret_sealed FROM notification_channels WHERE id = ?`
	channelBlobs    = `SELECT length(password_sealed), length(signing_secret_sealed) FROM notification_channels WHERE id = ?`
)

func emailChannel(name string) Channel {
	return Channel{Name: name, Type: "email", Events: []string{"run_failed", "agent_offline"},
		Email: EmailSettings{Host: "smtp.example.com", Port: 587, Username: "hortix", Password: "PW-" + name,
			From: "hortix@example.com", To: []string{"ops@example.com", "dev@example.com"}}}
}

func webhookChannel(name string) Channel {
	return Channel{Name: name, Type: "webhook", Language: "de",
		Webhook: WebhookSettings{URL: "https://hooks.example.com/" + name, SigningSecret: "SS-" + name}}
}

func (f *fixture) createChannel(t *testing.T, ch Channel) Channel {
	t.Helper()
	got, err := f.cat.CreateChannel(context.Background(), ch)
	if err != nil {
		t.Fatalf("create channel %s: %v", ch.Name, err)
	}
	return got
}

// channelBlobLengths returns the lengths of a channel's sealed password and
// signing secret.
func (f *fixture) channelBlobLengths(t *testing.T, id string) [2]int {
	t.Helper()
	var n [2]int
	if err := f.db.QueryRow(channelBlobs, id).Scan(&n[0], &n[1]); err != nil {
		t.Fatalf("read channel blobs: %v", err)
	}
	return n
}

func TestCatalogChannelCRUD(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	created := f.createChannel(t, emailChannel("ops"))
	if _, err := uuid.Parse(created.ID); err != nil {
		t.Fatalf("id %q is not a UUID: %v", created.ID, err)
	}
	want := emailChannel("ops")
	want.ID, want.Language, want.Email.Security, want.Email.Password = created.ID, "en", "starttls", ""
	want.HasPassword = true
	want.CreatedAt, want.UpdatedAt = f.clk.now(), f.clk.now()
	if !reflect.DeepEqual(created, want) {
		t.Fatalf("created = %+v, want %+v", created, want)
	}
	got, err := f.cat.GetChannel(ctx, created.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("get = %+v, %v; want %+v", got, err, want)
	}
	if s := f.secret(t, channelPassword, created.ID, "channel:"+created.ID+":password"); s != "PW-ops" {
		t.Fatalf("password = %q, want PW-ops", s)
	}
	if n := f.channelBlobLengths(t, created.ID); n[1] != 0 {
		t.Fatalf("blob lengths = %v, want no signing secret", n)
	}

	// An update with an empty password keeps it; every event is stored as
	// none (all), and the type may be left out.
	f.clk.advance(time.Minute)
	upd := got
	upd.Name, upd.Type, upd.Events, upd.Email.To = "ops-2", "", nil, []string{"ops@example.com"}
	renamed, err := f.cat.UpdateChannel(ctx, upd)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if renamed.Name != "ops-2" || renamed.Type != "email" || renamed.Events != nil || !renamed.HasPassword ||
		!reflect.DeepEqual(renamed.Email.To, []string{"ops@example.com"}) ||
		!renamed.UpdatedAt.Equal(f.clk.now()) || !renamed.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("renamed = %+v", renamed)
	}
	if s := f.secret(t, channelPassword, created.ID, "channel:"+created.ID+":password"); s != "PW-ops" {
		t.Fatalf("password after rename = %q, want kept", s)
	}

	// A new password replaces the stored one.
	upd = renamed
	upd.Email.Password = "PW-new"
	if _, err := f.cat.UpdateChannel(ctx, upd); err != nil {
		t.Fatalf("update password: %v", err)
	}
	if pw, ss, err := f.cat.ChannelSecrets(ctx, created.ID); err != nil || pw != "PW-new" || ss != "" {
		t.Fatalf("secrets = %q, %q, %v; want PW-new and none", pw, ss, err)
	}

	// Dropping the username drops the password with it.
	upd.Email.Username, upd.Email.Password = "", ""
	noLogin, err := f.cat.UpdateChannel(ctx, upd)
	if err != nil || noLogin.HasPassword || noLogin.Email.Username != "" {
		t.Fatalf("without login = %+v, %v", noLogin, err)
	}
	if n := f.channelBlobLengths(t, created.ID); n != [2]int{} {
		t.Fatalf("blob lengths = %v, want the password cleared", n)
	}
	upd.Email.Username, upd.Email.Password = "hortix", "PW-new"
	if _, err := f.cat.UpdateChannel(ctx, upd); err != nil {
		t.Fatalf("restore login: %v", err)
	}

	// The type cannot change.
	toHook := webhookChannel("ops-2")
	toHook.ID = created.ID
	if _, err := f.cat.UpdateChannel(ctx, toHook); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "type: cannot change") {
		t.Fatalf("type change: err = %v, want ErrInvalid with \"type: cannot change\"", err)
	}

	// A webhook stores its signing secret only.
	hook := f.createChannel(t, webhookChannel("hook"))
	if hook.Language != "de" || !hook.HasSigningSecret || hook.HasPassword || hook.Webhook.SigningSecret != "" ||
		hook.Webhook.URL != "https://hooks.example.com/hook" || hook.Email.To != nil {
		t.Fatalf("hook = %+v", hook)
	}
	if s := f.secret(t, channelSigning, hook.ID, "channel:"+hook.ID+":signing_secret"); s != "SS-hook" {
		t.Fatalf("signing secret = %q", s)
	}

	// A duplicate reseals the secrets under the new id.
	dup, err := f.cat.DuplicateChannel(ctx, created.ID, "ops-copy")
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if dup.ID == created.ID || dup.Name != "ops-copy" || dup.Managed || !dup.HasPassword || dup.Email.Host != "smtp.example.com" {
		t.Fatalf("duplicate = %+v", dup)
	}
	if s := f.secret(t, channelPassword, dup.ID, "channel:"+dup.ID+":password"); s != "PW-new" {
		t.Fatalf("duplicate password = %q, want the resealed copy", s)
	}

	list, err := f.cat.ListChannels(ctx)
	if err != nil || len(list) != 3 || list[0].Name != "hook" || list[1].Name != "ops-2" || list[2].Name != "ops-copy" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	for _, ch := range list {
		if ch.Email.Password != "" || ch.Webhook.SigningSecret != "" {
			t.Fatalf("list returns a secret: %+v", ch)
		}
	}

	if err := f.cat.DeleteChannel(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := f.cat.GetChannel(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.cat.ChannelSecrets(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("secrets after delete: err = %v, want ErrNotFound", err)
	}
}

func TestChannelInvalid(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	existing := f.createChannel(t, emailChannel("taken"))
	noLogin := emailChannel("nologin")
	noLogin.Email.Username, noLogin.Email.Password = "", ""
	noLogin = f.createChannel(t, noLogin)

	tests := []struct {
		name string
		run  func() error
		want string
	}{
		{"create without name", func() error {
			_, err := f.cat.CreateChannel(ctx, emailChannel(""))
			return err
		}, "name: required"},
		{"create with taken name", func() error {
			_, err := f.cat.CreateChannel(ctx, emailChannel("taken"))
			return err
		}, `name: "taken" is already used`},
		{"create unknown type", func() error {
			ch := emailChannel("x")
			ch.Type = "slack"
			_, err := f.cat.CreateChannel(ctx, ch)
			return err
		}, `type: unknown type "slack" (use email or webhook)`},
		{"create username without password", func() error {
			ch := emailChannel("x")
			ch.Email.Password = ""
			_, err := f.cat.CreateChannel(ctx, ch)
			return err
		}, "email.password: required with a username"},
		{"update adds a username without password", func() error {
			ch := noLogin
			ch.Email.Username = "u"
			_, err := f.cat.UpdateChannel(ctx, ch)
			return err
		}, "email.password: required with a username"},
		{"update unknown event", func() error {
			ch := existing
			ch.Events = []string{"test"}
			_, err := f.cat.UpdateChannel(ctx, ch)
			return err
		}, `events[0]: unknown event "test"`},
		{"duplicate onto taken name", func() error {
			_, err := f.cat.DuplicateChannel(ctx, existing.ID, "taken")
			return err
		}, `name: "taken" is already used`},
		{"duplicate without name", func() error {
			_, err := f.cat.DuplicateChannel(ctx, existing.ID, "")
			return err
		}, "name: required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "PW-") {
				t.Fatalf("err = %v leaks a secret", err)
			}
		})
	}
	if _, err := f.cat.UpdateChannel(ctx, Channel{ID: "nope", Name: "n", Type: "email"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: err = %v, want ErrNotFound", err)
	}
	if _, err := f.cat.DuplicateChannel(ctx, "nope", "n"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("duplicate unknown: err = %v, want ErrNotFound", err)
	}
}

func TestChannelInUse(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	used := f.createChannel(t, emailChannel("used"))
	other := f.createChannel(t, webhookChannel("other"))
	free := f.createChannel(t, webhookChannel("free"))
	for _, p := range []Policy{
		{Name: "beta", Schedule: "@daily", ChannelIDs: []string{other.ID, used.ID}},
		{Name: "alpha", Schedule: "@daily", ChannelIDs: []string{used.ID}},
	} {
		if _, err := f.cat.CreatePolicy(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	wantInUse(t, f.cat.DeleteChannel(ctx, used.ID), "alpha", "beta")
	wantInUse(t, f.cat.DeleteChannel(ctx, other.ID), "beta")
	if _, err := f.cat.GetChannel(ctx, used.ID); err != nil {
		t.Fatalf("channel gone after refused delete: %v", err)
	}
	usedBy, err := f.cat.ChannelUsedBy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string][]string{used.ID: {"alpha", "beta"}, other.ID: {"beta"}}; !reflect.DeepEqual(usedBy, want) {
		t.Fatalf("used by = %v, want %v", usedBy, want)
	}
	if err := f.cat.DeleteChannel(ctx, free.ID); err != nil {
		t.Fatalf("delete free channel: %v", err)
	}
}

func TestPolicyChannelIDs(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a := f.createChannel(t, emailChannel("a"))
	b := f.createChannel(t, webhookChannel("b"))

	p, err := f.cat.CreatePolicy(ctx, Policy{Name: "nightly", Schedule: "@daily", ChannelIDs: []string{b.ID, a.ID, b.ID}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	both := uniqueSorted([]string{a.ID, b.ID})
	if !reflect.DeepEqual(p.ChannelIDs, both) {
		t.Fatalf("channel ids = %v, want %v (sorted, de-duplicated)", p.ChannelIDs, both)
	}
	list, err := f.cat.ListPolicies(ctx)
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].ChannelIDs, both) {
		t.Fatalf("list = %+v, %v", list, err)
	}

	dup, err := f.cat.DuplicatePolicy(ctx, p.ID, "copy")
	if err != nil || !reflect.DeepEqual(dup.ChannelIDs, both) {
		t.Fatalf("duplicate = %+v, %v", dup, err)
	}

	p.ChannelIDs = []string{a.ID}
	if got, err := f.cat.UpdatePolicy(ctx, p); err != nil || !reflect.DeepEqual(got.ChannelIDs, []string{a.ID}) {
		t.Fatalf("update = %+v, %v", got, err)
	}
	p.ChannelIDs = nil
	if got, err := f.cat.UpdatePolicy(ctx, p); err != nil || got.ChannelIDs != nil {
		t.Fatalf("clear = %+v, %v", got, err)
	}

	p.ChannelIDs = []string{"ghost"}
	if _, err := f.cat.UpdatePolicy(ctx, p); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), `notifications[0]: unknown notification channel "ghost"`) {
		t.Fatalf("unknown channel: err = %v", err)
	}

	// Deleting a policy releases its channels.
	if err := f.cat.DeletePolicy(ctx, dup.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.cat.DeleteChannel(ctx, b.ID); err != nil {
		t.Fatalf("delete released channel: %v", err)
	}

	// The channels are hub-only: the agent's effective policy and its
	// revision do not depend on them.
	agent := f.addAgent(t, "web")
	before, err := f.cat.Effective(ctx, agent, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	p.ChannelIDs = []string{a.ID}
	if _, err := f.cat.UpdatePolicy(ctx, p); err != nil {
		t.Fatal(err)
	}
	after, err := f.cat.Effective(ctx, agent, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if before.GetRevision() != after.GetRevision() {
		t.Fatalf("revision changed with the channels: %s -> %s", before.GetRevision(), after.GetRevision())
	}
}

// channelFile is baseFile plus a managed e-mail channel "ops" routed by the
// nightly policy and a managed webhook "hook" used by no policy.
func channelFile(password string) config.File {
	return fileWith(func(f *config.File) {
		f.Notifications = []config.Channel{
			{ID: "ops", Name: "Ops", Type: "email", Events: []string{"run_failed"}, Email: &config.Email{
				Host: "smtp.example.com", Port: 465, Security: "tls", Username: "hortix", Password: password,
				From: "hortix@example.com", To: []string{"ops@example.com"}}},
			{ID: "hook", Type: "webhook", Webhook: &config.Webhook{URL: "https://hooks.example.com/x", SigningSecret: "file-ss"}},
		}
		f.Policies[0].Notifications = []string{"ops"}
	})
}

func TestReconcileChannels(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.reconcile(t, channelFile("file-pw-1"))

	want := Channel{ID: "ops", Name: "Ops", Type: "email", Language: "en", Events: []string{"run_failed"},
		Email: EmailSettings{Host: "smtp.example.com", Port: 465, Security: "tls", Username: "hortix",
			From: "hortix@example.com", To: []string{"ops@example.com"}},
		Managed: true, HasPassword: true, CreatedAt: f.clk.now(), UpdatedAt: f.clk.now()}
	if got, err := f.cat.GetChannel(ctx, "ops"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("channel = %+v, %v; want %+v", got, err, want)
	}
	if hook, err := f.cat.GetChannel(ctx, "hook"); err != nil || hook.Name != "hook" || !hook.HasSigningSecret || !hook.Managed {
		t.Fatalf("hook = %+v, %v", hook, err)
	}
	if pw, _, err := f.cat.ChannelSecrets(ctx, "ops"); err != nil || pw != "file-pw-1" {
		t.Fatalf("password = %q, %v", pw, err)
	}
	if got := f.policy(t, "nightly").ChannelIDs; !reflect.DeepEqual(got, []string{"ops"}) {
		t.Fatalf("policy channels = %v", got)
	}

	// Managed channels are read-only; a copy is not.
	ops, _ := f.cat.GetChannel(ctx, "ops")
	var m ErrManaged
	if _, err := f.cat.UpdateChannel(ctx, ops); !errors.As(err, &m) || m.Path != "/etc/hortix/hortix.yml" {
		t.Fatalf("update managed: err = %v, want ErrManaged", err)
	}
	if err := f.cat.DeleteChannel(ctx, "hook"); !errors.As(err, &m) {
		t.Fatalf("delete managed: err = %v, want ErrManaged", err)
	}
	dup, err := f.cat.DuplicateChannel(ctx, "ops", "Ops copy")
	if err != nil || dup.Managed {
		t.Fatalf("duplicate = %+v, %v", dup, err)
	}
	if s := f.secret(t, channelPassword, dup.ID, "channel:"+dup.ID+":password"); s != "file-pw-1" {
		t.Fatalf("duplicate password = %q", s)
	}

	// The same file changes nothing.
	f.clk.advance(time.Minute)
	var sealedBefore []byte
	if err := f.db.QueryRow(channelPassword, "ops").Scan(&sealedBefore); err != nil {
		t.Fatal(err)
	}
	if warns := f.reconcile(t, channelFile("file-pw-1")); len(warns) != 0 {
		t.Fatalf("warnings = %q", warns)
	}
	if got, _ := f.cat.GetChannel(ctx, "ops"); !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("unchanged file touched the channel: %+v", got)
	}
	var sealedAfter []byte
	if err := f.db.QueryRow(channelPassword, "ops").Scan(&sealedAfter); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sealedAfter, sealedBefore) {
		t.Fatal("unchanged file resealed the password")
	}
	if got := f.policy(t, "nightly"); got.ConfigRemoved {
		t.Fatalf("policy = %+v", got)
	}

	// A file edit changes the channel and reseals a new password; dropping
	// the login clears it.
	f.reconcile(t, fileWith(func(file *config.File) {
		*file = channelFile("file-pw-2")
		file.Notifications[0].Name = "Operations"
		file.Notifications[0].Language = "de"
		file.Notifications[0].Email.To = []string{"a@example.com", "b@example.com"}
	}))
	got, _ := f.cat.GetChannel(ctx, "ops")
	if got.Name != "Operations" || got.Language != "de" || !reflect.DeepEqual(got.Email.To, []string{"a@example.com", "b@example.com"}) ||
		!got.UpdatedAt.Equal(f.clk.now()) {
		t.Fatalf("after edit = %+v", got)
	}
	if got, _, _ := f.cat.ChannelSecrets(ctx, "ops"); got != "file-pw-2" {
		t.Fatalf("password after edit = %q", got)
	}
	f.reconcile(t, fileWith(func(file *config.File) {
		*file = channelFile("")
		file.Notifications[0].Email.Username = ""
	}))
	if got, _ := f.cat.GetChannel(ctx, "ops"); got.HasPassword {
		t.Fatalf("password kept after the file dropped it: %+v", got)
	}

	// A routing change in the file reaches the policy.
	f.reconcile(t, fileWith(func(file *config.File) {
		*file = channelFile("file-pw-2")
		file.Policies[0].Notifications = []string{"hook", "ops"}
	}))
	if got := f.policy(t, "nightly").ChannelIDs; !reflect.DeepEqual(got, []string{"hook", "ops"}) {
		t.Fatalf("policy channels = %v", got)
	}

	// Removing channels: one a policy still routes to is flagged, an unused
	// one is deleted.
	ui := f.createPolicy(t, "ui")
	ui.ChannelIDs = []string{"ops"}
	if _, err := f.cat.UpdatePolicy(ctx, ui); err != nil {
		t.Fatal(err)
	}
	warns := f.reconcile(t, baseFile())
	if want := []string{"channel ops removed from config but still used by ui"}; !reflect.DeepEqual(warns, want) {
		t.Fatalf("warnings = %q, want %q", warns, want)
	}
	if got, err := f.cat.GetChannel(ctx, "ops"); err != nil || !got.Managed || !got.ConfigRemoved || got.Name != "Ops" {
		t.Fatalf("removed channel = %+v, %v; want managed, flagged, its name kept", got, err)
	}
	if _, err := f.cat.GetChannel(ctx, "hook"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unused removed channel: err = %v, want ErrNotFound", err)
	}
	if got := f.policy(t, "nightly").ChannelIDs; got != nil {
		t.Fatalf("policy channels after the file dropped them = %v", got)
	}

	// Coming back clears the flag.
	if warns := f.reconcile(t, channelFile("file-pw-2")); len(warns) != 0 {
		t.Fatalf("warnings = %q", warns)
	}
	if got, _ := f.cat.GetChannel(ctx, "ops"); got.ConfigRemoved {
		t.Fatalf("flag kept: %+v", got)
	}
}

func TestReconcileChannelNames(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	ui := f.createChannel(t, webhookChannel("Ops"))
	warns := f.reconcile(t, channelFile("pw"))
	wantWarn := `channel ` + ui.ID + ` renamed to "Ops (` + ui.ID + `)" because the configuration file uses "Ops"`
	if !reflect.DeepEqual(warns, []string{wantWarn}) {
		t.Fatalf("warnings = %q, want [%q]", warns, wantWarn)
	}
	// Swapping two managed names in one reload works.
	f.reconcile(t, fileWith(func(file *config.File) {
		*file = channelFile("pw")
		file.Notifications[0].Name, file.Notifications[1].Name = "hook", "Ops"
	}))
	if ops, _ := f.cat.GetChannel(ctx, "ops"); ops.Name != "hook" {
		t.Fatalf("ops = %+v", ops)
	}
	// A UI channel whose id the file uses is adopted.
	g := newFixture(t)
	g.createChannel(t, webhookChannel("x"))
	if _, err := g.db.Exec(`UPDATE notification_channels SET id = 'ops' WHERE name = 'x'`); err != nil {
		t.Fatal(err)
	}
	warns = g.reconcile(t, channelFile("pw"))
	if !reflect.DeepEqual(warns, []string{"channel ops is now managed by the configuration file"}) {
		t.Fatalf("warnings = %q", warns)
	}
	if got, err := g.cat.GetChannel(ctx, "ops"); err != nil || got.Type != "email" || !got.Managed {
		t.Fatalf("adopted = %+v, %v", got, err)
	}
}
