package review

import "testing"

func TestParse(t *testing.T) {
	r, err := Parse([]byte(`{"recommendation":"READY FOR /prepare-pr","findings":[{"severity":"NIT"},{"severity":"IMPORTANT"}],
	 "behavioralSweep":{"silentDropRisk":"none"},"tests":{"result":"pass"}}`), "review-bot", "abc")
	if err != nil || !r.Ready || r.Blockers != 0 || r.Important != 1 || r.TestsResult != "pass" || r.SHA != "abc" || r.Author != "review-bot" {
		t.Fatalf("%+v %v", r, err)
	}
	r, _ = Parse([]byte(`{"recommendation":"NEEDS WORK","findings":[{"severity":"BLOCKER"}],"behavioralSweep":{"silentDropRisk":"present"}}`), "x", "")
	if r.Ready || r.Blockers != 1 || r.SilentDropRisk != "present" {
		t.Fatalf("%+v", r)
	}
	if _, err := Parse([]byte(`{"foo":1}`), "x", ""); err == nil {
		t.Error("want an error without a recommendation")
	}
}
