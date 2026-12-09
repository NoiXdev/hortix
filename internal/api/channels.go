package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/notify"
)

// channelView is a notification channel; its secrets are never returned.
// Only the settings block that matches type is set; the other one is null.
type channelView struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Type          string        `json:"type" doc:"email or webhook"`
	Language      string        `json:"language" doc:"en or de: the language of the messages"`
	Events        []string      `json:"events" doc:"The event kinds the channel receives; empty means every kind"`
	Email         *emailView    `json:"email" doc:"The e-mail settings; null unless type is email"`
	Webhook       *webhookView  `json:"webhook" doc:"The webhook settings; null unless type is webhook"`
	Managed       bool          `json:"managed" doc:"The config file owns the channel; it is read-only here"`
	ConfigRemoved bool          `json:"config_removed" doc:"The config file no longer lists the channel, but a policy still routes to it"`
	UsedBy        []string      `json:"used_by" doc:"Names of the policies that route to the channel"`
	LastDelivery  *deliveryView `json:"last_delivery" doc:"The newest delivery attempt; null before the first"`
}

// deliveryView is the newest delivery attempt over a channel.
type deliveryView struct {
	_      struct{}  `nullable:"true"`
	At     time.Time `json:"at" doc:"When the attempt was made"`
	Status string    `json:"status" enum:"sent,failed,pending" doc:"sent; failed for good after the last retry; pending while it is retried"`
	Error  string    `json:"error" doc:"The attempt's error, free of secrets; empty when sent"`
}

// emailView is the e-mail settings of a channel; the channel view's field is
// null for another type.
type emailView struct {
	_           struct{} `nullable:"true"`
	Host        string   `json:"host"`
	Port        int      `json:"port" doc:"0 picks the default of the security: 587 for starttls, 465 for tls, 25 for none"`
	Security    string   `json:"security" doc:"starttls, tls or none"`
	Username    string   `json:"username" doc:"Empty when the server takes mail without a login"`
	From        string   `json:"from"`
	To          []string `json:"to"`
	PasswordSet bool     `json:"password_set"`
}

// webhookView is the webhook settings of a channel; the channel view's field
// is null for another type.
type webhookView struct {
	_                struct{} `nullable:"true"`
	URL              string   `json:"url" doc:"The full URL for admins; viewers see scheme://host/… only, since the path often carries a token"`
	SigningSecretSet bool     `json:"signing_secret_set"`
}

// channelBody is the body of a channel create or update. Only the settings
// block that matches type is used. The secrets are write-only: on update an
// omitted or empty one keeps the stored value.
type channelBody struct {
	Name     string   `json:"name"`
	Type     string   `json:"type,omitempty" doc:"email or webhook; it cannot change on update, where an omitted type keeps the current one"`
	Language string   `json:"language,omitempty" doc:"en or de; omitted means en"`
	Events   []string `json:"events,omitempty" doc:"Some of run_failed, run_missed, run_recovered, agent_offline, agent_online, restore_finished and restore_failed; omitted or empty means every kind"`
	Email    struct {
		Host     string   `json:"host,omitempty"`
		Port     int      `json:"port,omitempty" doc:"0 or omitted picks the default of the security"`
		Security string   `json:"security,omitempty" doc:"starttls (the default), tls or none"`
		Username string   `json:"username,omitempty" doc:"Omitted when the server takes mail without a login; then no password is stored"`
		Password string   `json:"password,omitempty" doc:"Write-only; required with a username"`
		From     string   `json:"from,omitempty"`
		To       []string `json:"to,omitempty" doc:"At least one recipient"`
	} `json:"email,omitempty"`
	Webhook struct {
		URL           string `json:"url,omitempty" doc:"An http or https URL"`
		SigningSecret string `json:"signing_secret,omitempty" doc:"Write-only; optional"`
	} `json:"webhook,omitempty"`
}

