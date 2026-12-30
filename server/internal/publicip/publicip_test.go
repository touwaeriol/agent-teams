package publicip

import (
	"net/netip"
	"testing"
)

func TestIs(t *testing.T) {
	deny, err := ParseDeny("51.81.1.2, 2607:5300:203:1::7")
	if err != nil {
		t.Fatal(err)
	}
	for a, want := range map[string]bool{"8.8.8.8": true, "2606:4700::1": true, "127.0.0.1": false, "10.1.2.3": false,
		"172.42.0.1": true, "172.17.0.1": false, "100.64.0.1": false, "169.254.169.254": false, "0.0.0.0": false, "::1": false, "::": false,
		"::ffff:10.0.0.1": false, "::ffff:8.8.8.8": true, "64:ff9b::a00:1": false, "2002:a00:1::": false, "fd00:ec2::254": false,
		"fe80::1%eth0": false, "224.0.0.1": false, "255.255.255.255": false, "51.81.1.2": false, "2607:5300:203:1:ffff::1": false,
		"2607:5300:203:2::1": true, "2606:4700::5efe:a00:1": false} {
		if got := Is(netip.MustParseAddr(a), deny); got != want {
			t.Errorf("%s public = %v", a, got)
		}
	}
	if _, err := ParseDeny("nonsense"); err == nil {
		t.Error("parsed nonsense")
	}
}

func TestParseDeny(t *testing.T) {
	got, err := ParseDeny("51.81.184.226,2604:2dc0:203:e200::5 198.51.100.7/24,::ffff:1.2.3.4,::ffff:51.81.1.0/120")
	want := prefixes("51.81.184.226/32", "2604:2dc0:203:e200::/64", "198.51.100.0/24", "1.2.3.4/32", "51.81.1.0/24")
	if err != nil || len(got) != len(want) {
		t.Fatalf("%v %v", got, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%v, want %v", got[i], want[i])
		}
	}
	for _, bad := range []string{"example.com", "1.2.3.4/33", "1.2.3", "::ffff:0:0/90", "fe80::1%eth0"} {
		if _, err := ParseDeny(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
