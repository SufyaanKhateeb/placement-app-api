package profiles

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProfileMarkdown(t *testing.T) {
	for _, readme := range []string{
		"<script>alert(1)</script>", "Test <b>here</b>", "![pixel](https://tracker.invalid)",
		"[visit](javascript:alert(1))", "[visit][ref]\n\n[ref]: data:text/html,unsafe",
		"<javascript:alert>", "[visit](https://user@host.example)", strings.Repeat("é", maxReadmeBytes/2+1),
	} {
		if _, err := render(readme); err == nil {
			t.Fatal("accepted invalid Markdown")
		}
	}
	got, err := render("**Hello** [work](https://example.org)\n\n`<script>`")
	if err != nil || !strings.Contains(got, "<strong>Hello</strong>") || !strings.Contains(got, "https://example.org") || strings.Contains(got, "<script>") {
		t.Fatalf("unsafe or broken output %q (%v)", got, err)
	}
}

func TestShowcaseProjection(t *testing.T) {
	var doc document
	if err := json.Unmarshal([]byte(`{"displayName":"Amira","readme":"**Hello**","email":"hidden","grades":[2],"answers":"hidden","resume":"hidden"}`), &doc); err != nil {
		t.Fatal(err)
	}
	shown, err := doc.prepare()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(shown)
	if err != nil || strings.Contains(string(data), "hidden") || strings.Contains(string(data), "readme") || !strings.Contains(string(data), "Amira") {
		t.Fatalf("incorrect projection %s", data)
	}
	doc.Projects = []project{{Name: "Work", URL: "javascript:alert(1)"}}
	if _, err := doc.prepare(); err == nil {
		t.Fatal("invalid project URL accepted")
	}
}
