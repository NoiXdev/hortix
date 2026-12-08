// Package targetfake is an in-memory target.Target for tests.
package targetfake

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/noixdev/hortix/internal/target"
)

type object struct {
	data    []byte
	modTime time.Time
}

// Target is a concurrency-safe in-memory target. Err injects an error per
// method, keyed put|list|get|delete.
type Target struct {
	TargetName string
	Err        map[string]error

	mu      sync.Mutex
	objects map[string]object
	calls   []string
}

var _ target.Target = (*Target)(nil)

// New returns an empty fake target with the given name.
func New(name string) *Target {
	return &Target{TargetName: name, Err: map[string]error{}, objects: map[string]object{}}
}

// Name returns the configured target name.
func (f *Target) Name() string { return f.TargetName }

// Calls returns a copy of the recorded calls, formatted "method key".
func (f *Target) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// SetErr sets or clears (nil) the injected error for a method.
func (f *Target) SetErr(method string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.Err, method)
		return
	}
	f.Err[method] = err
}

// Keys returns all stored keys, sorted.
func (f *Target) Keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := make([]string, 0, len(f.objects))
	for k := range f.objects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Data returns the content stored under key.
func (f *Target) Data(key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.objects[key]
	return append([]byte(nil), o.data...), ok
}

// Seed stores an object directly with an explicit modification time.
func (f *Target) Seed(key string, data []byte, modTime time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = object{data: append([]byte(nil), data...), modTime: modTime}
}

func (f *Target) begin(method, key string) error {
	f.calls = append(f.calls, method+" "+key)
	return f.Err[method]
}

// Put stores the full body under key.
func (f *Target) Put(_ context.Context, key string, r io.Reader, _ int64) error {
	f.mu.Lock()
	err := f.begin("put", key)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("read body for %q: %w", key, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = object{data: data, modTime: time.Now()}
	return nil
}

// List returns stored objects below the directory prefix ("/" is appended to a
// non-empty prefix lacking it), sorted by key.
func (f *Target) List(_ context.Context, prefix string) ([]target.ObjectInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("list", prefix); err != nil {
		return nil, err
	}
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	out := []target.ObjectInfo{}
	for k, o := range f.objects {
		if strings.HasPrefix(k, prefix) {
			out = append(out, target.ObjectInfo{Key: k, Size: int64(len(o.data)), ModTime: o.modTime})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Get returns the stored body, or an error wrapping target.ErrNotFound.
func (f *Target) Get(_ context.Context, key string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("get", key); err != nil {
		return nil, err
	}
	o, ok := f.objects[key]
	if !ok {
		return nil, fmt.Errorf("get %q: %w", key, target.ErrNotFound)
	}
	return io.NopCloser(bytes.NewReader(o.data)), nil
}

// Delete removes key; a missing key is not an error.
func (f *Target) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("delete", key); err != nil {
		return err
	}
	delete(f.objects, key)
	return nil
}
