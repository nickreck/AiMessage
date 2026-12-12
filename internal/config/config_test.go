package config

import "testing"

func TestSetKey(t *testing.T) {
	c := Default()
	if err := SetKey(&c, "model", `"opus"`); err != nil {
		t.Fatal(err)
	}
	if c.Model != "opus" {
		t.Fatalf("model %q", c.Model)
	}
	if err := SetKey(&c, "tools", "claude, grok"); err != nil {
		t.Fatal(err)
	}
	if len(c.Tools) != 2 {
		t.Fatalf("tools %#v", c.Tools)
	}
	if err := SetKey(&c, "tool", `"nope"`); err == nil {
		t.Fatal("expected validation error")
	}
	if _, err := GetKey(c, "missing"); err == nil {
		t.Fatal("expected missing key")
	}
}

func TestSetKeyDeletesMapEntries(t *testing.T) {
	c := Default()
	for _, kv := range [][2]string{{"monthly_budget.claude", "50"}, {"monthly_budget.grok", "20"}, {"monthly_token_budget.claude", "1000"}} {
		if err := SetKey(&c, kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	if c.MonthlyBudget["claude"] != 50 || c.MonthlyTokenBudget["claude"] != 1000 {
		t.Fatalf("%+v %+v", c.MonthlyBudget, c.MonthlyTokenBudget)
	}
	for _, v := range []string{"", "null"} {
		c2 := c
		c2.MonthlyBudget = map[string]float64{"claude": 50, "grok": 20}
		if err := SetKey(&c2, "monthly_budget.claude", v); err != nil {
			t.Fatal(err)
		}
		if _, ok := c2.MonthlyBudget["claude"]; ok || c2.MonthlyBudget["grok"] != 20 {
			t.Fatalf("value %q did not clear claude: %+v", v, c2.MonthlyBudget)
		}
	}
	if err := SetKey(&c, "monthly_token_budget.claude", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.MonthlyTokenBudget["claude"]; ok {
		t.Fatalf("%+v", c.MonthlyTokenBudget)
	}
}
