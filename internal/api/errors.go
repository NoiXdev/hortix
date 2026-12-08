package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// internal logs err and returns a generic 500: internal error texts never
// reach the client.
func (s *server) internal(ctx context.Context, op string, err error) error {
	s.log.ErrorContext(ctx, "api operation failed", "op", op, "err", err)
	return huma.Error500InternalServerError("internal error")
}

// tooBusy answers a request that found no free password-hash slot.
func tooBusy() error {
	return huma.ErrorWithHeaders(
		huma.Error429TooManyRequests("too many logins in progress; retry later"),
		http.Header{"Retry-After": {"5"}})
}

// lineErrors turns a multi-line message into one error detail per line.
func lineErrors(msg string) []error {
	var out []error
	for line := range strings.SplitSeq(msg, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, errors.New(line))
		}
	}
	return out
}

// redactErrorValues clears errors[].value on every error response: huma puts
// the offending request value there for schema violations, so an over-long
// password or token would come straight back.
func redactErrorValues(_ huma.Context, _ string, v any) (any, error) {
	if em, ok := v.(*huma.ErrorModel); ok {
		for _, d := range em.Errors {
			if d != nil {
				d.Value = nil
			}
		}
	}
	return v, nil
}
