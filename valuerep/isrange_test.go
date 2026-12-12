package valuerep

import "testing"

// TestValidateValueAndCheckValueAgreeOnIS: CheckValue refused an IS outside
// a signed 32-bit integer (PS3.5 Table 6.2-1) and ValidateValue passed it.
// They judge it the same way now.
func TestValidateValueAndCheckValueAgreeOnIS(t *testing.T) {
	for _, c := range []struct {
		value string
		ok    bool
	}{
		{"2147483647", true}, {"-2147483648", true}, {" 12 ", true}, {`1\2`, true},
		{"2147483648", false}, {"-2147483649", false}, {`1\2147483648`, false},
	} {
		validated := ValidateValue("IS", c.value) == nil
		checked := len(CheckValue("IS", []byte(c.value))) == 0
		if validated != c.ok || checked != c.ok {
			t.Errorf("IS %q: ValidateValue %v, CheckValue %v; want %v", c.value, validated, checked, c.ok)
		}
	}
}
