package trace

import (
	"bytes"
	"regexp"
	"testing"
)

func TestNilFuncIsNoop(t *testing.T) {
	var f Func
	f.Printf("nothing %d", 1) // must not panic
}

func TestTo(t *testing.T) {
	var buf bytes.Buffer
	f := To(&buf)
	f.Printf("step %s=%d", "a", 1)
	f.Printf("done")
	re := regexp.MustCompile(`^\[verbose \+ *[0-9]+\.[0-9]ms\] step a=1\n\[verbose \+ *[0-9]+\.[0-9]ms\] done\n$`)
	if !re.MatchString(buf.String()) {
		t.Fatalf("output = %q", buf.String())
	}
}
