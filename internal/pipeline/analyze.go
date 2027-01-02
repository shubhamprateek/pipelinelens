// Package pipeline simulates dependency-constrained jobs on identical runners.
package pipeline

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
)

const (
	MaxJobs       = 500
	MaxRunners    = 100
	MaxDurationMS = 86_400_000
)

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type Job struct {
	ID         string   `json:"id"`
	DependsOn  []string `json:"dependsOn"`
	DurationMS int64    `json:"durationMs"`
}
type Request struct {
	Jobs                  []Job `json:"jobs"`
	RunnerLimit           int   `json:"runnerLimit"`
	ComparisonRunnerLimit *int  `json:"comparisonRunnerLimit,omitempty"`
	SweepMaxRunners       *int  `json:"sweepMaxRunners,omitempty"`
}
type Slot struct {
	ID      string `json:"id"`
	Runner  int    `json:"runner"`
	StartMS int64  `json:"startMs"`
	EndMS   int64  `json:"endMs"`
}
type Result struct {
	CriticalPath   []string            `json:"criticalPath"`
	CriticalPathMS int64               `json:"criticalPathMs"`
	TotalWorkMS    int64               `json:"totalWorkMs"`
	LowerBoundMS   int64               `json:"lowerBoundMs"`
	MakespanMS     int64               `json:"makespanMs"`
	RunnerLimit    int                 `json:"runnerLimit"`
	Slots          []Slot              `json:"slots"`
	Comparison     *CapacityComparison `json:"comparison,omitempty"`
	CapacitySweep  *CapacitySweep      `json:"capacitySweep,omitempty"`
}

// CapacityComparison evaluates a second runner limit on exactly the same graph.
// FinishDeltaMS is candidate minus baseline; negative means faster.
type CapacityComparison struct {
	RunnerLimit         int     `json:"runnerLimit"`
	LowerBoundMS        int64   `json:"lowerBoundMs"`
	MakespanMS          int64   `json:"makespanMs"`
	FinishDeltaMS       int64   `json:"finishDeltaMs"`
	BaselineUtilization float64 `json:"baselineUtilization"`
	Utilization         float64 `json:"utilization"`
	Slots               []Slot  `json:"slots"`
}
type graph struct {
	jobs     map[string]Job
	children map[string][]string
	degree   map[string]int
	order    []string
}

// Analyze validates the input graph, computes the unlimited-runner critical
// path, then uses a deterministic longest-remaining-path scheduling heuristic.
// The finite-runner schedule is feasible, not necessarily globally optimal.
func Analyze(req Request) (Result, error) {
	return AnalyzeContext(context.Background(), req)
}

// AnalyzeContext stops at bounded graph and scheduling checkpoints when the
// caller abandons the request. A canceled run never returns a partial report.
func AnalyzeContext(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if req.ComparisonRunnerLimit != nil && (*req.ComparisonRunnerLimit < 1 || *req.ComparisonRunnerLimit > MaxRunners) {
		return Result{}, fmt.Errorf("comparisonRunnerLimit must be 1–%d", MaxRunners)
	}
	if req.SweepMaxRunners != nil && (*req.SweepMaxRunners < 1 || *req.SweepMaxRunners > MaxSweepRunners) {
		return Result{}, fmt.Errorf("sweepMaxRunners must be 1–%d", MaxSweepRunners)
	}
	g, err := buildGraph(ctx, req)
	if err != nil {
		return Result{}, err
	}
	remaining := make(map[string]int64, len(g.jobs))
	pathNext := make(map[string]string, len(g.jobs))
	var work int64
	for i := len(g.order) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		id := g.order[i]
		var longest int64
		for _, child := range g.children[id] {
			if remaining[child] > longest {
				longest, pathNext[id] = remaining[child], child
			}
		}
		remaining[id] = g.jobs[id].DurationMS + longest
		work += g.jobs[id].DurationMS
	}
	var start string
	var critical int64
	for _, id := range g.order {
		if remaining[id] > critical || (remaining[id] == critical && id < start) {
			start, critical = id, remaining[id]
		}
	}
	path := make([]string, 0)
	for id := start; id != ""; id = pathNext[id] {
		path = append(path, id)
	}
	slots, makespan, err := schedule(ctx, g, remaining, req.RunnerLimit)
	if err != nil {
		return Result{}, err
	}
	result := Result{
		CriticalPath: path, CriticalPathMS: critical, TotalWorkMS: work,
		LowerBoundMS: lowerBound(work, critical, req.RunnerLimit), MakespanMS: makespan,
		RunnerLimit: req.RunnerLimit, Slots: slots,
	}
	if req.ComparisonRunnerLimit != nil {
		count := *req.ComparisonRunnerLimit
		candidateSlots, candidateFinish, err := schedule(ctx, g, remaining, count)
		if err != nil {
			return Result{}, err
		}
		result.Comparison = &CapacityComparison{
			RunnerLimit: count, LowerBoundMS: lowerBound(work, critical, count),
			MakespanMS: candidateFinish, FinishDeltaMS: candidateFinish - makespan,
			BaselineUtilization: utilization(work, makespan, req.RunnerLimit),
			Utilization:         utilization(work, candidateFinish, count),
			Slots:               candidateSlots,
		}
	}
	if req.SweepMaxRunners != nil {
		result.CapacitySweep, err = sweepCapacity(ctx, g, remaining, result, *req.SweepMaxRunners)
		if err != nil {
			return Result{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return result, nil
}

func lowerBound(work, critical int64, runners int) int64 {
	return max(critical, (work+int64(runners)-1)/int64(runners))
}

// Utilization counts all configured runner capacity, including unused runners.
// Bounds on input keep the integer product below int64 limits.
func utilization(work, makespan int64, runners int) float64 {
	return float64(work) / float64(makespan*int64(runners))
}

func buildGraph(ctx context.Context, req Request) (graph, error) {
	g := graph{jobs: map[string]Job{}, children: map[string][]string{}, degree: map[string]int{}}
	if len(req.Jobs) < 1 || len(req.Jobs) > MaxJobs {
		return g, fmt.Errorf("jobs must contain 1–%d entries", MaxJobs)
	}
	if req.RunnerLimit < 1 || req.RunnerLimit > MaxRunners {
		return g, fmt.Errorf("runnerLimit must be 1–%d", MaxRunners)
	}
	for _, job := range req.Jobs {
		if err := ctx.Err(); err != nil {
			return graph{}, err
		}
		if !validID.MatchString(job.ID) {
			return g, errors.New("job IDs must be 1–64 ASCII letters, digits, dots, underscores or hyphens and start with a letter or digit")
		}
		if _, ok := g.jobs[job.ID]; ok {
			return g, fmt.Errorf("duplicate job %q", job.ID)
		}
		if job.DurationMS < 1 || job.DurationMS > MaxDurationMS {
			return g, fmt.Errorf("job %q: durationMs must be 1–%d", job.ID, MaxDurationMS)
		}
		g.jobs[job.ID] = job
		g.degree[job.ID] = 0
	}
	for _, job := range req.Jobs {
		if err := ctx.Err(); err != nil {
			return graph{}, err
		}
		seen := map[string]bool{}
		if len(job.DependsOn) >= len(req.Jobs) {
			return g, fmt.Errorf("job %q has too many dependencies", job.ID)
		}
		for _, dep := range job.DependsOn {
			if dep == job.ID {
				return g, fmt.Errorf("job %q depends on itself", job.ID)
			}
			if _, ok := g.jobs[dep]; !ok {
				return g, fmt.Errorf("job %q: unknown dependency %q", job.ID, dep)
			}
			if seen[dep] {
				return g, fmt.Errorf("job %q: duplicate dependency %q", job.ID, dep)
			}
			seen[dep] = true
			g.children[dep] = append(g.children[dep], job.ID)
			g.degree[job.ID]++
		}
	}
	for id := range g.children {
		if err := ctx.Err(); err != nil {
			return graph{}, err
		}
		sort.Strings(g.children[id])
	}
	// Topological sort in stable ID order. Preserve the original degrees.
	degree := copyDegrees(g.degree)
	ready := &readyQueue{}
	for id, n := range degree {
		if n == 0 {
			heap.Push(ready, priorityJob{id: id})
		}
	}
	for ready.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return graph{}, err
		}
		id := heap.Pop(ready).(priorityJob).id
		g.order = append(g.order, id)
		for _, c := range g.children[id] {
			degree[c]--
			if degree[c] == 0 {
				heap.Push(ready, priorityJob{id: c})
			}
		}
	}
	if len(g.order) != len(g.jobs) {
		return g, errors.New("dependencies contain a cycle")
	}
	return g, nil
}

