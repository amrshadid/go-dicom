package tag

import "testing"

// TestReservedOddGroupsAreNotPrivate: PS3.5 7.1.1 makes private an odd group
// "that is not (0001,eeee), (0003,eeee), (0005,eeee), (0007,eeee), or
// (FFFF,eeee)". They were counted private, so (0001,0010) was taken for a
// Private Creator.
func TestReservedOddGroupsAreNotPrivate(t *testing.T) {
	for _, g := range []uint16{0x0001, 0x0003, 0x0005, 0x0007, 0xFFFF} {
		if New(g, 0x0010).IsPrivate() || New(g, 0x0010).IsPrivateCreator() {
			t.Errorf("(%04X,0010) is private", g)
		}
	}
	for _, g := range []uint16{0x0009, 0x0029, 0x7FE1, 0xFFFD} {
		if !New(g, 0x0010).IsPrivate() || !New(g, 0x0010).IsPrivateCreator() {
			t.Errorf("(%04X,0010) is not a private creator", g)
		}
	}
	if New(0x0008, 0x0010).IsPrivate() {
		t.Error("(0008,0010) is private")
	}
}
