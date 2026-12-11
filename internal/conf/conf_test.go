package conf

import "testing"

func TestExampleConfig(t *testing.T) {
	c, err := Load("../../deploy/dozor.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.SpecsFor("fra")) != len(c.Checks) || len(c.SpecsFor("db")) != 0 || len(c.SpecsFor("nyc")) != len(c.Checks)-1 {
		t.Fatalf("probe assignment wrong: fra=%d nyc=%d db=%d", len(c.SpecsFor("fra")), len(c.SpecsFor("nyc")), len(c.SpecsFor("db")))
	}
	var aaaa, consistency int
	for _, d := range c.DNS {
		if d.Type == "AAAA" && d.Expect != nil && len(d.Expect) == 0 {
			aaaa++
		}
		if d.Expect == nil {
			consistency++
		}
	}
	if aaaa != 1 || consistency != 1 {
		t.Fatalf("dns expectations: aaaa=%d consistency=%d", aaaa, consistency)
	}
	if c.Check("shop-www").Location == "" || c.IsCritical(c.Check("shop-www")) || !c.IsCritical(c.Check("shop")) {
		t.Fatalf("check flags wrong")
	}
	if c.Check("postgres").Kind != "tcp" {
		t.Fatalf("tcp check not parsed")
	}
}
