package archive

import (
	"strings"
	"time"
)

const (
	nameSuffix     = ".tar.zst.age"
	nameTimeLayout = "20060102T150405Z"
)

// Name returns the archive file name "<job>-<UTC 20060102T150405Z>.tar.zst.age".
func Name(job string, t time.Time) string {
	return job + "-" + t.UTC().Format(nameTimeLayout) + nameSuffix
}

// ParseName is the inverse of Name.
func ParseName(name string) (job string, t time.Time, ok bool) {
	base, found := strings.CutSuffix(name, nameSuffix)
	if !found {
		return "", time.Time{}, false
	}
	i := strings.LastIndex(base, "-")
	if i <= 0 {
		return "", time.Time{}, false
	}
	t, err := time.Parse(nameTimeLayout, base[i+1:])
	if err != nil {
		return "", time.Time{}, false
	}
	return base[:i], t.UTC(), true
}
