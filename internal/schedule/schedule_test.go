package schedule

import (
	"testing"
	"time"
)

func TestScheduleNext(t *testing.T) {
	tests := []struct {
		name    string
		expr    string
		tz      string
		after   time.Time
		want    time.Time
		wantErr bool
	}{
		{"summer time in Berlin", "0 3 * * *", "Europe/Berlin",
			time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 7, 1, 1, 0, 0, 0, time.UTC), false},
		{"winter time in Berlin", "0 3 * * *", "Europe/Berlin",
			time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC), false},
		{"empty zone is UTC", "0 3 * * *", "",
			time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 7, 1, 3, 0, 0, 0, time.UTC), false},
		{"after is exclusive", "0 3 * * *", "UTC",
			time.Date(2026, 7, 1, 3, 0, 0, 0, time.UTC), time.Date(2026, 7, 2, 3, 0, 0, 0, time.UTC), false},
		{"unknown zone", "0 3 * * *", "Mars/Base", time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), time.Time{}, true},
		{"Local is host-specific", "0 3 * * *", "Local", time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), time.Time{}, true},
		{"never fires", "0 3 30 2 *", "UTC", time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), time.Time{}, true},
		{"bad expression", "61 * * * *", "UTC", time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), time.Time{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Next(tt.expr, tt.tz, tt.after)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Next error = %v, want error %v", err, tt.wantErr)
			}
			if !got.Equal(tt.want) {
				t.Errorf("Next = %s, want %s", got, tt.want)
			}
			if !tt.wantErr && got.Location() != time.UTC {
				t.Errorf("Next location = %s, want UTC", got.Location())
			}
			// A parsed schedule answers as Next does.
			s, err := Parse(tt.expr, tt.tz)
			if err == nil {
				got, err = s.Next(tt.after)
			}
			if (err != nil) != tt.wantErr || !got.Equal(tt.want) {
				t.Errorf("Parse then Next = %s, %v; want %s (error %v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
