package sshhost

import (
	"testing"
)

func TestValidateAndCompareDestinations(t *testing.T) {
	for _, h := range []Host{
		{Host: "lab-dev"}, {Host: "example.invalid.", Port: 65535, User: "dev.test"},
		{Host: "192.0.2.5"}, {Host: "2001:db8::4", IdentityFile: "~/test key"},
	} {
		if err := h.Validate(); err != nil {
			t.Errorf("%+v: %v", h, err)
		}
	}
	for _, h := range []Host{
		{}, {Host: "-X"}, {Host: "u@host"}, {Host: "example.invalid:2222"}, {Host: "[::1]"},
		{Host: "fe80::1%en0"}, {Host: "host", User: "-l"}, {Host: "host", User: "two words"},
		{Host: "host", Port: -1}, {Host: "host", Port: 65536},
		{Host: "host", IdentityFile: "local"}, {Host: "host", IdentityFile: "~/../key"},
		{Host: "host", IdentityFile: "/key\nanother"},
	} {
		if err := h.Validate(); err == nil {
			t.Errorf("accepted %+v", h)
		}
	}
	first := Host{Host: "BUILD.Invalid.", User: "dev", IdentityFile: "~/unused"}
	same := Host{Host: "build.invalid", User: "dev", Port: 22}
	if first.Endpoint() != same.Endpoint() || first.Host != "BUILD.Invalid." || first.Port != 0 {
		t.Fatal("comparison should preserve the original SSH arguments")
	}
	other := same
	other.User = "other"
	if first.Endpoint() == other.Endpoint() {
		t.Fatal("accounts differ")
	}
	other = same
	other.Port = 2222
	if first.Endpoint() == other.Endpoint() {
		t.Fatal("ports differ")
	}
	v6 := Host{Host: "2001:db8:0:0:0:0:0:7"}
	if v6.Endpoint().Host != "2001:db8::7" {
		t.Fatal("IPv6 spelling")
	}
}
