package hubrpc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

const serverName = "hub.test"

// recorder is a StreamHandler that remembers who it served.
type recorder struct {
	mu     sync.Mutex
	agents []enroll.Agent
}

func (r *recorder) Serve(_ context.Context, a enroll.Agent, _ agentpb.AgentService_AgentStreamServer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.agents = append(r.agents, a)
	return nil
}

func (r *recorder) served() []enroll.Agent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]enroll.Agent(nil), r.agents...)
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// swapHandler lets a test replace the stream handler of a running env before
// the first stream is opened.
type swapHandler struct{ h atomic.Pointer[StreamHandler] }

func (s *swapHandler) set(h StreamHandler) { s.h.Store(&h) }

func (s *swapHandler) Serve(ctx context.Context, a enroll.Agent, st agentpb.AgentService_AgentStreamServer) error {
	return (*s.h.Load()).Serve(ctx, a, st)
}

type env struct {
	sw  *swapHandler
	st  *store.Store
	log *syncBuf
	ca  *ca.CA
	enr *enroll.Service
	rec *recorder
	lis *bufconn.Listener
	// offset shifts the CA clock so certs issued back to back get distinct,
	// ordered not_after values (certificate times have one-second resolution).
	offset *atomic.Int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, func(*Deps) {})
}

// newEnvWith is newEnv with the server's Deps changed by opt.
func newEnvWith(t *testing.T, opt func(*Deps)) *env {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var key [32]byte
	key[0] = 7
	offset := &atomic.Int64{}
	c := ca.New(st, secretbox.New(key), func() time.Time { return time.Now().Add(time.Duration(offset.Load())) })
	if err := c.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuf{}
	sw := &swapHandler{}
	e := &env{sw: sw, st: st, log: logs, ca: c, enr: enroll.New(st.DB(), time.Now), rec: &recorder{}, lis: bufconn.Listen(1 << 20), offset: offset}
	sw.set(e.rec)
	d := Deps{CA: c, Enroll: e.enr, Stream: sw, ServerNames: []string{serverName}, Now: time.Now,
		Log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	opt(&d)
	srv := NewServer(d)
	go func() { _ = srv.Serve(e.lis) }()
	t.Cleanup(srv.Stop)
	return e
}

func (e *env) dial(t *testing.T, certs ...tls.Certificate) agentpb.AgentServiceClient {
	t.Helper()
	cfg := &tls.Config{RootCAs: e.ca.Pool(), ServerName: serverName, Certificates: certs, MinVersion: tls.VersionTLS13}
	conn, err := grpc.NewClient("passthrough:///hub",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return e.lis.Dial() }),
		grpc.WithTransportCredentials(credentials.NewTLS(cfg)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return agentpb.NewAgentServiceClient(conn)
}

func (e *env) token(t *testing.T) string {
	t.Helper()
	tok, err := e.enr.CreateToken(context.Background(), 1, time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	tok.CAPin = e.ca.Pin()
	return enroll.Format(tok)
}

func newCSR(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "x"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func tlsCert(t *testing.T, key *ecdsa.PrivateKey, certPEM []byte) tls.Certificate {
	t.Helper()
	b, _ := pem.Decode(certPEM)
	if b == nil {
		t.Fatal("response cert is not PEM")
	}
	leaf, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{b.Bytes}, PrivateKey: key, Leaf: leaf}
}

// enrolled enrolls a fresh agent and returns its key, response and client.
func (e *env) enrolled(t *testing.T, name string) (*ecdsa.PrivateKey, *agentpb.EnrollResponse, tls.Certificate) {
	t.Helper()
	key, csr := newCSR(t)
	resp, err := e.dial(t).Enroll(context.Background(), &agentpb.EnrollRequest{Token: e.token(t), CsrPem: csr, Name: name, Version: "v0"})
	if err != nil {
		t.Fatal(err)
	}
	return key, resp, tlsCert(t, key, resp.GetCertPem())
}

func streamErr(t *testing.T, c agentpb.AgentServiceClient) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.AgentStream(ctx)
	if err != nil {
		return err
	}
	_, err = s.Recv()
	return err
}

func TestEnrollIssuesCert(t *testing.T) {
	e := newEnv(t)
	_, resp, cert := e.enrolled(t, "web-1")
	id, err := uuid.Parse(resp.GetAgentId())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.ca.VerifyClient(cert.Leaf); err != nil || got != id {
		t.Fatalf("VerifyClient = %v, %v", got, err)
	}
	if string(resp.GetCaPem()) != string(e.ca.CAPEM()) {
		t.Error("CA PEM mismatch")
	}
	a, err := e.enr.AgentBySerial(context.Background(), ca.SerialHex(cert.Leaf))
	if err != nil || a.ID != id || a.Name != "web-1" {
		t.Fatalf("AgentBySerial = %+v, %v", a, err)
	}
}

func TestEnrollRejections(t *testing.T) {
	e := newEnv(t)
	valid := e.token(t)
	_, csr := newCSR(t)
	secret := strings.Split(valid, ".")[2]
	tests := []struct {
		name string
		req  *agentpb.EnrollRequest
		want codes.Code
	}{
		{"malformed token", &agentpb.EnrollRequest{Token: "nonsense-token-value", CsrPem: csr, Name: "a"}, codes.PermissionDenied},
		{"unknown token", &agentpb.EnrollRequest{Token: strings.Replace(valid, strings.Split(valid, ".")[1], strings.Repeat("A", 22), 1), CsrPem: csr, Name: "a"}, codes.PermissionDenied},
		{"bad csr", &agentpb.EnrollRequest{Token: valid, CsrPem: []byte("nope"), Name: "a"}, codes.InvalidArgument},
		{"bad name", &agentpb.EnrollRequest{Token: valid, CsrPem: csr, Name: "a\nb"}, codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := e.dial(t).Enroll(context.Background(), tt.req)
			if status.Code(err) != tt.want {
				t.Fatalf("code = %v (%v), want %v", status.Code(err), err, tt.want)
			}
			if strings.Contains(err.Error(), secret) || (tt.req.GetToken() != "" && strings.Contains(err.Error(), tt.req.GetToken())) {
				t.Errorf("error echoes the token: %v", err)
			}
		})
	}
	// None of the rejections above may have used up the valid token.
	if _, err := e.dial(t).Enroll(context.Background(), &agentpb.EnrollRequest{Token: valid, CsrPem: csr, Name: "a"}); err != nil {
		t.Fatalf("valid token was burned: %v", err)
	}
	// Used up now.
	_, err := e.dial(t).Enroll(context.Background(), &agentpb.EnrollRequest{Token: valid, CsrPem: csr, Name: "b"})
	if status.Code(err) != codes.PermissionDenied || err.Error() != status.Error(codes.PermissionDenied, "enrollment token rejected").Error() {
		t.Fatalf("reused token: %v", err)
	}
}

