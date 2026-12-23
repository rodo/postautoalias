//go:build customwords

package wordlist

import _ "embed"

// custom.txt is copied here by `make build WORDS=path/to/list.txt`.
//
//go:embed custom.txt
var raw string
