package auth

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestPasswordRoundTrip(t *testing.T) {
	const pw = "correct horse battery"
	realHash, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(realHash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("HashPassword = %q, want the argon2id PHC prefix with t=3 m=65536 p=2", realHash)
	}
	parts := strings.Split(realHash, "$")
	if len(parts) != 6 {
		t.Fatalf("HashPassword has %d fields, want 6", len(parts))
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		t.Errorf("salt = %d bytes (err %v), want 16 unpadded std base64", len(salt), err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) != 32 {
		t.Errorf("key = %d bytes (err %v), want 32 unpadded std base64", len(key), err)
	}

	cheap, err := cheapHash(pw)
	if err != nil {
		t.Fatal(err)
	}
	cheap2, err := cheapHash(pw)
	if err != nil {
		t.Fatal(err)
	}
	if cheap == cheap2 {
		t.Error("two hashes of one password are equal; the salt is not random")
	}
	cp := strings.Split(cheap, "$")
	with := func(i int, v string) string {
		q := append([]string(nil), cp...)
		q[i] = v
		return strings.Join(q, "$")
	}

	tests := []struct {
		name    string
		hash    string
		pw      string
		want    bool
		wantErr bool
	}{
		{"default params, right password", realHash, pw, true, false},
		{"default params, wrong password", realHash, pw + "!", false, false},
		{"params parsed from the hash", cheap, pw, true, false},
		{"wrong password", cheap, "correct horse batterY", false, false},
		{"empty password", cheap, "", false, false},
		{"empty hash", "", pw, false, true},
		{"too few fields", strings.Join(cp[:5], "$"), pw, false, true},
		{"too many fields", cheap + "$x", pw, false, true},
		{"other algorithm", with(1, "argon2i"), pw, false, true},
		{"other version", with(2, "v=16"), pw, false, true},
		{"garbage params", with(3, "m=x,t=1,p=1"), pw, false, true},
		{"trailing junk in params", with(3, "m=8,t=1,p=1,x=2"), pw, false, true},
		{"zero time", with(3, "m=8,t=0,p=1"), pw, false, true},
		{"huge time", with(3, "m=8,t=100000,p=1"), pw, false, true},
		{"zero threads", with(3, "m=8,t=1,p=0"), pw, false, true},
		{"threads overflow", with(3, "m=8,t=1,p=300"), pw, false, true},
		{"memory below 8 per thread", with(3, "m=8,t=1,p=2"), pw, false, true},
		{"huge memory", with(3, "m=4194304,t=1,p=1"), pw, false, true},
		{"salt not base64", with(4, "!!!!"), pw, false, true},
		{"padded salt", with(4, cp[4]+"=="), pw, false, true},
		{"short salt", with(4, "c2FsdA"), pw, false, true},
		{"key not base64", with(5, "!!!!"), pw, false, true},
		{"empty key", with(5, ""), pw, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CheckPassword(tt.hash, tt.pw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckPassword err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("CheckPassword = %v, want %v", got, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), tt.pw) && tt.pw != "" {
				t.Errorf("error %q contains the password", err)
			}
		})
	}
}

func TestPasswordPolicy(t *testing.T) {
	tests := []struct {
		name string
		pw   string
		want error
	}{
		{"ten ascii", "0123456789", nil},
		{"nine ascii", "012345678", ErrPasswordTooShort},
		{"ten runes, twenty bytes", "ääääääääää", nil},
		{"nine runes, eighteen bytes", "äääääääää", ErrPasswordTooShort},
		{"empty", "", ErrPasswordTooShort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkPasswordPolicy(tt.pw); !errors.Is(err, tt.want) {
				t.Errorf("checkPasswordPolicy = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCheckUsername(t *testing.T) {
	tests := []struct {
		name string
		u    string
		ok   bool
	}{
		{"simple", "admin", true},
		{"all allowed characters", "A.z_0-9@x", true},
		{"one character", "a", true},
		{"64 characters", strings.Repeat("a", 64), true},
		{"empty", "", false},
		{"65 characters", strings.Repeat("a", 65), false},
		{"space", "a b", false},
		{"slash", "a/b", false},
		{"non-ascii", "jürgen", false},
		{"newline", "a\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkUsername(tt.u)
			if tt.ok && err != nil {
				t.Errorf("checkUsername(%q) = %v, want nil", tt.u, err)
			}
			if !tt.ok && !errors.Is(err, ErrInvalidUsername) {
				t.Errorf("checkUsername(%q) = %v, want ErrInvalidUsername", tt.u, err)
			}
		})
	}
}
