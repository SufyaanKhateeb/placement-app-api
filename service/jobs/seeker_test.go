package jobs

import (
	"reflect"
	"testing"
)

func TestResumeComparisonReportsExactQuotesAndMissingEvidence(t *testing.T) {
	actual := compareResume("- Python\n- Java\nC++\n--verbose",
		"Built analysis tools in PYTHON.\nJavaScript only.\nNo C++ experience yet.\nUsed the --verbose flag.")
	expected := []resumeComparison{
		{Requirement: "Python", Quote: "Built analysis tools in PYTHON."},
		{Requirement: "Java"},
		{Requirement: "C++", Quote: "No C++ experience yet."},
		{Requirement: "--verbose", Quote: "Used the --verbose flag."},
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("unexpected comparison: %#v", actual)
	}
}
