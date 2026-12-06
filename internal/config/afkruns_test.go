package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// WFL-015: a run's planning rows come back from the runs file as they were saved, none
// spent as none, apart from a run that kept none, which writes nothing for them as an
// earlier build did.
func TestAFKRunsKeepPlanningUsage(t *testing.T) {
	dir := t.TempDir()
	some := []DayUsage{{Day: "2026-12-06", ProviderID: "p", Model: "m", Input: 5, CacheWrite: 2, CacheWrite1h: 1, Calls: 1}, {Day: "2026-12-06", Unreported: 1}}
	if err := SaveAFKRuns(dir, AFKRuns{Runs: []AFKRun{{ID: "earlier"}, {ID: "none", PlanningUsage: []DayUsage{}}, {ID: "some", PlanningUsage: some}}}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadAFKRuns(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != 3 || got.Runs[0].PlanningUsage != nil || got.Runs[1].PlanningUsage == nil || len(got.Runs[1].PlanningUsage) != 0 || !reflect.DeepEqual(got.Runs[2].PlanningUsage, some) {
		t.Errorf("runs = %+v", got.Runs)
	}
	b, _ := os.ReadFile(filepath.Join(dir, AFKRunsFile))
	if strings.Count(string(b), `"planningUsage"`) != 2 {
		t.Errorf("the file: %s", b)
	}
}
