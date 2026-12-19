package marker_test

import (
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/marker"
)

type blocked struct {
	From string `json:"from"`
	Run  int    `json:"run"`
}

func TestRoundTrip(t *testing.T) {
	in := blocked{From: "Plan Review", Run: 3}
	body := "Waiting for your answer.\n\n" + marker.MustEncode("blocked", in)

	var out blocked
	ok, err := marker.Decode(body, "blocked", &out)
	if err != nil || !ok {
		t.Fatalf("Decode = %v, %v; want true, nil", ok, err)
	}
	if out != in {
		t.Errorf("Decode = %+v, want %+v", out, in)
	}
}

func TestEncodedMarkerIsAHiddenHTMLComment(t *testing.T) {
	m := marker.MustEncode("plan", map[string]string{"x": "y"})
	if !strings.HasPrefix(m, "<!-- orthanc:plan ") || !strings.HasSuffix(m, " -->") {
		t.Errorf("marker = %q, want an HTML comment tagged orthanc:plan", m)
	}
}

func TestValuesCannotCloseTheComment(t *testing.T) {
	in := map[string]string{"note": "evil --> <script>"}
	m := marker.MustEncode("plan", in)
	if strings.Count(m, "-->") != 1 {
		t.Fatalf("marker %q closes the comment early", m)
	}
	var out map[string]string
	if ok, err := marker.Decode(m, "plan", &out); !ok || err != nil || out["note"] != in["note"] {
		t.Errorf("Decode = %v, %v, %v", ok, err, out)
	}
}

func TestDecodeMissingKindReportsFalse(t *testing.T) {
	var out blocked
	ok, err := marker.Decode("no markers here <!-- orthanc:plan {} -->", "blocked", &out)
	if ok || err != nil {
		t.Errorf("Decode = %v, %v; want false, nil", ok, err)
	}
}

func TestDecodeMalformedJSONIsAnError(t *testing.T) {
	var out blocked
	ok, err := marker.Decode("<!-- orthanc:blocked {not json} -->", "blocked", &out)
	if ok || err == nil {
		t.Errorf("Decode = %v, %v; want false, error", ok, err)
	}
}

func TestKindMustNotMatchAPrefix(t *testing.T) {
	var out blocked
	ok, _ := marker.Decode(`<!-- orthanc:blocked-old {"from":"x"} -->`, "blocked", &out)
	if ok {
		t.Errorf("kind %q matched marker of kind %q", "blocked", "blocked-old")
	}
}

func TestStripRemovesEveryMarker(t *testing.T) {
	body := "Plan text\n\n" + marker.MustEncode("plan", 1) + "\n" + marker.MustEncode("run", map[string]string{"id": "x"})
	if got := marker.Strip(body); got != "Plan text" {
		t.Errorf("Strip = %q", got)
	}
}
