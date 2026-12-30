//go:build weftdev

package route

import "os"

// underDev reports whether the app runs under weft dev. A production build says
// no whatever its environment is.
func underDev() bool { return os.Getenv("WEFT_DEV") == "1" }
