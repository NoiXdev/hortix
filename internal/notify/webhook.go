package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/noixdev/hortix/internal/catalog"
)

// maxResponseBody is how much of a webhook's answer is read, for the error.
const maxResponseBody = 4 << 10

// WebhookSender posts the message's JSON to the channel's URL. Any 2xx is a
// success; a redirect is not followed and counts as a failure.
type WebhookSender struct {
	// Client sends the request; nil means a client with default transport.
	// Its redirect policy is replaced: redirects are never followed.
	Client *http.Client
	// Version goes into the User-Agent, hortix/<version>.
	Version string
}

// Send posts msg.JSON, signed with the signing secret when one is set. Its
// errors name the URL's scheme and host only, since the path may carry a
// token.
func (w *WebhookSender) Send(ctx context.Context, ch catalog.Channel, s Secrets, msg Message) error {
	where := maskURL(ch.Webhook.URL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.Webhook.URL, bytes.NewReader(msg.JSON))
	if err != nil {
		return fmt.Errorf("build webhook request to %s: invalid URL", where)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hortix/"+w.Version)
	req.Header.Set("X-Hortix-Event", string(msg.Kind))
	if s.SigningSecret != "" {
		mac := hmac.New(sha256.New, []byte(s.SigningSecret))
		mac.Write(msg.JSON)
		req.Header.Set("X-Hortix-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := w.client().Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("post webhook to %s: %w", where, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		detail := strings.TrimSpace(string(body))
		if detail != "" {
			detail = ": " + detail
		}
		return fmt.Errorf("webhook %s answered %s%s", where, resp.Status, detail)
	}
	return nil
}

// client is w.Client, or a default client, that follows no redirect.
func (w *WebhookSender) client() *http.Client {
	c := &http.Client{}
	if w.Client != nil {
		cp := *w.Client
		c = &cp
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// maskURL is raw cut to scheme://host/…, without user info, path or query.
func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "the webhook URL"
	}
	return u.Scheme + "://" + u.Host + "/…"
}
