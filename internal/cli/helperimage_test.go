package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/noixdev/hortix/internal/buildinfo"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
)

func TestHelperImage(t *testing.T) {
	self := dockerx.Container{ID: "0123456789abcdef0123", Name: "hortix", Image: "registry.example/hortix:1.4.2"}
	other := dockerx.Container{ID: "fedcba9876543210", Name: "app", Image: "shop/app:1"}
	tests := []struct {
		name        string
		configured  string
		inContainer bool
		hostname    string
		want        string
	}{
		{name: "configured wins", configured: "mine:1", inContainer: true, hostname: "0123456789ab", want: "mine:1"},
		{name: "own image inside a container", inContainer: true, hostname: "0123456789ab", want: "registry.example/hortix:1.4.2"},
		{name: "no container matches the hostname", inContainer: true, hostname: "custom-host", want: "noixdev/hortix:" + buildinfo.Version},
		{name: "on the host", hostname: "0123456789ab", want: "noixdev/hortix:" + buildinfo.Version},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Deps{
				InContainer: func() bool { return tt.inContainer },
				Hostname:    func() (string, error) { return tt.hostname, nil },
			}
			eng := dockerxfake.New(other, self)
			got, err := helperImage(context.Background(), d, Config{HelperImage: tt.configured}, eng)
			if err != nil || got != tt.want {
				t.Fatalf("helperImage = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
	t.Run("listing fails", func(t *testing.T) {
		d := Deps{InContainer: func() bool { return true }, Hostname: func() (string, error) { return "0123456789ab", nil }}
		eng := dockerxfake.New(self)
		eng.Err["list"] = errors.New("daemon gone")
		if _, err := helperImage(context.Background(), d, Config{}, eng); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("nil InContainer means on the host", func(t *testing.T) {
		got, err := helperImage(context.Background(), Deps{}, Config{}, dockerxfake.New(self))
		if err != nil || got != "noixdev/hortix:"+buildinfo.Version {
			t.Fatalf("helperImage = %q, %v", got, err)
		}
	})
}

func TestHelperImageTag(t *testing.T) {
	tests := []struct {
		version string
		want    string
	}{
		{"v1.0.0-rc.1", "1.0.0-rc.1"},
		{"1.2.3", "1.2.3"},
		{"v1.2.3", "1.2.3"},
		{"dev", "dev"},
		{"vv1.0.0", "vv1.0.0"},
		{"version", "version"},
		{"v", "v"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			if got := helperImageTag(tt.version); got != tt.want {
				t.Errorf("helperImageTag(%q) = %q, want %q", tt.version, got, tt.want)
			}
		})
	}
}
