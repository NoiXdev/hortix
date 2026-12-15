package target

import "testing"

func TestNewS3Endpoint(t *testing.T) {
	tests := []struct {
		name     string
		cfg      S3Config
		wantHost string
		wantURL  string
		wantErr  bool
	}{
		{name: "empty endpoint is Amazon S3", cfg: S3Config{Bucket: "b"},
			wantHost: "s3.amazonaws.com", wantURL: "https://s3.amazonaws.com"},
		{name: "empty endpoint with region", cfg: S3Config{Bucket: "b", Region: "eu-central-1"},
			wantHost: "s3.amazonaws.com", wantURL: "https://s3.amazonaws.com"},
		{name: "explicit endpoint kept", cfg: S3Config{Endpoint: "minio:9000", Bucket: "b", PathStyle: true},
			wantHost: "minio:9000", wantURL: "https://minio:9000"},
		{name: "explicit endpoint insecure", cfg: S3Config{Endpoint: "minio:9000", Bucket: "b", Insecure: true},
			wantHost: "minio:9000", wantURL: "http://minio:9000"},
		{name: "empty bucket", cfg: S3Config{}, wantErr: true},
		{name: "empty bucket with endpoint", cfg: S3Config{Endpoint: "minio:9000"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s3Endpoint(tt.cfg); !tt.wantErr && got != tt.wantHost {
				t.Errorf("s3Endpoint = %q, want %q", got, tt.wantHost)
			}
			got, err := NewS3(tt.cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatal("NewS3 succeeded, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("NewS3: %v", err)
			}
			if u := got.(*s3Target).client.EndpointURL().String(); u != tt.wantURL {
				t.Errorf("client endpoint = %q, want %q", u, tt.wantURL)
			}
		})
	}
}
