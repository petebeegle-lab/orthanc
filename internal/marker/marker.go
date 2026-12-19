// Package marker reads and writes orthanc's hidden bookkeeping in issue
// comments: an HTML comment of the form <!-- orthanc:<kind> <json> -->.
// GitHub hides HTML comments when rendering, so the human never sees them.
package marker

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Encode returns the marker for kind holding v as JSON. encoding/json escapes
// '<' and '>', so no value can close the HTML comment early.
func Encode(kind string, v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode %s marker: %w", kind, err)
	}
	return fmt.Sprintf("<!-- orthanc:%s %s -->", kind, b), nil
}

// MustEncode is Encode for values that always marshal.
func MustEncode(kind string, v any) string {
	m, err := Encode(kind, v)
	if err != nil {
		panic(err)
	}
	return m
}

// Decode finds the first marker of kind in body and unmarshals it into v.
// It reports false, with no error, when body has no marker of that kind.
func Decode(body, kind string, v any) (bool, error) {
	re := regexp.MustCompile(`<!-- orthanc:` + regexp.QuoteMeta(kind) + ` (.*?) -->`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		return false, nil
	}
	if err := json.Unmarshal([]byte(m[1]), v); err != nil {
		return false, fmt.Errorf("decode %s marker: %w", kind, err)
	}
	return true, nil
}

var anyMarker = regexp.MustCompile(`<!-- orthanc:[a-z0-9-]+ .*? -->`)

// Strip removes every orthanc marker from body and trims the result.
func Strip(body string) string {
	return strings.TrimSpace(anyMarker.ReplaceAllString(body, ""))
}
