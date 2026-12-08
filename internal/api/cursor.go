package api

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// encodeCursor returns an opaque keyset cursor naming the row (at, id) of a
// list ordered by time descending: base64url of "<at unix ms>:<id>".
func encodeCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(at.UnixMilli(), 10) + ":" + id))
}

// decodeCursor reads a cursor of encodeCursor; the caller parses the id.
func decodeCursor(c string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", err
	}
	ms, id, ok := strings.Cut(string(raw), ":")
	if !ok {
		return time.Time{}, "", errors.New("no separator")
	}
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil {
		return time.Time{}, "", err
	}
	return time.UnixMilli(n).UTC(), id, nil
}
