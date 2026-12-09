package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/noixdev/hortix/internal/catalog"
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
		huma.Error429TooManyRequests("too many password operations in progress; retry later"),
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

// inUseError is the 409 problem of a delete that other items still block; it
// extends the problem document with the blocking references.
type inUseError struct {
	huma.ErrorModel
	Refs []string `json:"refs" doc:"What still references the item"`
}

// catalogErr maps the catalog's error values to problem responses; any other
// error is returned unchanged, to be logged and answered as a 500. Catalog
// messages for ErrInvalid never hold secret values.
func catalogErr(err error) error {
	var managed catalog.ErrManaged
	var inUse catalog.ErrInUse
	switch {
	case errors.As(err, &managed):
		return huma.Error409Conflict("managed by config file " + managed.Path)
	case errors.As(err, &inUse):
		return &inUseError{
			ErrorModel: huma.ErrorModel{Status: http.StatusConflict, Title: http.StatusText(http.StatusConflict), Detail: "in use"},
			Refs:       nonNil(inUse.Refs),
		}
	case errors.Is(err, catalog.ErrInvalid):
		_, msg, _ := strings.Cut(err.Error(), catalog.ErrInvalid.Error()+": ")
		return huma.Error422UnprocessableEntity(msg)
	case errors.Is(err, catalog.ErrNotFound):
		return huma.Error404NotFound("not found")
	}
	return err
}
