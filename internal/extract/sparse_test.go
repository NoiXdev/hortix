package extract

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sparseStream is a tar stream whose member "big" is a PAX sparse file: one
// byte in the stream, logical bytes when read.
func sparseStream(t *testing.T, logical int) *bytes.Reader {
	t.Helper()
	rec := func(k, v string) string {
		s := " " + k + "=" + v + "\n"
		n := len(s)
		for l := len(fmt.Sprint(n)) + len(s); l != n; l = len(fmt.Sprint(n)) + len(s) {
			n = l
		}
		return fmt.Sprint(n) + s
	}
	recs := rec("GNU.sparse.map", fmt.Sprintf("%d,1", logical-1)) + rec("GNU.sparse.numblocks", "1") + rec("GNU.sparse.size", fmt.Sprint(logical))
	h := make([]byte, 512)
	copy(h, "PaxHeaders/big")
	copy(h[100:], "0000600\x00")
	copy(h[108:], "0000000\x00")
	copy(h[116:], "0000000\x00")
	copy(h[124:], fmt.Sprintf("%011o\x00", len(recs)))
	copy(h[136:], "00000000000\x00")
	h[156] = 'x'
	copy(h[257:], "ustar\x0000")
	copy(h[148:], "        ")
	sum := 0
	for _, c := range h {
		sum += int(c)
	}
	copy(h[148:], fmt.Sprintf("%06o\x00 ", sum))
	var buf bytes.Buffer
	buf.Write(h)
	body := make([]byte, (len(recs)+511)/512*512)
	copy(body, recs)
	buf.Write(body)
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "big", Mode: 0o600, Size: 1}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte("X"))
	_ = tw.Close()
	return bytes.NewReader(buf.Bytes())
}

func TestIntoRefusesSparseMembers(t *testing.T) {
	dest := t.TempDir()
	err := Into(dest, sparseStream(t, 1<<20), Options{})
	if err == nil || !strings.Contains(err.Error(), "sparse") {
		t.Fatalf("Into err = %v, want a sparse refusal", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "big")); !os.IsNotExist(err) {
		t.Errorf("big was written: %v", err)
	}
}
