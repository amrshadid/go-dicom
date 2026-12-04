package hooks_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/hooks"
)

// TestFilteringHookFuncReturnsNilWhenFiltered: as its documentation says,
// the hook returns the element when the predicate holds, and nil with no
// error when it does not.
func TestFilteringHookFuncReturnsNilWhenFiltered(t *testing.T) {
	elem := dataelem.NewDataElement("0010,0010", dataelem.PN, "Smith^John")
	keep := hooks.FilteringHookFunc(func(*dataelem.DataElement) bool { return true })
	drop := hooks.FilteringHookFunc(func(*dataelem.DataElement) bool { return false })
	if got, err := keep(elem, hooks.PreSerialization); got != elem || err != nil {
		t.Errorf("kept: %v, %v", got, err)
	}
	if got, err := drop(elem, hooks.PreSerialization); got != nil || err != nil {
		t.Errorf("filtered: %v, %v; want nil, nil", got, err)
	}
	// In a chain a nil element still stops the chain with an error.
	chain := hooks.NewHookChain()
	_ = chain.RegisterHook(hooks.PreSerialization, drop)
	if got, err := chain.ExecuteHooks(elem, hooks.PreSerialization); got != nil || err == nil {
		t.Errorf("chain: %v, %v; want nil and an error", got, err)
	}
}