func (b channelBody) channel(id string) catalog.Channel {
	e := b.Email
	return catalog.Channel{ID: id, Name: b.Name, Type: b.Type, Language: b.Language, Events: b.Events,
		Email: catalog.EmailSettings{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username,
			Password: e.Password, From: e.From, To: e.To},
		Webhook: catalog.WebhookSettings{URL: b.Webhook.URL, SigningSecret: b.Webhook.SigningSecret},
	}
}

type channelsOutput struct {
	Body struct {
		Channels []channelView `json:"channels"`
	}
}

type channelOutput struct{ Body channelView }

type channelIDInput struct {
	ID string `path:"id"`
}

type createChannelInput struct{ Body channelBody }

type updateChannelInput struct {
	ID   string `path:"id"`
	Body channelBody
}

// channelRoutes registers the notification channel operations. Channels stay
// on the hub, so their mutations push nothing to the agents.
func (s *server) channelRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-channels", Method: http.MethodGet, Path: "/notifications",
		Summary: "Every notification channel",
	}, s.listChannels)
	route(s, admin, huma.Operation{
		OperationID: "create-channel", Method: http.MethodPost, Path: "/notifications", DefaultStatus: http.StatusCreated,
		Summary: "Create a notification channel",
	}, s.createChannel)
	route(s, viewer, huma.Operation{
		OperationID: "get-channel", Method: http.MethodGet, Path: "/notifications/{id}",
		Summary: "One notification channel",
	}, s.getChannel)
	route(s, admin, huma.Operation{
		OperationID: "update-channel", Method: http.MethodPut, Path: "/notifications/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Replace a notification channel; an omitted or empty secret keeps the stored one",
	}, s.updateChannel)
	route(s, admin, huma.Operation{
		OperationID: "delete-channel", Method: http.MethodDelete, Path: "/notifications/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a notification channel that no policy routes to",
	}, s.deleteChannel)
	route(s, admin, huma.Operation{
		OperationID: "test-channel", Method: http.MethodPost, Path: "/notifications/{id}/test", DefaultStatus: http.StatusNoContent,
		Summary:     "Send a test notification over the channel now",
		Description: "Answers 502 with the send error, free of secrets, when the send fails.",
		Errors:      []int{http.StatusNotFound, http.StatusBadGateway},
	}, s.testChannel)
	route(s, admin, huma.Operation{
		OperationID: "duplicate-channel", Method: http.MethodPost, Path: "/notifications/{id}/duplicate", DefaultStatus: http.StatusCreated,
		Summary: "Copy a channel, a managed one included, into a new API-owned channel",
	}, s.duplicateChannel)
}

func (s *server) listChannels(ctx context.Context, _ *struct{}) (*channelsOutput, error) {
	cs, err := s.d.Catalog.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	used, err := s.d.Catalog.ChannelUsedBy(ctx)
	if err != nil {
		return nil, err
	}
	out := &channelsOutput{}
	out.Body.Channels = make([]channelView, 0, len(cs))
	for _, ch := range cs {
		v, err := s.channelView(ctx, ch, used[ch.ID])
		if err != nil {
			return nil, err
		}
		out.Body.Channels = append(out.Body.Channels, v)
	}
	return out, nil
}

func (s *server) getChannel(ctx context.Context, in *channelIDInput) (*channelOutput, error) {
	ch, err := s.d.Catalog.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	used, err := s.d.Catalog.ChannelUsedBy(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.channelView(ctx, ch, used[ch.ID])
	if err != nil {
		return nil, err
	}
	return &channelOutput{Body: v}, nil
}

func (s *server) createChannel(ctx context.Context, in *createChannelInput) (*createdOutput, error) {
	ch, err := s.d.Catalog.CreateChannel(ctx, in.Body.channel(""))
	if err != nil {
		return nil, catalogErr(err)
	}
	s.audit(ctx, actor(ctx), "channel.create", ch.ID, itemAudit{ID: ch.ID, Name: ch.Name})
	return newCreated(ch.ID), nil
}

func (s *server) updateChannel(ctx context.Context, in *updateChannelInput) (*struct{}, error) {
	ch, err := s.d.Catalog.UpdateChannel(ctx, in.Body.channel(in.ID))
	if err != nil {
		return nil, catalogErr(err)
	}
	s.audit(ctx, actor(ctx), "channel.update", ch.ID, itemAudit{ID: ch.ID, Name: ch.Name})
	return nil, nil
}

func (s *server) deleteChannel(ctx context.Context, in *channelIDInput) (*struct{}, error) {
	ch, err := s.d.Catalog.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	if err := s.d.Catalog.DeleteChannel(ctx, in.ID); err != nil {
		return nil, catalogErr(err)
	}
	s.audit(ctx, actor(ctx), "channel.delete", ch.ID, itemAudit{ID: ch.ID, Name: ch.Name})
	return nil, nil
}

// channelTestAudit is the audit detail of a test send; the send error is
// not recorded.
type channelTestAudit struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Result string `json:"result"`
}

