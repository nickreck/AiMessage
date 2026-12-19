package config

import "testing"

func TestAudience(t *testing.T) {
	if got := Default().AudienceOrDefault(); got != AudienceEngineer {
		t.Fatalf("default audience %q", got)
	}
	for _, ok := range []string{"", AudienceEngineer, AudienceDomainExpert} {
		c := Default()
		c.Audience = ok
		if err := Validate(&c); err != nil {
			t.Errorf("audience %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"manager", "Engineer", "domain expert"} {
		c := Default()
		c.Audience = bad
		if err := Validate(&c); err == nil {
			t.Errorf("audience %q accepted", bad)
		}
	}
	c := Default()
	if err := SetKey(&c, "audience", "domain_expert"); err != nil || c.AudienceOrDefault() != AudienceDomainExpert {
		t.Fatalf("SetKey audience: %v %q", err, c.Audience)
	}
	if err := SetKey(&c, "audience", "boss"); err == nil || c.Audience != AudienceDomainExpert {
		t.Fatalf("SetKey bad audience: %v %q", err, c.Audience)
	}
}
