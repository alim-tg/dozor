package server

import (
	"errors"
	"testing"
)

func TestDNSVerdict(t *testing.T) {
	want := []string{"1.2.3.4"}
	timeout := errors.New("i/o timeout")
	good := func(src string, auth bool) dnsAnswer { return dnsAnswer{source: src, auth: auth, got: want} }
	cases := []struct {
		name    string
		answers []dnsAnswer
		failed  bool
		lines   int
	}{
		{"all good", []dnsAnswer{good("NS a", true), good("NS b", true), good("Google", false)}, false, 0},
		{"one resolver timeout", []dnsAnswer{good("NS a", true), good("NS b", true), {source: "Cloudflare", err: timeout}}, false, 1},
		{"one NS timeout", []dnsAnswer{good("NS a", true), {source: "NS b", auth: true, err: timeout}, good("Google", false)}, false, 1},
		{"all NS down", []dnsAnswer{{source: "NS a", auth: true, err: timeout}, {source: "NS b", auth: true, err: timeout}, good("Google", false)}, true, 2},
		{"wrong answer", []dnsAnswer{good("NS a", true), {source: "Google", got: []string{"9.9.9.9"}}}, true, 1},
		{"nxdomain", []dnsAnswer{good("NS a", true), {source: "Google", err: rcodeError("NXDOMAIN")}}, true, 1},
	}
	for _, c := range cases {
		failed, lines := dnsVerdict(c.answers, true, want)
		if failed != c.failed || len(lines) != c.lines {
			t.Errorf("%s: failed=%v lines=%v", c.name, failed, lines)
		}
	}
	if failed, _ := dnsVerdict([]dnsAnswer{{source: "Google", got: []string{"9.9.9.9"}}}, false, nil); failed {
		t.Error("non-strict record must accept any answer")
	}
}
