package agent

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/dockerx"
)

func TestCredentialLookup(t *testing.T) {
	const password = "PG-SECRET-PASSWORD" //nolint:gosec // test fixture, not a real credential
	pg := dockerx.Container{
		ID: "p1", Name: "shop-pg", Image: "postgres:17", Running: true,
		ComposeProject: "shop", ComposeService: "pg", ComposeNumber: 1,
		Labels: map[string]string{"hortix.job": "shop", "hortix.db": "postgres", "hortix.db.databases": "shop"},
	}
	tests := []struct {
		name       string
		credential string
		want       agentpb.Status
		wantErr    string
	}{
		{name: "known credential", credential: "pg", want: agentpb.Status_STATUS_OK},
		{name: "unknown credential", credential: "missing", want: agentpb.Status_STATUS_FAILED,
			wantErr: "credential missing is not available on this agent"},
		{name: "credential released to another job", credential: "billing", want: agentpb.Status_STATUS_FAILED,
			wantErr: "credential billing is not released for job shop"},
		{name: "credential released to no job", credential: "loose", want: agentpb.Status_STATUS_FAILED,
			wantErr: "credential loose is not released for job shop"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := pg
			c.Labels = map[string]string{"hortix.db.credential": tt.credential}
			for k, v := range pg.Labels {
				c.Labels[k] = v
			}
			fx := newExecFixture(t, c)
			var envs [][]string
			fx.eng.ExecFunc = func(_ string, cmd, env []string, _ io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
				envs = append(envs, env)
				if cmd[0] == "pg_dump" || cmd[0] == "pg_dumpall" {
					_, _ = io.WriteString(stdout, "-- dump\n")
				}
				return dockerx.ExecResult{}, nil
			}
			pol, p := execPolicy(t, "a")
			p.Credentials = []*agentpb.CredentialSpec{
				{Id: "pg", User: "backup", Password: password, Jobs: []string{"shop"}},
				{Id: "billing", User: "billing", Password: password, Jobs: []string{"billing"}},
				{Id: "loose", User: "loose", Password: password},
			}

			r := fx.ex.Run(context.Background(), fx.job(), pol, p, agentpb.Trigger_TRIGGER_MANUAL)

			if r.GetStatus() != tt.want {
				t.Fatalf("status = %v, want %v (%s)", r.GetStatus(), tt.want, r.GetError())
			}
			if !strings.Contains(r.GetError(), tt.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", r.GetError(), tt.wantErr)
			}
			if strings.Contains(fmt.Sprint(r), password) {
				t.Fatal("run result contains the password")
			}
			gotPassword := slices.ContainsFunc(envs, func(env []string) bool {
				return slices.Contains(env, "PGPASSWORD="+password)
			})
			if tt.wantErr == "" && !gotPassword {
				t.Fatalf("dump did not get the credential's password; envs %d", len(envs))
			}
			if tt.wantErr != "" && gotPassword {
				t.Fatal("a container of a job the credential is not released to got its password")
			}
		})
	}
}

func TestCredentialLookupFunc(t *testing.T) {
	p := &agentpb.EffectivePolicy{Credentials: []*agentpb.CredentialSpec{
		{Id: "unbound", User: "u1", Password: "pw1"},
		{Id: "bound", User: "u3", Password: "pw3", Jobs: []string{"billing", "shop"}},
	}}
	tests := []struct {
		name, job, id, wantUser, wantPassword, wantErr string
	}{
		{name: "released to no job", job: "any", id: "unbound", wantErr: "credential unbound is not released for job any: " + releaseHint},
		{name: "unknown", job: "shop", id: "nope", wantErr: "credential nope is not available on this agent: " + releaseHint},
		{name: "bound to job", job: "shop", id: "bound", wantUser: "u3", wantPassword: "pw3"},
		{name: "bound to other jobs", job: "evil", id: "bound", wantErr: "credential bound is not released for job evil: " + releaseHint},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cr, err := credentialLookup(p)(context.Background(), tt.job, tt.id)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || cr.User != tt.wantUser || cr.Password != tt.wantPassword {
				t.Fatalf("lookup = %q, %v", cr.User, err)
			}
		})
	}
}