func copyDegrees(src map[string]int) map[string]int {
	dst := make(map[string]int, len(src))
	for id, n := range src {
		dst[id] = n
	}
	return dst
}

type priorityJob struct {
	id        string
	remaining int64
}
type readyQueue []priorityJob

func (q readyQueue) Len() int { return len(q) }
func (q readyQueue) Less(i, j int) bool {
	if q[i].remaining != q[j].remaining {
		return q[i].remaining > q[j].remaining
	}
	return q[i].id < q[j].id
}
func (q readyQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *readyQueue) Push(x any)   { *q = append(*q, x.(priorityJob)) }
func (q *readyQueue) Pop() any {
	a := *q
	n := len(a) - 1
	x := a[n]
	a[n] = priorityJob{}
	*q = a[:n]
	return x
}

type eventQueue []Slot

func (q eventQueue) Len() int { return len(q) }
func (q eventQueue) Less(i, j int) bool {
	if q[i].EndMS != q[j].EndMS {
		return q[i].EndMS < q[j].EndMS
	}
	return q[i].Runner < q[j].Runner
}
func (q eventQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *eventQueue) Push(x any)   { *q = append(*q, x.(Slot)) }
func (q *eventQueue) Pop() any {
	a := *q
	n := len(a) - 1
	x := a[n]
	a[n] = Slot{}
	*q = a[:n]
	return x
}

func schedule(ctx context.Context, g graph, remaining map[string]int64, runners int) ([]Slot, int64, error) {
	degree := copyDegrees(g.degree)
	ready := &readyQueue{}
	active := &eventQueue{}
	available := make([]bool, runners)
	for i := range available {
		available[i] = true
	}
	for id, n := range degree {
		if n == 0 {
			heap.Push(ready, priorityJob{id, remaining[id]})
		}
	}
	slots := make([]Slot, 0, len(g.jobs))
	var now int64
	for ready.Len() > 0 || active.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		for runner, free := range available {
			if !free || ready.Len() == 0 {
				continue
			}
			id := heap.Pop(ready).(priorityJob).id
			slot := Slot{ID: id, Runner: runner + 1, StartMS: now, EndMS: now + g.jobs[id].DurationMS}
			slots = append(slots, slot)
			available[runner] = false
			heap.Push(active, slot)
		}
		if active.Len() == 0 {
			break
		}
		now = (*active)[0].EndMS
		// Release every simultaneous completion before making new choices.
		for active.Len() > 0 && (*active)[0].EndMS == now {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			finished := heap.Pop(active).(Slot)
			available[finished.Runner-1] = true
			for _, child := range g.children[finished.ID] {
				degree[child]--
				if degree[child] == 0 {
					heap.Push(ready, priorityJob{child, remaining[child]})
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	return slots, now, nil
}
