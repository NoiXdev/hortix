package cli

import "testing"

func TestHubCommandNeedsPublicAddr(t *testing.T) {
	env := map[string]string{
		"HORTIX_CONFIG": writeTemp(t, "hub: {}\n"), "HORTIX_DATA_DIR": t.TempDir(), "HORTIX_SECRET_KEY": testHubKey,
	}
	code, _, stderr := runCmd(t, env, "hub")
	want := "hortix hub: hub.grpc_public_addr is required (the address agents dial, e.g. hub.example.com:8443)\n"
	if code != 1 || stderr != want {
		t.Fatalf("exit %d, stderr %q; want 1, %q", code, stderr, want)
	}
}