func (s *server) testChannel(ctx context.Context, in *channelIDInput) (*struct{}, error) {
	ch, err := s.d.Catalog.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, catalogErr(err)
	}
	err = s.d.Notify.SendTest(ctx, ch.ID)
	var se *notify.SendError
	switch {
	case err == nil:
		s.audit(ctx, actor(ctx), "channel.test", ch.ID, channelTestAudit{ID: ch.ID, Name: ch.Name, Result: "sent"})
		return nil, nil
	case errors.As(err, &se):
		s.audit(ctx, actor(ctx), "channel.test", ch.ID, channelTestAudit{ID: ch.ID, Name: ch.Name, Result: "failed"})
		return nil, huma.NewError(http.StatusBadGateway, se.Msg)
	}
	return nil, catalogErr(err)
}

func (s *server) duplicateChannel(ctx context.Context, in *duplicateInput) (*createdOutput, error) {
	ch, err := s.d.Catalog.DuplicateChannel(ctx, in.ID, in.Body.Name)
	if err != nil {
		return nil, catalogErr(err)
	}
	s.audit(ctx, actor(ctx), "channel.duplicate", ch.ID, itemAudit{ID: ch.ID, Name: ch.Name, Source: in.ID})
	return newCreated(ch.ID), nil
}

// channelView is ch as the caller may see it, with its last delivery.
func (s *server) channelView(ctx context.Context, ch catalog.Channel, usedBy []string) (channelView, error) {
	v := newChannelView(ch, usedBy, isAdmin(ctx))
	d, err := s.d.Notify.LastDelivery(ctx, ch.ID)
	if err != nil {
		return channelView{}, err
	}
	if d != nil {
		v.LastDelivery = &deliveryView{At: d.At, Status: string(d.Status), Error: d.Error}
	}
	return v, nil
}

// newChannelView is ch as the API shows it; fullURL false masks a webhook
// URL to its scheme and host.
func newChannelView(ch catalog.Channel, usedBy []string, fullURL bool) channelView {
	v := channelView{
		ID: ch.ID, Name: ch.Name, Type: ch.Type, Language: ch.Language, Events: nonNil(ch.Events),
		Managed: ch.Managed, ConfigRemoved: ch.ConfigRemoved, UsedBy: nonNil(usedBy),
	}
	switch ch.Type {
	case config.ChannelEmail:
		e := ch.Email
		v.Email = &emailView{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username, From: e.From,
			To: nonNil(e.To), PasswordSet: ch.HasPassword}
	case config.ChannelWebhook:
		u := ch.Webhook.URL
		if !fullURL {
			u = maskURL(u)
		}
		v.Webhook = &webhookView{URL: u, SigningSecretSet: ch.HasSigningSecret}
	}
	return v
}

// isAdmin reports whether the request's user is an admin.
func isAdmin(ctx context.Context) bool {
	u, ok := auth.UserFrom(ctx)
	return ok && u.Role == auth.RoleAdmin
}

// maskURL is raw cut to scheme://host/…, without user info, path or query,
// which may carry a token; "…" when raw does not parse.
func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "…"
	}
	return u.Scheme + "://" + u.Host + "/…"
}
