package gh_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
)

func TestRepoIDs(t *testing.T) {
	f := newFake(t)
	f.op("RepoIDs", func(vars map[string]any) any {
		if vars["owner"] != "petebeegle-lab" || vars["name"] != "orthanc" {
			t.Errorf("vars = %v", vars)
		}
		return obj{"data": obj{"repository": obj{"id": "R_1", "owner": obj{"id": "O_1"}}}}
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	repoID, ownerID, err := c.RepoIDs(context.Background(), "petebeegle-lab", "orthanc")
	if err != nil || repoID != "R_1" || ownerID != "O_1" {
		t.Errorf("RepoIDs = %q, %q, %v", repoID, ownerID, err)
	}
}

func TestCreateProjectLinksTheRepo(t *testing.T) {
	f := newFake(t)
	f.op("CreateProject", func(vars map[string]any) any {
		if vars["owner"] != "O_1" || vars["repo"] != "R_1" || vars["title"] != "orthanc" {
			t.Errorf("vars = %v", vars)
		}
		return obj{"data": obj{"createProjectV2": obj{"projectV2": obj{"number": 3}}}}
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	n, err := c.CreateProject(context.Background(), "O_1", "R_1", "orthanc")
	if err != nil || n != 3 {
		t.Errorf("CreateProject = %d, %v", n, err)
	}
}

func TestSetStatusOptionsSendsIDsColorsAndDescriptions(t *testing.T) {
	f := newFake(t)
	f.op("SetStatusOptions", func(map[string]any) any {
		return obj{"data": obj{"updateProjectV2Field": obj{"projectV2Field": obj{"id": "FIELD_STATUS"}}}}
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	opts := []gh.Option{
		{ID: "o1", Name: "Ready", Color: "BLUE", Description: "Start here"},
		{Name: "Planning", Color: "PURPLE", Description: "An agent writes a plan"},
	}
	if err := c.SetStatusOptions(context.Background(), "FIELD_STATUS", opts); err != nil {
		t.Fatalf("SetStatusOptions: %v", err)
	}
	calls := f.callsTo("SetStatusOptions")
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	raw, _ := json.Marshal(calls[0].Vars["options"])
	var got []map[string]any
	_ = json.Unmarshal(raw, &got)
	if len(got) != 2 {
		t.Fatalf("options = %s", raw)
	}
	if got[0]["id"] != "o1" || got[0]["name"] != "Ready" || got[0]["color"] != "BLUE" || got[0]["description"] != "Start here" {
		t.Errorf("option 0 = %v", got[0])
	}
	if _, hasID := got[1]["id"]; hasID || got[1]["name"] != "Planning" || got[1]["color"] != "PURPLE" {
		t.Errorf("option 1 = %v, want a new option with no id", got[1])
	}
	if calls[0].Vars["field"] != "FIELD_STATUS" {
		t.Errorf("field = %v", calls[0].Vars["field"])
	}
}

func TestLabelsListAndCreate(t *testing.T) {
	f := newFake(t)
	f.route("GET /repos/petebeegle-lab/orthanc/labels", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q", r.URL.Query().Get("per_page"))
		}
		writeJSON(w, arr{obj{"name": "bug", "color": "d73a4a", "description": "Broken"}})
	})
	var created map[string]string
	f.route("POST /repos/petebeegle-lab/orthanc/labels", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&created)
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, created)
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)
	ctx := context.Background()

	labels, err := c.Labels(ctx, "petebeegle-lab/orthanc")
	if err != nil || len(labels) != 1 || labels[0].Name != "bug" {
		t.Fatalf("Labels = %+v, %v", labels, err)
	}
	err = c.CreateLabel(ctx, "petebeegle-lab/orthanc", gh.Label{Name: "orthanc:paused", Color: "808080", Description: "orthanc skips this issue"})
	if err != nil {
		t.Fatalf("CreateLabel: %v", err)
	}
	if created["name"] != "orthanc:paused" || created["color"] != "808080" || created["description"] != "orthanc skips this issue" {
		t.Errorf("created = %v", created)
	}
}

func TestRESTErrorsIncludeStatusAndMessage(t *testing.T) {
	f := newFake(t)
	f.route("POST /repos/petebeegle-lab/orthanc/labels", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(w, obj{"message": "Resource not accessible by integration"})
	})
	c := gh.NewClient(f.srv.Client(), f.srv.URL)

	err := c.CreateLabel(context.Background(), "petebeegle-lab/orthanc", gh.Label{Name: "x", Color: "000000"})
	if err == nil || !contains(err.Error(), "403") || !contains(err.Error(), "Resource not accessible by integration") {
		t.Errorf("err = %v", err)
	}
}