func TestEnrollRejectsBadToken(t *testing.T) {
	e := newEnv(t)
	_, csr := newCSR(t)
	tok := e.token(t)
	_, err := e.dial(t).Enroll(context.Background(), &agentpb.EnrollRequest{Token: tok, CsrPem: csr, Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.dial(t).Enroll(context.Background(), &agentpb.EnrollRequest{Token: tok, CsrPem: csr, Name: "a"})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v", status.Code(err))
	}
	if strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), strings.Split(tok, ".")[2]) {
		t.Errorf("error echoes the token: %v", err)
	}
}

func TestStreamWithoutCertUnauthenticated(t *testing.T) {
	e := newEnv(t)
	if code := status.Code(streamErr(t, e.dial(t))); code != codes.Unauthenticated {
		t.Fatalf("code = %v", code)
	}
	_, err := e.dial(t).Renew(context.Background(), &agentpb.RenewRequest{})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("Renew without cert: %v", err)
	}
	if len(e.rec.served()) != 0 {
		t.Error("handler ran")
	}
}

func TestStreamServesAuthenticatedAgent(t *testing.T) {
	e := newEnv(t)
	_, resp, cert := e.enrolled(t, "web-1")
	if err := streamErr(t, e.dial(t, cert)); !errors.Is(err, io.EOF) {
		t.Fatalf("stream: %v", err)
	}
	got := e.rec.served()
	if len(got) != 1 || got[0].ID.String() != resp.GetAgentId() || got[0].Name != "web-1" {
		t.Fatalf("served = %+v", got)
	}
}

