package mailmsg

import (
	"os"
	"testing"
)

// TestExampleEML keeps the documented sample message (examples/message.eml)
// parseable and carrying a valid "new" command.
func TestExampleEML(t *testing.T) {
	f, err := os.Open("../../examples/message.eml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in, err := Parse(f)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := ParseCommand(in.Subject).Kind; got != CmdNew {
		t.Fatalf("command = %v, want CmdNew (subject %q)", got, in.Subject)
	}
	if in.From == "" {
		t.Fatal("From header not parsed")
	}
}
