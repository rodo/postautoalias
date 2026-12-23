//go:build !customwords

package wordlist

import _ "embed"

//go:embed fr.txt
var raw string