func TestRevokedCertUnauthenticated(t *testing.T) {
	e := newEnv(t)
	_, resp, cert := e.enrolled(t, "web-1")
	id := uuid.MustParse(resp.GetAgentId())
	if err := e.enr.Revoke(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if code := status.Code(streamErr(t, e.dial(t, cert))); code != codes.Unauthenticated {
		t.Fatalf("code = %v", code)
	}
	if len(e.rec.served()) != 0 {
		t.Error("handler ran for a revoked agent")
	}
}

func TestRenewSwapsSerial(t *testing.T) {
	e := newEnv(t)
	_, resp, oldCert := e.enrolled(t, "web-1")
	newKey, csr := newCSR(t)
	e.offset.Add(int64(2 * time.Second))
	renewed, err := e.dial(t, oldCert).Renew(context.Background(), &agentpb.RenewRequest{CsrPem: csr})
	if err != nil {
		t.Fatal(err)
	}
	if renewed.GetAgentId() != resp.GetAgentId() {
		t.Errorf("agent id changed: %s -> %s", resp.GetAgentId(), renewed.GetAgentId())
	}
	newCert := tlsCert(t, newKey, renewed.GetCertPem())
	if ca.SerialHex(newCert.Leaf) == ca.SerialHex(oldCert.Leaf) {
		t.Fatal("serial did not change")
	}
	// First use of the new cert confirms it and supersedes the old one.
	if err := streamErr(t, e.dial(t, newCert)); !errors.Is(err, io.EOF) {
		t.Fatalf("new cert stream: %v", err)
	}
	got := e.rec.served()
	if len(got) != 1 || got[0].ID.String() != resp.GetAgentId() {
		t.Fatalf("new cert served = %+v", got)
	}
	if code := status.Code(streamErr(t, e.dial(t, oldCert))); code != codes.Unauthenticated {
		t.Fatalf("old cert after first use of the new one: code = %v", code)
	}
	if got := e.rec.served(); len(got) != 1 {
		t.Fatalf("old cert reached the handler: %+v", got)
	}
}

func TestOldCertUseAfterRenewKeepsNewCert(t *testing.T) {
	e := newEnv(t)
	_, _, certA := e.enrolled(t, "web-1")
	newKey, csr := newCSR(t)
	e.offset.Add(int64(2 * time.Second)) // B is issued later than A
	renewed, err := e.dial(t, certA).Renew(context.Background(), &agentpb.RenewRequest{CsrPem: csr})
	if err != nil {
		t.Fatal(err)
	}
	certB := tlsCert(t, newKey, renewed.GetCertPem())
	// Stragglers still authenticating with A must not revoke B.
	if err := streamErr(t, e.dial(t, certA)); !errors.Is(err, io.EOF) {
		t.Fatalf("old cert after renew: %v", err)
	}
	if err := streamErr(t, e.dial(t, certB)); !errors.Is(err, io.EOF) {
		t.Fatalf("new cert after the old one was used: %v", err)
	}
	if code := status.Code(streamErr(t, e.dial(t, certA))); code != codes.Unauthenticated {
		t.Fatalf("old cert after the new one was used: code = %v", code)
	}
}

func TestRenewResponseLostKeepsOldCert(t *testing.T) {
	e := newEnv(t)
	_, resp, oldCert := e.enrolled(t, "web-1")
	_, csr := newCSR(t)
	// The agent renews but never sees (or never uses) the response.
	if _, err := e.dial(t, oldCert).Renew(context.Background(), &agentpb.RenewRequest{CsrPem: csr}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := streamErr(t, e.dial(t, oldCert)); !errors.Is(err, io.EOF) {
			t.Fatalf("old cert after a lost renew response: %v", err)
		}
	}
	got := e.rec.served()
	if len(got) != 2 || got[0].ID.String() != resp.GetAgentId() {
		t.Fatalf("old cert served = %+v", got)
	}
}

func TestNewServerPanicsBeforeEnsure(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewServer must fail closed before Ensure")
		}
	}()
	c := ca.New(nil, secretbox.New([32]byte{1}), time.Now)
	NewServer(Deps{CA: c})
}

func TestInternalFailuresAreLoggedNotLeaked(t *testing.T) {
	e := newEnv(t)
	_, _, cert := e.enrolled(t, "web-1")
	tok := e.token(t)
	_, csr := newCSR(t)
	secret := strings.Split(tok, ".")[2]

	if err := e.st.Close(); err != nil { // every registry query fails from here
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		call   func() error
		method string
		msg    string
	}{
		{"enroll", func() error {
			_, err := e.dial(t).Enroll(context.Background(), &agentpb.EnrollRequest{Token: tok, CsrPem: csr, Name: "a"})
			return err
		}, agentpb.AgentService_Enroll_FullMethodName, "enrollment failed"},
		{"auth", func() error { return streamErr(t, e.dial(t, cert)) },
			agentpb.AgentService_AgentStream_FullMethodName, "authentication failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if status.Code(err) != codes.Internal || status.Convert(err).Message() != tt.msg {
				t.Fatalf("status = %v", err)
			}
			logs := e.log.String()
			if !strings.Contains(logs, tt.method) || !strings.Contains(logs, "level=ERROR") || !strings.Contains(logs, "closed") {
				t.Errorf("log lacks method, level or underlying error:\n%s", logs)
			}
			for _, leak := range []string{tok, secret} {
				if strings.Contains(logs, leak) || strings.Contains(err.Error(), leak) {
					t.Errorf("token material leaked")
				}
			}
		})
	}
}

func TestExpectedRejectionsAreNotErrors(t *testing.T) {
	e := newEnv(t)
	_ = streamErr(t, e.dial(t))
	logs := e.log.String()
	if !strings.Contains(logs, "no client certificate") || strings.Contains(logs, "level=ERROR") {
		t.Errorf("logs:\n%s", logs)
	}
}
