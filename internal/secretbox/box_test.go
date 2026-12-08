package secretbox

import (
	"bytes"
	"strings"
	"testing"
)

func TestBoxRoundTripAndAAD(t *testing.T) {
	var key [32]byte
	for i := range key {
		key[i] = byte(i)
	}
	box := New(key)
	plain := []byte("s3-secret")
	aad := []byte("target:abc")

	sealed, err := box.Seal(plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, plain) {
		t.Fatal("sealed value contains the plaintext")
	}
	got, err := box.Open(sealed, aad)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open = %q, %v; want %q", got, err, plain)
	}

	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0x01

	tests := []struct {
		name   string
		sealed []byte
		aad    []byte
	}{
		{"wrong aad", sealed, []byte("target:other")},
		{"missing aad", sealed, nil},
		{"tampered byte", tampered, aad},
		{"too short", []byte{1, 2, 3}, aad},
		{"empty", nil, aad},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := box.Open(tt.sealed, tt.aad); err == nil {
				t.Fatal("Open succeeded, want error")
			}
		})
	}

	other, _ := box.Seal(plain, aad)
	if bytes.Equal(sealed, other) {
		t.Fatal("two seals of the same plaintext are identical (nonce reuse)")
	}
}

func TestParseHexKey(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"valid", valid, false},
		{"uppercase", strings.ToUpper(valid), false},
		{"empty", "", true},
		{"too short", valid[:62], true},
		{"too long", valid + "00", true},
		{"not hex", strings.Repeat("zz", 32), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, err := ParseHexKey(tt.in)
			if tt.wantErr {
				if err == nil || err.Error() != "HORTIX_SECRET_KEY must be 64 hex characters" {
					t.Fatalf("err = %v, want the 64 hex characters error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if key[0] != 0xab || key[31] != 0xab {
				t.Fatalf("key = %x", key)
			}
		})
	}
}
