package hubserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/test/bufconn"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/enroll"
)

func agentCSR(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "x"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

// An enrolment can make a config entry of encryption.agents ambiguous for
// the namesakes enrolled before, so both enrolment paths (gRPC and the
// embedded agent) push every agent's policy; a refused one pushes nothing.
func TestEnrolmentPushesAll(t *testing.T) {
	ctx := context.Background()
	f := testConfig(t)
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := newHub(f, withDefaults(Deps{}), st, box)
	if err := h.ca.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	pushes := make(chan struct{}, 8)
	h.pushAll = func(context.Context) error {
		pushes <- struct{}{}
		return nil
	}
	if _, err := h.enroll.RegisterLocal(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	wantPush := func(after string) {
		t.Helper()
		select {
		case <-pushes:
		case <-time.After(5 * time.Second):
			t.Fatalf("no push-all after %s", after)
		}
	}
	noPush := func(after string) {
		t.Helper()
		select {
		case <-pushes:
			t.Fatalf("push-all after %s", after)
		case <-time.After(150 * time.Millisecond):
		}
	}

	lis := bufconn.Listen(1 << 20)
	srv := h.grpcServer("")
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///hub",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: h.ca.Pool(), ServerName: "localhost", MinVersion: tls.VersionTLS13})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := agentpb.NewAgentServiceClient(conn)
	token := func() string {
		t.Helper()
		tok, err := h.enroll.CreateToken(ctx, 1, time.Hour, "test")
		if err != nil {
			t.Fatal(err)
		}
		tok.CAPin = h.ca.Pin()
		return enroll.Format(tok)
	}

	if _, err := client.Enroll(ctx, &agentpb.EnrollRequest{Token: "nonsense-token-value", CsrPem: agentCSR(t), Name: "shop"}); err == nil {
		t.Fatal("enrolment with a bad token: want an error")
	}
	noPush("a refused enrolment")
	if _, err := client.Enroll(ctx, &agentpb.EnrollRequest{Token: token(), CsrPem: agentCSR(t), Name: "shop"}); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	wantPush("an enrolment")

	if _, _, _, err := h.signLocal(ctx, agentCSR(t), "a\nb"); err == nil {
		t.Fatal("embedded agent with a bad name: want an error")
	}
	noPush("a refused embedded agent")
	if _, _, _, err := h.signLocal(ctx, agentCSR(t), "shop"); err != nil {
		t.Fatalf("embedded agent: %v", err)
	}
	wantPush("the embedded agent's enrolment")
}
