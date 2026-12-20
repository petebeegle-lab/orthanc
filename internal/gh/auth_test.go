package gh_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func testKeyPEM(t *testing.T) []byte {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
}

func TestAppClientUsesTheOrgInstallationToken(t *testing.T) {
	f := newFake(t)
	f.route("GET /orgs/petebeegle-lab/installation", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Errorf("installation lookup auth = %q, want an App JWT", r.Header.Get("Authorization"))
		}
		writeJSON(w, obj{"id": 4242})
	})
	f.route("POST /app/installations/4242/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, obj{"token": "ghs_installation", "expires_at": "2099-01-01T00:00:00Z"})
	})
	f.op("RepoIDs", func(map[string]any) any {
		return obj{"data": obj{"repository": obj{"id": "R_1", "owner": obj{"id": "O_1"}}}}
	})

	c, err := gh.NewAppClient(context.Background(), gh.AppAuth{AppID: 1, PrivateKey: testKeyPEM(t), Owner: "petebeegle-lab", BaseURL: f.srv.URL})
	if err != nil {
		t.Fatalf("NewAppClient: %v", err)
	}
	if _, _, err := c.RepoIDs(context.Background(), "petebeegle-lab", "orthanc"); err != nil {
		t.Fatalf("RepoIDs: %v", err)
	}
	last := f.headers[len(f.headers)-1]
	if got := last.Get("Authorization"); got != "token ghs_installation" {
		t.Errorf("GraphQL auth = %q, want the installation token", got)
	}
}

func TestTokenClientSendsTheToken(t *testing.T) {
	f := newFake(t)
	f.op("RepoIDs", func(map[string]any) any {
		return obj{"data": obj{"repository": obj{"id": "R_1", "owner": obj{"id": "O_1"}}}}
	})
	c := gh.NewTokenClient("ghp_user", f.srv.URL)
	if _, _, err := c.RepoIDs(context.Background(), "petebeegle-lab", "orthanc"); err != nil {
		t.Fatalf("RepoIDs: %v", err)
	}
	if got := f.headers[0].Get("Authorization"); got != "Bearer ghp_user" {
		t.Errorf("auth = %q", got)
	}
}

func TestNewAppClientAcceptsAKeyWhoseLineBreaksBecameSpaces(t *testing.T) {
	// Pasting a PEM into a single-line field (1Password's text fields do
	// this) turns its line breaks into spaces.
	flat := []byte(strings.ReplaceAll(strings.TrimSpace(string(testKeyPEM(t))), "\n", " "))

	f := newFake(t)
	f.route("GET /orgs/petebeegle-lab/installation", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, obj{"id": 1}) })
	if _, err := gh.NewAppClient(context.Background(), gh.AppAuth{AppID: 1, PrivateKey: flat, Owner: "petebeegle-lab", BaseURL: f.srv.URL}); err != nil {
		t.Errorf("NewAppClient rejected a flattened key: %v", err)
	}
}

func TestNewAppClientNamesTheWrongKindOfKey(t *testing.T) {
	ssh := []byte("-----BEGIN OPENSSH PRIVATE KEY----- b3BlbnNzaC1rZXk= -----END OPENSSH PRIVATE KEY-----")
	_, err := gh.NewAppClient(context.Background(), gh.AppAuth{AppID: 1, PrivateKey: ssh, Owner: "petebeegle-lab", BaseURL: "http://unused"})
	if err == nil || !strings.Contains(err.Error(), "OPENSSH") || !strings.Contains(err.Error(), "GitHub App") {
		t.Errorf("err = %v, want it to say this is an SSH key, not the App's key", err)
	}
}
