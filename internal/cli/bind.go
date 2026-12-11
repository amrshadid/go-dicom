package cli

import (
	"flag"
	"fmt"
	"strings"
)

// addBindFlag adds -bind, the address a server listens on, to a server
// command. The default, empty, is every interface, as before the flag.
func addBindFlag(fs *flag.FlagSet, bind *string) {
	fs.StringVar(bind, "bind", "", "Address to listen on, such as 127.0.0.1 or ::1 "+
		"(default: every interface)")
}

// bindHost is -bind as network.SCPConfig.BindAddress takes it, which joins
// it to the port with a colon: an IPv6 address is bracketed so that the
// colons of the address are not read as the port's.
func bindHost(bind string) string {
	bind = strings.TrimSpace(bind)
	if strings.Contains(bind, ":") && !strings.HasPrefix(bind, "[") {
		return "[" + bind + "]"
	}
	return bind
}

// printBind writes the line of a server's banner that names the address it
// listens on, when -bind gave one; label is padded to the banner's column.
func printBind(label, bind string) {
	if bind = strings.TrimSpace(bind); bind != "" {
		fmt.Printf("  %s%s\n", label, bind)
	}
}
