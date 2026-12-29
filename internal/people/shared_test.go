package people

import "testing"

func TestAddressKey(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.9": "203.0.113.9", "::ffff:203.0.113.9": "203.0.113.9", "2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64", "2001:db8:1:2:bbbb::9": "2001:db8:1:2::/64",
		"10.0.0.1": "", "192.168.1.2": "", "127.0.0.1": "", "fe80::1%eth0": "", "fd00::1": "", "203.0.113.0/24": "", "": "",
	} {
		if got := AddressKey(in); got != want {
			t.Errorf("AddressKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSharedAndNeighbours(t *testing.T) {
	p := int64(1)
	uses := []AddressUse{
		{Address: "a", UserID: 1, PersonID: &p, IsDisabled: true, LastSeen: 1},
		{Address: "a", UserID: 2, PersonID: &p, LastSeen: 2}, // the same person
		{Address: "b", UserID: 1, PersonID: &p, IsDisabled: true, LastSeen: 3},
		{Address: "b", UserID: 3, LastSeen: 4},
		{Address: "c", UserID: 4}, {Address: "c", UserID: 5}, {Address: "c", UserID: 6},
		{Address: "d", UserID: 2, PersonID: &p}, {Address: "d", UserID: 3, LastSeen: 9},
	}
	got := Shared(uses)
	if len(got) != 3 || got[0].Address != "b" || got[0].People != 2 || got[1].Address != "c" || got[1].People != 3 || got[2].Address != "d" {
		t.Fatalf("shared: %+v", got)
	}
	n := Neighbours(uses, []int64{1, 2})
	if len(n) != 1 || n[0].UserID != 3 || n[0].Addresses != 2 || n[0].LastSeen != 9 {
		t.Fatalf("neighbours: %+v", n)
	}
}
