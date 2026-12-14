// Package exitcode defines the subset of sysexits.h codes used to tell Postfix
// whether a failure is permanent (bounce) or temporary (retry).
package exitcode

const (
	OK          = 0  // success
	Usage       = 64 // command line usage error
	DataErr     = 65 // data format error
	NoUser      = 67 // addressee unknown
	Unavailable = 69 // service unavailable
	Software    = 70 // internal software error
	TempFail    = 75 // temporary failure; Postfix should retry later
	NoPerm      = 77 // permission denied; permanent reject, no retry
	Config      = 78 // configuration error
)
