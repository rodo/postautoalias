package wordlist

import "testing"

func TestEmbeddedList(t *testing.T) {
	words, err := Words()
	if err != nil {
		t.Fatal(err)
	}
	if len(words) < 1000 {
		t.Fatalf("embedded list has only %d words", len(words))
	}
}

func TestParse(t *testing.T) {
	words, err := Parse("# comment\npomme\n\n radis \npomme\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 2 || words[0] != "pomme" || words[1] != "radis" {
		t.Fatalf("words = %q", words)
	}
	for _, bad := range []string{"pomme\nab\n", "pomme\nabcdefg\n", "pomme\npâte\n", "pomme\nPomme\n", "pomme\n", ""} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) = nil error, want error", bad)
		}
	}
}
