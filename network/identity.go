package network

import (
	"fmt"

	"github.com/amrshadid/go-dicom/valuerep"
)

// checkIdentity reports whether the implementation identity a NetworkConfig
// names can be sent: a class UID of at most 64 characters (PS3.5 9.1) and a
// version name of at most 16 characters of the default repertoire, no
// backslash (PS3.7 D.3.3.2). Empty values keep the library's own and pass.
func checkIdentity(cfg NetworkConfig) error {
	if u := cfg.ImplementationClassUID; u != "" {
		if err := valuerep.ValidateUID(u); err != nil {
			return fmt.Errorf("ImplementationClassUID: %w", err)
		}
	}
	v := cfg.ImplementationVersionName
	if len(v) > 16 {
		return fmt.Errorf("ImplementationVersionName %q is longer than 16 characters", v)
	}
	for _, c := range []byte(v) {
		if c < 0x20 || c > 0x7E || c == '\\' {
			return fmt.Errorf("ImplementationVersionName %q holds a character outside the default repertoire", v)
		}
	}
	return nil
}
