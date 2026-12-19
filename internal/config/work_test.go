package config

import "testing"

func TestWorkSettingsDefaultsAndSet(t *testing.T) {
	c := Default()
	if c.WorkAutonomy != 5 || c.WorkManagerModel != "" || c.WorkWorkerEffort != "" {
		t.Fatalf("%+v", c)
	}
	for key, value := range map[string]string{
		"work_autonomy": "9", "work_manager_model": "sonnet", "work_worker_model": "haiku",
		"work_manager_effort": "high", "work_worker_effort": "low",
	} {
		if err := SetKey(&c, key, value); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if c.WorkAutonomy != 9 || c.WorkManagerModel != "sonnet" || c.WorkWorkerModel != "haiku" || c.WorkManagerEffort != "high" || c.WorkWorkerEffort != "low" {
		t.Fatalf("%+v", c)
	}
}

func TestWorkSettingsValidation(t *testing.T) {
	for _, kv := range [][2]string{{"work_autonomy", "-1"}, {"work_autonomy", "10"}, {"work_manager_effort", "ludicrous"}, {"work_worker_effort", "5"}} {
		key, value := kv[0], kv[1]
		c := Default()
		if err := SetKey(&c, key, value); err == nil {
			t.Errorf("%s=%s should be refused", key, value)
		}
		if c.WorkAutonomy != 5 {
			t.Errorf("a refused value must not change the config")
		}
	}
}

func TestUpgradeConvertsTheOldAutonomyScaleOnce(t *testing.T) {
	for old, want := range map[int]int{0: 0, 1: 1, 2: 3, 3: 5, 4: 7, 5: 9} {
		c := Default()
		c.Version, c.WorkAutonomy = 1, old
		c.Upgrade()
		if c.WorkAutonomy != want || c.Version != ConfigVersion {
			t.Errorf("v1 autonomy %d became %d (version %d), want %d", old, c.WorkAutonomy, c.Version, want)
		}
		c.Upgrade() // a second pass must not convert again
		if c.WorkAutonomy != want {
			t.Errorf("autonomy %d converted twice: %d", old, c.WorkAutonomy)
		}
	}
	c := Default()
	if c.Version != ConfigVersion || c.WorkAutonomy != 5 {
		t.Fatalf("a fresh config is current: %+v", c)
	}
	c.WorkAutonomy = 4
	c.Upgrade()
	if c.WorkAutonomy != 4 {
		t.Fatal("a current config is untouched")
	}
	c.Version, c.WorkAutonomy = 1, 7 // out of the old range: left for Validate to judge
	c.Upgrade()
	if c.WorkAutonomy != 7 {
		t.Fatalf("%d", c.WorkAutonomy)
	}
}
