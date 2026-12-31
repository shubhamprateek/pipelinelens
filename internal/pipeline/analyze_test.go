package pipeline

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

func TestDiamond(t *testing.T) {
	jobs := []Job{{ID: "start", DurationMS: 2}, {ID: "slow", DurationMS: 8, DependsOn: []string{"start"}}, {ID: "fast", DurationMS: 4, DependsOn: []string{"start"}}, {ID: "finish", DurationMS: 3, DependsOn: []string{"slow", "fast"}}}
	for _, tc := range []struct {
		runners int
		finish  int64
	}{{1, 17}, {2, 13}, {100, 13}} {
		got, err := Analyze(Request{Jobs: jobs, RunnerLimit: tc.runners})
		if err != nil {
			t.Fatal(err)
		}
		if got.CriticalPathMS != 13 || got.TotalWorkMS != 17 || got.MakespanMS != tc.finish || !reflect.DeepEqual(got.CriticalPath, []string{"start", "slow", "finish"}) {
			t.Fatalf("unexpected result: %+v", got)
		}
		verifySchedule(t, jobs, got)
	}
}
func TestValidation(t *testing.T) {
	valid := Job{ID: "a", DurationMS: 1}
	for _, tc := range []struct {
		name string
		req  Request
	}{
		{"empty", Request{RunnerLimit: 1}},
		{"runner", Request{Jobs: []Job{valid}, RunnerLimit: 0}},
		{"bad id", Request{Jobs: []Job{{ID: "<a>", DurationMS: 1}}, RunnerLimit: 1}},
		{"bad duration", Request{Jobs: []Job{{ID: "a", DurationMS: 0}}, RunnerLimit: 1}},
		{"duration cap", Request{Jobs: []Job{{ID: "a", DurationMS: MaxDurationMS + 1}}, RunnerLimit: 1}},
		{"duplicates", Request{Jobs: []Job{valid, valid}, RunnerLimit: 1}},
		{"unknown", Request{Jobs: []Job{valid, {ID: "b", DurationMS: 1, DependsOn: []string{"c"}}}, RunnerLimit: 1}},
		{"cycle", Request{Jobs: []Job{{ID: "a", DurationMS: 1, DependsOn: []string{"b"}}, {ID: "b", DurationMS: 1, DependsOn: []string{"a"}}}, RunnerLimit: 1}},
		{"repeated edge", Request{Jobs: []Job{valid, {ID: "b", DurationMS: 1, DependsOn: []string{"a", "a"}}, {ID: "c", DurationMS: 1}}, RunnerLimit: 1}},
		{"self", Request{Jobs: []Job{{ID: "a", DurationMS: 1, DependsOn: []string{"a"}}, {ID: "b", DurationMS: 1}}, RunnerLimit: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Analyze(tc.req); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestRandomGraphs(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for trial := 0; trial < 200; trial++ {
		n := rng.Intn(50) + 1
		jobs := make([]Job, n)
		// Independently compute critical path by a forward DP over generated order.
		ends := make([]int64, n)
		var critical, work int64
		for i := range jobs {
			jobs[i] = Job{ID: fmt.Sprintf("j%03d", i), DurationMS: int64(rng.Intn(100) + 1)}
			var prev int64
			for j := 0; j < i; j++ {
				if rng.Intn(5) == 0 {
					jobs[i].DependsOn = append(jobs[i].DependsOn, jobs[j].ID)
					if ends[j] > prev {
						prev = ends[j]
					}
				}
			}
			ends[i] = prev + jobs[i].DurationMS
			work += jobs[i].DurationMS
			if ends[i] > critical {
				critical = ends[i]
			}
		}
		for _, r := range []int{1, 2, 5, n} {
			req := Request{Jobs: jobs, RunnerLimit: r}
			got, err := Analyze(req)
			if err != nil {
				t.Fatal(err)
			}
			if got.CriticalPathMS != critical || got.TotalWorkMS != work || got.MakespanMS < got.LowerBoundMS {
				t.Fatalf("wrong bound %+v", got)
			}
			if r == 1 && got.MakespanMS != work || r == n && got.MakespanMS != critical {
				t.Fatalf("wrong special-case finish %+v", got)
			}
			verifySchedule(t, jobs, got)
			// A comparison must match an independent simulation of the same DAG.
			candidateLimit := rng.Intn(MaxRunners) + 1
			candidate, err := Analyze(Request{Jobs: jobs, RunnerLimit: candidateLimit})
			if err != nil {
				t.Fatal(err)
			}
			compared, err := Analyze(Request{Jobs: jobs, RunnerLimit: r, ComparisonRunnerLimit: &candidateLimit})
			if err != nil {
				t.Fatal(err)
			}
			c := compared.Comparison
			if c == nil || c.MakespanMS != candidate.MakespanMS || c.LowerBoundMS != candidate.LowerBoundMS ||
				c.FinishDeltaMS != candidate.MakespanMS-got.MakespanMS || !reflect.DeepEqual(c.Slots, candidate.Slots) ||
				c.Utilization <= 0 || c.Utilization > 1 || c.BaselineUtilization <= 0 || c.BaselineUtilization > 1 {
				t.Fatalf("comparison mismatch: %+v", c)
			}
			verifySchedule(t, jobs, candidate)
			compared.Comparison = nil
			if !reflect.DeepEqual(compared, got) {
				t.Fatal("comparison changed baseline")
			}
			shuffled := append([]Job(nil), jobs...)
			rng.Shuffle(n, func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			other, err := Analyze(Request{Jobs: shuffled, RunnerLimit: r})
			if err != nil || !reflect.DeepEqual(got, other) {
				t.Fatalf("nondeterministic: %v", err)
			}
		}
	}
}

func verifySchedule(t *testing.T, jobs []Job, r Result) {
	t.Helper()
	if len(r.Slots) != len(jobs) {
		t.Fatal("missing slots")
	}
	slots := map[string]Slot{}
	runnerEnd := map[int]int64{}
	for _, s := range r.Slots {
		if _, exists := slots[s.ID]; exists {
			t.Fatal("duplicate slot")
		}
		slots[s.ID] = s
		if s.Runner < 1 || s.Runner > r.RunnerLimit || s.StartMS < runnerEnd[s.Runner] || s.EndMS <= s.StartMS || s.EndMS > r.MakespanMS {
			t.Fatalf("invalid runner slot %+v", s)
		}
		runnerEnd[s.Runner] = s.EndMS
	}
	for _, job := range jobs {
		s, ok := slots[job.ID]
		if !ok || s.EndMS-s.StartMS != job.DurationMS {
			t.Fatalf("job mismatch: %+v", job)
		}
		for _, dep := range job.DependsOn {
			if slots[dep].EndMS > s.StartMS {
				t.Fatalf("dependency overlap: %s -> %s", dep, job.ID)
			}
		}
	}
}

func TestSimultaneousCompletions(t *testing.T) {
	jobs := []Job{{ID: "a", DurationMS: 2}, {ID: "b", DurationMS: 2}, {ID: "c", DurationMS: 10, DependsOn: []string{"a", "b"}}, {ID: "d", DurationMS: 1, DependsOn: []string{"a"}}}
	r, err := Analyze(Request{Jobs: jobs, RunnerLimit: 2})
	if err != nil {
		t.Fatal(err)
	}
	verifySchedule(t, jobs, r)
	if r.Slots[2].ID != "c" || r.Slots[2].StartMS != 2 || r.MakespanMS != 12 {
		t.Fatalf("wrong event ordering %+v", r)
	}
}

func TestMaximumWork(t *testing.T) {
	jobs := make([]Job, MaxJobs)
	for i := range jobs {
		jobs[i] = Job{ID: fmt.Sprintf("j%d", i), DurationMS: MaxDurationMS}
	}
	got, err := Analyze(Request{Jobs: jobs, RunnerLimit: 1})
	if err != nil || got.TotalWorkMS != int64(MaxJobs)*MaxDurationMS || got.MakespanMS != got.TotalWorkMS {
		t.Fatalf("bad large workload: %v", err)
	}
}

func TestCapacityComparison(t *testing.T) {
	jobs := []Job{
		{ID: "start", DurationMS: 2},
		{ID: "slow", DurationMS: 8, DependsOn: []string{"start"}},
		{ID: "fast", DurationMS: 4, DependsOn: []string{"start"}},
		{ID: "finish", DurationMS: 3, DependsOn: []string{"slow", "fast"}},
	}
	for _, tc := range []struct {
		baseline, candidate int
		delta               int64
	}{
		{1, 2, -4}, {2, 1, 4}, {2, 2, 0}, {2, 100, 0},
	} {
		t.Run(fmt.Sprintf("%d-to-%d", tc.baseline, tc.candidate), func(t *testing.T) {
			got, err := Analyze(Request{Jobs: jobs, RunnerLimit: tc.baseline, ComparisonRunnerLimit: &tc.candidate})
			if err != nil {
				t.Fatal(err)
			}
			base, err := Analyze(Request{Jobs: jobs, RunnerLimit: tc.baseline})
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := Analyze(Request{Jobs: jobs, RunnerLimit: tc.candidate})
			if err != nil {
				t.Fatal(err)
			}
			c := got.Comparison
			if c == nil || c.RunnerLimit != tc.candidate || c.FinishDeltaMS != tc.delta ||
				c.MakespanMS != candidate.MakespanMS || c.LowerBoundMS != candidate.LowerBoundMS ||
				!reflect.DeepEqual(c.Slots, candidate.Slots) ||
				c.BaselineUtilization != float64(17)/float64(base.MakespanMS*int64(tc.baseline)) ||
				c.Utilization != float64(17)/float64(candidate.MakespanMS*int64(tc.candidate)) {
				t.Fatalf("incorrect comparison: %+v", c)
			}
			got.Comparison = nil
			if !reflect.DeepEqual(got, base) {
				t.Fatal("comparison changed original baseline")
			}
			verifySchedule(t, jobs, candidate)
		})
	}
	for _, n := range []int{-1, 0, MaxRunners + 1} {
		if _, err := Analyze(Request{Jobs: jobs, RunnerLimit: 2, ComparisonRunnerLimit: &n}); err == nil {
			t.Fatalf("accepted invalid candidate %d", n)
		}
	}
}
