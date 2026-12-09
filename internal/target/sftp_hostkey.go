package target

import (
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"
)

// hostKeyMismatchError reports host keys that did not match the configured
// fingerprint. Fingerprints are public; no secret ends up in it.
type hostKeyMismatchError struct {
	got    []string // "SHA256:… (key type)" per key received
	family string   // family of the key received first
	want   string
}

func (e *hostKeyMismatchError) Error() string {
	return fmt.Sprintf("host key mismatch: got %s, want %s", strings.Join(e.got, ", "), e.want)
}

// verifyHostKey accepts exactly the host key with the given fingerprint;
// there is no trust-on-first-use fallback. A mismatch is a
// *hostKeyMismatchError.
func verifyHostKey(want string) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if got := ssh.FingerprintSHA256(key); got != want {
			return &hostKeyMismatchError{
				got:    []string{got + " (" + key.Type() + ")"},
				family: keyFamily(key.Type()),
				want:   want,
			}
		}
		return nil
	}
}

// hostKeyFamily is a set of host key algorithms that share one server key.
type hostKeyFamily struct {
	name  string
	algos []string
}

// hostKeyFamilies lists the accepted host key families in preference order.
// ED25519 comes first: it is the line operators usually copy from
// `ssh-keyscan | ssh-keygen -lf -`, while the library default would ask for
// ECDSA first. Certificates and SHA-1 `ssh-rsa` signatures are not offered.
func hostKeyFamilies() []hostKeyFamily {
	return []hostKeyFamily{
		{name: "ed25519", algos: []string{ssh.KeyAlgoED25519}},
		{name: "ecdsa", algos: []string{ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521}},
		{name: "rsa", algos: []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}},
	}
}

// hostKeyAlgorithms is every family's algorithms, in preference order.
func hostKeyAlgorithms() []string {
	var out []string
	for _, f := range hostKeyFamilies() {
		out = append(out, f.algos...)
	}
	return out
}

// keyFamily maps a public key type to its hostKeyFamily name.
func keyFamily(keyType string) string {
	switch {
	case keyType == ssh.KeyAlgoED25519:
		return "ed25519"
	case strings.HasPrefix(keyType, "ecdsa-sha2-"):
		return "ecdsa"
	case keyType == ssh.KeyAlgoRSA:
		return "rsa"
	default:
		return keyType
	}
}
