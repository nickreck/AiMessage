package config

import "testing"

func TestTimesheetCategoriesSetAndClear(t *testing.T) {
	c := Default()
	if err := SetKey(&c, "timesheet_categories.api", "Pricing (1006802)"); err != nil {
		t.Fatal(err)
	}
	if c.TimesheetCategories["api"] != "Pricing (1006802)" {
		t.Fatalf("%v", c.TimesheetCategories)
	}
	if err := SetKey(&c, "timesheet_categories.api", ""); err != nil || len(c.TimesheetCategories) != 0 {
		t.Fatalf("clear: %v %v", err, c.TimesheetCategories)
	}
}
