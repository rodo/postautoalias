package core

import "testing"

func TestContainsControl(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"plain address", "jean@exemple.com", false},
		{"utf8 accents", "jean.élève@exemple.com", false},
		{"leading dash is not a control byte", "-C/etc/evil.cf", false},
		{"carriage return", "a\rb", true},
		{"line feed", "a\nb", true},
		{"nul", "a\x00b", true},
		{"tab", "a\tb", true},
		{"del", "a\x7fb", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContainsControl(tc.in); got != tc.want {
				t.Errorf("ContainsControl(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
