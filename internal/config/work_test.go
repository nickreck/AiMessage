package config

import "testing"

func TestWorkSettingsDefaultsAndSet(t *testing.T) {
	c := Default()
	if c.WorkAutonomy != 3 || c.WorkManagerModel != "" || c.WorkWorkerEffort != "" {
		t.Fatalf("%+v", c)
	}
	for key, value := range map[string]string{
		"work_autonomy": "5", "work_manager_model": "sonnet", "work_worker_model": "haiku",
		"work_manager_effort": "high", "work_worker_effort": "low",
	} {
		if err := SetKey(&c, key, value); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if c.WorkAutonomy != 5 || c.WorkManagerModel != "sonnet" || c.WorkWorkerModel != "haiku" || c.WorkManagerEffort != "high" || c.WorkWorkerEffort != "low" {
		t.Fatalf("%+v", c)
	}
}

func TestWorkSettingsValidation(t *testing.T) {
	for _, kv := range [][2]string{{"work_autonomy", "-1"}, {"work_autonomy", "6"}, {"work_manager_effort", "ludicrous"}, {"work_worker_effort", "5"}} {
		key, value := kv[0], kv[1]
		c := Default()
		if err := SetKey(&c, key, value); err == nil {
			t.Errorf("%s=%s should be refused", key, value)
		}
		if c.WorkAutonomy != 3 {
			t.Errorf("a refused value must not change the config")
		}
	}
}
