package engine

import "testing"

func TestOutcomeMapsDialStatusesAndCauses(t *testing.T) {
	cases := []struct {
		status string
		cause  int
		result string
		retry  bool
	}{
		{"BUSY", 0, "busy", false}, {"NOANSWER", 0, "no_answer", false}, {"CANCEL", 0, "cancelled", false},
		{"CHANUNAVAIL", 0, "failed", true}, {"", 17, "busy", false}, {"", 19, "no_answer", false},
		{"", 21, "rejected", false}, {"", 1, "invalid_number", false}, {"", 20, "unreachable", false},
		{"", 38, "failed", true}, {"", 16, "failed", false},
	}
	for _, c := range cases {
		if r, _, retry := outcome(c.status, c.cause); r != c.result || retry != c.retry {
			t.Errorf("%q/%d: %s %v", c.status, c.cause, r, retry)
		}
	}
}
