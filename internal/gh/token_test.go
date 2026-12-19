package gh_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func appFake(t *testing.T) *fakeGitHub {
	t.Helper()
	f := newFake(t)
	f.route("GET /orgs/petebeegle-lab/installation", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, obj{"id": 4242})
	})
	return f
}

func TestRepoTokenIsLimitedToOneRepoAndContentsWrite(t *testing.T) {
	f := appFake(t)
	var asked map[string]any
	f.route("POST /app/installations/4242/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&asked)
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, obj{"token": "ghs_repo", "expires_at": "2099-01-01T00:00:00Z"})
	})
	c, err := gh.NewAppClient(context.Background(), gh.AppAuth{AppID: 1, PrivateKey: testKeyPEM(t), Owner: "petebeegle-lab", BaseURL: f.srv.URL})
	if err != nil {
		t.Fatal(err)
	}

	tok, exp, err := c.RepoToken(context.Background(), "petebeegle-lab/orthanc")
	if err != nil {
		t.Fatalf("RepoToken: %v", err)
	}
	if tok != "ghs_repo" || !exp.Equal(time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("token = %q, expires %v", tok, exp)
	}
	repos, _ := asked["repositories"].([]any)
	perms, _ := asked["permissions"].(map[string]any)
	if len(repos) != 1 || repos[0] != "orthanc" {
		t.Errorf("repositories = %v, want only orthanc", asked["repositories"])
	}
	if len(perms) != 1 || perms["contents"] != "write" {
		t.Errorf("permissions = %v, want only contents: write", asked["permissions"])
	}
}

func TestRepoTokenRefusesAnotherOwner(t *testing.T) {
	f := appFake(t)
	c, err := gh.NewAppClient(context.Background(), gh.AppAuth{AppID: 1, PrivateKey: testKeyPEM(t), Owner: "petebeegle-lab", BaseURL: f.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.RepoToken(context.Background(), "someone-else/repo"); err == nil {
		t.Error("RepoToken minted a token for a repo outside the installation's owner")
	}
}

func TestRepoTokenNeedsAnAppClient(t *testing.T) {
	c := gh.NewTokenClient("ghp_user", "http://unused")
	if _, _, err := c.RepoToken(context.Background(), "petebeegle-lab/orthanc"); err == nil {
		t.Error("RepoToken worked without App credentials")
	}
}

func TestBotIdentity(t *testing.T) {
	f := appFake(t)
	f.route("GET /app", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, obj{"slug": "orthanc-petebeegle-labs"})
	})
	f.route("POST /app/installations/4242/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, obj{"token": "ghs_installation", "expires_at": "2099-01-01T00:00:00Z"})
	})
	f.route("GET /users/orthanc-petebeegle-labs[bot]", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, obj{"id": 99, "login": "orthanc-petebeegle-labs[bot]"})
	})
	c, err := gh.NewAppClient(context.Background(), gh.AppAuth{AppID: 1, PrivateKey: testKeyPEM(t), Owner: "petebeegle-lab", BaseURL: f.srv.URL})
	if err != nil {
		t.Fatal(err)
	}

	id, err := c.BotIdentity(context.Background())
	if err != nil {
		t.Fatalf("BotIdentity: %v", err)
	}
	if id.Login != "orthanc-petebeegle-labs[bot]" || id.Email != "99+orthanc-petebeegle-labs[bot]@users.noreply.github.com" {
		t.Errorf("identity = %+v", id)
	}
}
