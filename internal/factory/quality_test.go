package factory

import (
	"reflect"
	"testing"
)

func qualityIDs(items []ReviewItem) map[string]ReviewItem {
	out := map[string]ReviewItem{}
	for _, it := range items {
		out[it.ID] = it
	}
	return out
}

func TestQualityBarAtTheMiddleChangesNothing(t *testing.T) {
	for _, items := range [][]ReviewItem{ShippedReviewItems(), IntegrationReviewItems()} {
		if got := ApplyQualityBar(items, 3, 3); !reflect.DeepEqual(got, items) {
			t.Fatalf("Q3/T3 changed the items:\n%+v\n%+v", got, items)
		}
	}
}

func TestQualityBarLevels(t *testing.T) {
	q1 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 1, 3))
	if _, ok := q1["no_unrelated_changes"]; ok {
		t.Error("Q1 drops no_unrelated_changes")
	}
	if _, ok := q1["error_handling"]; ok {
		t.Error("Q1 drops error_handling")
	}
	if len(q1) != len(ShippedReviewItems())-2 {
		t.Errorf("Q1 drops only those two: %v", q1)
	}
	q2 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 2, 3))
	if q2["no_unrelated_changes"].Required || q2["error_handling"].Required {
		t.Error("Q2 keeps them optional")
	}
	q4 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 4, 3))
	if !q4["no_unrelated_changes"].Required || !q4["error_handling"].Required {
		t.Error("Q4 makes them required")
	}
	if _, ok := q4[ItemCodeQuality]; ok {
		t.Error("Q4 does not add code_quality")
	}
	q5 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 5, 3))
	if !q5["no_unrelated_changes"].Required || !q5["error_handling"].Required || !q5[ItemCodeQuality].Required {
		t.Errorf("Q5: %v", q5)
	}

	t1 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 3, 1))
	if _, ok := t1["tests_cover_change"]; ok {
		t.Error("T1 drops tests_cover_change")
	}
	if !t1["tests_pass"].Required {
		t.Error("T1 keeps tests_pass")
	}
	if t2 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 3, 2)); t2["tests_cover_change"].Required {
		t.Error("T2 makes tests_cover_change optional")
	}
	t4 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 3, 4))
	if !t4[ItemTestsEdgeCases].Required || t4[ItemTestsRegress].ID != "" {
		t.Errorf("T4: %v", t4)
	}
	t5 := qualityIDs(ApplyQualityBar(ShippedReviewItems(), 3, 5))
	if !t5[ItemTestsEdgeCases].Required || !t5[ItemTestsRegress].Required || !t5["tests_cover_change"].Required {
		t.Errorf("T5: %v", t5)
	}
	// Applying twice does not add an item twice.
	twice := ApplyQualityBar(ApplyQualityBar(ShippedReviewItems(), 5, 5), 5, 5)
	if len(twice) != len(ShippedReviewItems())+3 {
		t.Errorf("twice: %d items", len(twice))
	}
}

// A custom rubric's own items are never dropped or changed, at any level.
func TestQualityBarNeverDropsCustomItems(t *testing.T) {
	custom := []ReviewItem{{ID: "docs_updated", Question: "Docs are updated", Required: true}, {ID: "style", Question: "House style"}}
	for q := 1; q <= 5; q++ {
		for tl := 1; tl <= 5; tl++ {
			got := qualityIDs(ApplyQualityBar(custom, q, tl))
			if got["docs_updated"] != custom[0] || got["style"] != custom[1] {
				t.Fatalf("Q%d T%d changed a custom item: %v", q, tl, got)
			}
		}
	}
}
