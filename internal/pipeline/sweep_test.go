package pipeline

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

func TestCapacitySweep(t *testing.T) {
	jobs := []Job{{ID: "start", DurationMS: 2}, {ID: "slow", DurationMS: 8, DependsOn: []string{"start"}}, {ID: "fast", DurationMS: 4, DependsOn: []string{"start"}}, {ID: "finish", DurationMS: 3, DependsOn: []string{"slow", "fast"}}}
	maximum, candidate := 4, 2
	req := Request{Jobs: jobs, RunnerLimit: 100, ComparisonRunnerLimit: &candidate, SweepMaxRunners: &maximum}
	got, err := Analyze(req)
	if err != nil {
		t.Fatal(err)
	}
	sweep := got.CapacitySweep
	if sweep == nil || len(sweep.Points) != 4 || sweep.FastestRunnerLimit != 2 || sweep.FirstCriticalPathRunnerLimit == nil || *sweep.FirstCriticalPathRunnerLimit != 2 {
		t.Fatalf("bad summary: %+v", sweep)
	}
	for i, p := range sweep.Points {
		independent, err := Analyze(Request{Jobs: jobs, RunnerLimit: i + 1})
		if err != nil {
			t.Fatal(err)
		}
		want := CapacityPoint{RunnerLimit: i + 1, LowerBoundMS: independent.LowerBoundMS, MakespanMS: independent.MakespanMS, FinishDeltaMS: independent.MakespanMS - got.MakespanMS, Utilization: utilization(got.TotalWorkMS, independent.MakespanMS, i+1)}
		if p != want {
			t.Fatalf("point: got %+v want %+v", p, want)
		}
	}
	got.CapacitySweep = nil
	req.SweepMaxRunners = nil
	base, err := Analyze(req)
	if err != nil || !reflect.DeepEqual(got, base) {
		t.Fatal("sweep changed baseline or comparison", err)
	}
	maximum = 1
	req.SweepMaxRunners = &maximum
	got, err = Analyze(req)
	if err != nil || got.CapacitySweep.FastestRunnerLimit != 1 || got.CapacitySweep.FirstCriticalPathRunnerLimit != nil {
		t.Fatal("fabricated critical path achievement", err)
	}
}

func TestSweepMatchesIndependentSchedules(t *testing.T) {
	rng := rand.New(rand.NewSource(192))
	for trial := 0; trial < 30; trial++ {
		n := rng.Intn(30) + 1
		jobs := make([]Job, n)
		for i := range jobs {
			jobs[i] = Job{ID: fmt.Sprintf("j%03d", i), DurationMS: int64(rng.Intn(100) + 1)}
			for j := 0; j < i; j++ {
				if rng.Intn(5) == 0 {
					jobs[i].DependsOn = append(jobs[i].DependsOn, jobs[j].ID)
				}
			}
		}
		baseline, candidate, maxim := rng.Intn(MaxRunners)+1, rng.Intn(MaxRunners)+1, MaxSweepRunners
		got, err := Analyze(Request{Jobs: jobs, RunnerLimit: baseline, ComparisonRunnerLimit: &candidate, SweepMaxRunners: &maxim})
		if err != nil {
			t.Fatal(err)
		}
		var fastest, first int
		var best int64
		for i, p := range got.CapacitySweep.Points {
			count := i + 1
			r, err := Analyze(Request{Jobs: jobs, RunnerLimit: count})
			if err != nil {
				t.Fatal(err)
			}
			verifySchedule(t, jobs, r)
			if p.RunnerLimit != count || p.MakespanMS != r.MakespanMS || p.LowerBoundMS != r.LowerBoundMS || p.FinishDeltaMS != r.MakespanMS-got.MakespanMS || p.Utilization != float64(r.TotalWorkMS)/float64(r.MakespanMS*int64(count)) {
				t.Fatalf("point mismatch %+v", p)
			}
			if fastest == 0 || r.MakespanMS < best {
				fastest, best = count, r.MakespanMS
			}
			if first == 0 && r.MakespanMS == r.CriticalPathMS {
				first = count
			}
		}
		sweep := got.CapacitySweep
		if sweep.FastestRunnerLimit != fastest || (first == 0 && sweep.FirstCriticalPathRunnerLimit != nil) || (first != 0 && (sweep.FirstCriticalPathRunnerLimit == nil || *sweep.FirstCriticalPathRunnerLimit != first)) {
			t.Fatal("wrong summary")
		}
	}
}

func TestSweepBoundedMaximumGraph(t *testing.T) {
	jobs := make([]Job, MaxJobs)
	for i := range jobs {
		jobs[i] = Job{ID: fmt.Sprintf("j%03d", i), DurationMS: MaxDurationMS}
		// All jobs form a dense DAG: every count ties at the critical path.
		for j := 0; j < i; j++ {
			jobs[i].DependsOn = append(jobs[i].DependsOn, jobs[j].ID)
		}
	}
	maximum := MaxSweepRunners
	got, err := Analyze(Request{Jobs: jobs, RunnerLimit: 1, SweepMaxRunners: &maximum})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.CapacitySweep.Points) != MaxSweepRunners || got.CapacitySweep.FastestRunnerLimit != 1 || got.CapacitySweep.FirstCriticalPathRunnerLimit == nil || *got.CapacitySweep.FirstCriticalPathRunnerLimit != 1 {
		t.Fatal("wrong dense graph result")
	}
	for _, p := range got.CapacitySweep.Points {
		if p.MakespanMS != int64(MaxJobs)*MaxDurationMS || p.FinishDeltaMS != 0 || p.Utilization != 1/float64(p.RunnerLimit) {
			t.Fatal(p)
		}
	}
	for _, bad := range []int{-1, 0, MaxSweepRunners + 1, int(^uint(0) >> 1)} {
		if _, err := Analyze(Request{Jobs: jobs[:1], RunnerLimit: 1, SweepMaxRunners: &bad}); err == nil {
			t.Fatalf("accepted sweep %d", bad)
		}
	}
}
