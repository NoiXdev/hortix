package hubkey

import "testing"

func TestShown(t *testing.T) {
	tests := []struct {
		name   string
		ensure bool
		reveal bool
		want   bool
	}{
		{name: "before Ensure", want: false},
		{name: "never revealed", ensure: true, want: false},
		{name: "revealed", ensure: true, reveal: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, st, box := setup(t)
			if tt.ensure {
				if _, err := Ensure(ctx, st, box); err != nil {
					t.Fatal(err)
				}
			}
			if tt.reveal {
				if _, err := RevealOnce(ctx, st, box); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Shown(ctx, st)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Shown = %v, want %v", got, tt.want)
			}
		})
	}
}
