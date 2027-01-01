package pipeline

// MaxSweepRunners limits the additional work per request independently of
// the maximum runner count for a single simulation.
const MaxSweepRunners = 20

// CapacityPoint contains only aggregate results; job schedules are returned
// separately for the selected baseline and optional comparison.
type CapacityPoint struct {
	RunnerLimit   int     `json:"runnerLimit"`
	LowerBoundMS  int64   `json:"lowerBoundMs"`
	MakespanMS    int64   `json:"makespanMs"`
	FinishDeltaMS int64   `json:"finishDeltaMs"`
	Utilization   float64 `json:"utilization"`
}

// CapacitySweep describes simulated results, not the optimal schedule or a
// cost recommendation. Ties in the fastest observed finish use fewer runners.
type CapacitySweep struct {
	Points                       []CapacityPoint `json:"points"`
	FastestRunnerLimit           int             `json:"fastestRunnerLimit"`
	FirstCriticalPathRunnerLimit *int            `json:"firstCriticalPathRunnerLimit"`
}

func sweepCapacity(g graph, remaining map[string]int64, base Result, maxRunners int) *CapacitySweep {
	out := &CapacitySweep{Points: make([]CapacityPoint, 0, maxRunners)}
	var bestFinish int64
	// Evaluate every requested count, even after seeing a faster or equal
	// finish. This heuristic does not promise monotonic makespans.
	for count := 1; count <= maxRunners; count++ {
		var finish int64
		switch {
		case count == base.RunnerLimit:
			finish = base.MakespanMS
		case base.Comparison != nil && count == base.Comparison.RunnerLimit:
			finish = base.Comparison.MakespanMS
		default:
			_, finish = schedule(g, remaining, count)
		}
		out.Points = append(out.Points, CapacityPoint{
			RunnerLimit: count, LowerBoundMS: lowerBound(base.TotalWorkMS, base.CriticalPathMS, count),
			MakespanMS: finish, FinishDeltaMS: finish - base.MakespanMS,
			Utilization: utilization(base.TotalWorkMS, finish, count),
		})
		if out.FastestRunnerLimit == 0 || finish < bestFinish {
			bestFinish = finish
			out.FastestRunnerLimit = count
		}
		if finish == base.CriticalPathMS && out.FirstCriticalPathRunnerLimit == nil {
			first := count
			out.FirstCriticalPathRunnerLimit = &first
		}
	}
	return out
}
