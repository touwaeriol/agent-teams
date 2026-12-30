package egress

import (
	"net/netip"
	"testing"
	"time"
)

func testPolicy(t *testing.T, r Resolver) *Policy {
	t.Helper()
	host, err := ParseDeny("51.81.184.226, 2604:2dc0:203:e200::")
	if err != nil {
		t.Fatal(err)
	}
	p := NewPolicy(host, r)
	p.SetNetworks(prefixes("172.17.0.0/16", "172.42.0.0/16", "172.45.0.0/16", "2a01:4f8:1:2::/64"), true)
	return p
}

func TestCheck(t *testing.T) {
	p := testPolicy(t, nil)
	allowed := []string{
		"8.8.8.8", "1.1.1.1", "172.15.255.255", "172.32.0.1", "172.41.0.1", "100.63.0.1", "100.128.0.1", "51.81.184.225",
		"192.0.1.1", "223.255.255.255", "::ffff:8.8.8.8",
		"2606:4700:4700::1111", "2001:4860:4860::8888", "2604:2dc0:203:e201::1", "2001:200::1", "2a01:4f8:1:3::1",
	}
	for _, s := range allowed {
		if err := p.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s denied", s)
		}
	}
	denied := map[string][]string{
		"unspecified, this network": {"0.0.0.0", "0.1.2.3", "::"},
		"loopback":                  {"127.0.0.1", "127.255.0.1", "::1"},
		"private":                   {"10.60.1.7", "172.16.0.1", "172.31.255.255", "192.168.96.2", "100.64.0.1", "100.100.100.200"},
		"link-local, metadata":      {"169.254.169.254", "fe80::1", "fe80::1%eth0", "fd00:ec2::254"},
		"docker outside RFC 1918":   {"172.42.0.1", "172.45.255.254", "2a01:4f8:1:2::1"},
		"the machine itself":        {"51.81.184.226", "2604:2dc0:203:e200::", "2604:2dc0:203:e200:ffff::1"},
		"multicast, reserved":       {"224.0.0.1", "239.255.255.250", "240.0.0.1", "255.255.255.255", "ff02::1"},
		"special purpose": {"192.0.0.8", "192.0.2.1", "192.88.99.1", "198.18.0.1", "198.19.255.255", "198.51.100.1", "203.0.113.1",
			"2001:db8::1", "3fff::1", "100::1"},
		"site-local, unique local": {"fec0::1", "fc00::1", "fdff::1"},
		"IPv4-mapped":              {"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:172.42.0.1", "::ffff:51.81.184.226", "::ffff:169.254.169.254"},
		"IPv4-compatible":          {"::127.0.0.1", "::10.0.0.1"},
		"IPv4-translated":          {"::ffff:0:10.0.0.1"},
		"NAT64":                    {"64:ff9b::10.0.0.1", "64:ff9b::51.81.184.226", "64:ff9b:1::10.0.0.1"},
		"6to4":                     {"2002:a00:1::1", "2002:ac2a:1::1", "2002:7f00:1::"},
		"Teredo":                   {"2001::1", "2001:0:4136:e378:8000:63bf:3fff:fdd2"},
		"ISATAP":                   {"2606:4700::5efe:10.0.0.1", "2606:4700::200:5efe:10.0.0.1"},
	}
	for name, list := range denied {
		for _, s := range list {
			if err := p.Check(netip.MustParseAddr(s)); err == nil {
				t.Errorf("%s: %s allowed", name, s)
			}
		}
	}
}

func TestCheckNeedsFreshNetworks(t *testing.T) {
	public := netip.MustParseAddr("8.8.8.8")
	p := NewPolicy(nil, nil)
	if p.Check(public) == nil {
		t.Error("allowed before the networks are known")
	}
	p.SetNetworks(nil, true)
	if p.Check(public) != nil {
		t.Error("denied although the networks are known")
	}
	p.until = time.Now().Add(-time.Second)
	if p.Check(public) == nil {
		t.Error("allowed with an old list")
	}
	p.SetNetworks(nil, true)
	p.SetNetworks(nil, false)
	if p.Check(public) == nil {
		t.Error("allowed although Docker could not be read")
	}
}

func TestParseDeny(t *testing.T) {
	got, err := ParseDeny("51.81.184.226,2604:2dc0:203:e200::5 198.51.100.7/24,::ffff:1.2.3.4")
	want := prefixes("51.81.184.226/32", "2604:2dc0:203:e200::/64", "198.51.100.0/24", "1.2.3.4/32")
	if err != nil || len(got) != len(want) {
		t.Fatalf("%v %v", got, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%v, want %v", got[i], want[i])
		}
	}
	for _, bad := range []string{"example.com", "1.2.3.4/33", "1.2.3"} {
		if _, err := ParseDeny(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLoopback(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST.": true, "n7f3a.localhost": true, "a.b.localhost": true, "127.0.0.1": true, "127.9.9.9": true,
		"::1": true, "::ffff:127.0.0.1": true, "localhost.example.com": false, "xlocalhost": false, "0.0.0.0": false, "10.0.0.1": false, "": false,
	} {
		if loopback(host) != want {
			t.Errorf("%q: %v", host, !want)
		}
	}
}
