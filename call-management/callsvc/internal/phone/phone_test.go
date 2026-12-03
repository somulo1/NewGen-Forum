package phone

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		in, home, want string
		kind           Kind
		bad            bool
	}{
		{"0712 345 678", "KE", "+254712345678", Mobile, false},
		{"+254712345678", "KE", "+254712345678", Mobile, false},
		{"254712345678", "KE", "+254712345678", Mobile, false},
		{"712345678", "KE", "+254712345678", Mobile, false},
		{"0110 123 456", "KE", "+254110123456", Mobile, false},
		{"020 2345678", "KE", "+254202345678", Landline, false},
		{"0800 720 000", "KE", "+254800720000", TollFree, false},
		{"0900 123 456", "KE", "+254900123456", Premium, false},
		{"+44 20 7946 0958", "KE", "+442079460958", International, false},
		{"00256772123456", "KE", "+256772123456", International, false},
		{"999", "KE", "999", Emergency, false},
		{"112", "KE", "112", Emergency, false},
		{"0712-34", "KE", "", "", true},
		{"0712345678;", "KE", "", "", true},
		{"+0712345678", "KE", "", "", true},
		{"", "KE", "", "", true},
		{"0712345678", "XX", "", "", true},
	}
	for _, c := range cases {
		got, kind, err := Parse(c.in, c.home)
		if c.bad {
			if err == nil {
				t.Errorf("%q: want error, got %s", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want || kind != c.kind {
			t.Errorf("%q: got %s %s %v, want %s %s", c.in, got, kind, err, c.want, c.kind)
		}
	}
}
