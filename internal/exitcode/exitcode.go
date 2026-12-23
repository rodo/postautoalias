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

// Name returns the sysexits.h name of code, e.g. "EX_TEMPFAIL", for logs.
func Name(code int) string {
	switch code {
	case OK:
		return "EX_OK"
	case Usage:
		return "EX_USAGE"
	case DataErr:
		return "EX_DATAERR"
	case NoUser:
		return "EX_NOUSER"
	case Unavailable:
		return "EX_UNAVAILABLE"
	case Software:
		return "EX_SOFTWARE"
	case TempFail:
		return "EX_TEMPFAIL"
	case NoPerm:
		return "EX_NOPERM"
	case Config:
		return "EX_CONFIG"
	}
	return "unknown"
}
