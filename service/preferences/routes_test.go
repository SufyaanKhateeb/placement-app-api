package preferences

import (
	"strings"
	"testing"
)

func TestCareerFields(t *testing.T) {
	if !valid(strings.Repeat("社", 200)) || valid(strings.Repeat("a", 201)) || valid("qa\x00") || valid("a\nb") {
		t.Fatal("career preferences must be bounded single lines")
	}
}
